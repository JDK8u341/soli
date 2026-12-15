package loader

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/parser"
)

// LoadFile parses entryPath and recursively resolves all `import "rel/path.soli"`
// declarations, returning a single merged AST Program.
// Imported files contribute their top-level `def` declarations (their `entry`
// declarations are ignored so libraries can safely carry standalone test entries).
func LoadFile(entryPath string) (*ast.Program, error) {
	absEntry, err := filepath.Abs(entryPath)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", entryPath, err)
	}

	l := &fileLoader{
		sources:  make(map[ast.Decl]string),
		loaded:   make(map[string]bool),
		visiting: make(map[string]bool),
	}
	if err := l.load(absEntry, true); err != nil {
		return nil, err
	}
	return &ast.Program{Decls: l.decls, Sources: l.sources}, nil
}

type fileLoader struct {
	loaded   map[string]bool
	visiting map[string]bool
	stack    []string
	decls    []ast.Decl
	sources  map[ast.Decl]string
}

func (l *fileLoader) load(absPath string, isRoot bool) error {
	cleanPath := filepath.Clean(absPath)
	if l.loaded[cleanPath] {
		return nil
	}
	if l.visiting[cleanPath] {
		chain := append(append([]string{}, l.stack...), cleanPath)
		return fmt.Errorf("import cycle detected: %s", strings.Join(chain, " -> "))
	}

	src, err := os.ReadFile(cleanPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", cleanPath, err)
	}

	prog, err := parser.Parse(string(src))
	if err != nil {
		return fmt.Errorf("%s: %w", cleanPath, err)
	}

	l.visiting[cleanPath] = true
	l.stack = append(l.stack, cleanPath)
	defer func() {
		delete(l.visiting, cleanPath)
		l.stack = l.stack[:len(l.stack)-1]
	}()

	dir := filepath.Dir(cleanPath)
	for _, decl := range prog.Decls {
		if imp, ok := decl.(*ast.ImportDecl); ok {
			target := imp.Path
			if !filepath.IsAbs(target) {
				target = filepath.Join(dir, target)
			}
			absTarget, err := filepath.Abs(target)
			if err != nil {
				return fmt.Errorf("%s:%s: resolve import %q: %w", cleanPath, imp.Pos, imp.Path, err)
			}
			if err := l.load(absTarget, false); err != nil {
				return err
			}
		}
	}

	for _, decl := range prog.Decls {
		l.sources[decl] = cleanPath
		switch d := decl.(type) {
		case *ast.ImportDecl:
			continue
		case *ast.EntryDecl:
			if isRoot {
				l.decls = append(l.decls, d)
			}
		default:
			l.decls = append(l.decls, d)
		}
	}

	l.loaded[cleanPath] = true
	return nil
}
