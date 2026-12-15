package infer

import (
	"fmt"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

// Compare closed binary instantiations against the runtime, including pairs
// which are illegal. Keep the operands nonzero to exclude value errors.
func TestOperatorMatrix(t *testing.T) {
	for _, x := range []string{"2", "1.5", `"a"`, "true", "nil", "[2]"} {
		for _, y := range []string{"3", "2.5", `"b"`, "false", "nil", "[3]"} {
			for _, op := range []string{"+", "-", "*", "/", "%", "&", "<"} {
				source := fmt.Sprintf("def apply(x,y){x %s y}\nentry apply(%s,%s):", op, x, y)
				p, err := parser.Parse(source)
				if err != nil {
					t.Fatal(err)
				}
				lines, static := Infer(p)
				v, dynamic := eval.New(p).RunEntry("")
				if (static == nil) != (dynamic == nil) {
					t.Errorf("%s static=%v runtime=%v", source, static, dynamic)
					continue
				}
				if static == nil && !strings.HasSuffix(lines[len(lines)-1], ": "+v.TypeName()) {
					t.Errorf("%s inferred %v, got %s", source, lines, v.TypeName())
				}
			}
		}
	}
}

func TestTemplatesAndIsolation(t *testing.T) {
	program, err := parser.Parse(`def plus(x,y){x+y}
 def twice(f,x){f(f(x):):}
 def wrap(x){[x]}
 entry twice(wrap,7):`)
	if err != nil {
		t.Fatal(err)
	}
	for range 8 {
		t.Run("same syntax tree", func(t *testing.T) {
			t.Parallel()
			lines, err := Infer(program)
			if err != nil {
				t.Fatal(err)
			}
			report := strings.Join(lines, "\n")
			for _, part := range []string{"Add(x, y)", "Callable(f(f(x):))", "wrap(Int) → List<Int>", "wrap(List<Int>) → List<List<Int>>"} {
				if !strings.Contains(report, part) {
					t.Errorf("missing %s in %s", part, report)
				}
			}
		})
	}
}
