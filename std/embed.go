package std

import (
	"embed"
	"fmt"
	"sort"
	"sync"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/parser"
)

//go:embed *.soli
var sources embed.FS

var (
	loadOnce   sync.Once
	cachedDefs []*ast.DefDecl
	loadErr    error
)

// LoadDefs parses and returns all top-level standard library definitions
// embedded in package std. Results are cached via sync.Once and returned in
// deterministic sorted filename order.
func LoadDefs() ([]*ast.DefDecl, error) {
	loadOnce.Do(func() {
		entries, err := sources.ReadDir(".")
		if err != nil {
			loadErr = fmt.Errorf("std: reading embedded directory: %w", err)
			return
		}

		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			names = append(names, entry.Name())
		}
		sort.Strings(names)

		var defs []*ast.DefDecl
		for _, name := range names {
			data, err := sources.ReadFile(name)
			if err != nil {
				loadErr = fmt.Errorf("std: reading %s: %w", name, err)
				return
			}
			prog, err := parser.Parse(string(data))
			if err != nil {
				loadErr = fmt.Errorf("std: parsing %s: %w", name, err)
				return
			}
			for _, decl := range prog.Decls {
				switch d := decl.(type) {
				case *ast.DefDecl:
					defs = append(defs, d)
				case *ast.EntryDecl:
					loadErr = fmt.Errorf("std: %s: stdlib cannot contain `entry` declaration %q", name, d.Name)
					return
				default:
					loadErr = fmt.Errorf("std: %s: unexpected top-level declaration %T", name, decl)
					return
				}
			}
		}
		cachedDefs = defs
	})
	if loadErr != nil {
		return nil, loadErr
	}
	out := make([]*ast.DefDecl, len(cachedDefs))
	copy(out, cachedDefs)
	return out, nil
}
