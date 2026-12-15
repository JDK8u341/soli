package eval

import (
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/parser"
)

func TestPoppedFramesReleaseReferences(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		fail      bool
	}{
		{"lazy", "def f(n){using f(n - 1) -> rest\n n <= 0 ? 0 : rest: + 1}\nentry f(32):", false},
		{"cycle", "def f(n){using self: -> x\n x}\nentry f(1):", true},
		{"vm", "def f(n){ n <= 0 ? 0 : f(n - 1): + 1 }\nentry f(32):", false},
		{"unwind", "def f(n){ n <= 0 ? 1 / n : f(n - 1): + 1 }\nentry f(32):", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.Parse(tc.src)
			if err != nil {
				t.Fatal(err)
			}
			if err = checker.Check(prog); err != nil {
				t.Fatal(err)
			}
			rt := New(prog)
			v, err := rt.RunEntry("")
			if (err != nil) != tc.fail {
				t.Fatalf("wrong outcome: %v, %v", v, err)
			}
			if !tc.fail && v != (IntVal{V: 32}) {
				t.Fatalf("wrong output: %v", v)
			}
			if len(rt.evalStack) != 0 || len(rt.vmFrames) != 0 {
				t.Fatal("nonempty stack after return")
			}
			for i, f := range rt.evalStack[:cap(rt.evalStack)] {
				if f.node != nil {
					t.Fatalf("retained node at %d", i)
				}
			}
			for i, f := range rt.vmFrames[:cap(rt.vmFrames)] {
				if f.parent != nil || f.fn != nil || f.memoKey.def != nil || f.memoKey.record != nil {
					t.Fatalf("retained VM references at %d", i)
				}
			}
		})
	}
}
