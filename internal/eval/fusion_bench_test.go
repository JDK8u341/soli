package eval

import (
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/parser"
)

// Both measurements run identical source with the ordinary VM enabled.
// Only the entry's optional fused expression differs. Keep the callback
// definitions free of any pipeline so the unfused control is independent.
func BenchmarkRangeMapFilterSum(b *testing.B) {
	p, err := parser.Parse(`def square(x) { x*x }
def even(x) { x%2==0 }
def twice(x) { x*2 }
entry range(100000): |> map(square) |> filter(even) |> map(twice) |> sum`)
	if err != nil {
		b.Fatal(err)
	}
	if err = checker.Check(p); err != nil {
		b.Fatal(err)
	}
	var want int64
	for i := int64(0); i < 100000; i += 2 {
		want += 2 * i * i
	}
	for _, m := range []string{"Ordinary", "Fused"} {
		b.Run(m, func(b *testing.B) {
			rt := New(p)
			if m == "Ordinary" {
				rt.fusedEntries = nil
				// Entries have their own bytecode. Rebuild from the AST to
				// keep both runs in the VM and remove only the fusion plan.
				entry := rt.Entries[0]
				cd := rt.entryCode[entry]
				cd.OutputIR = rt.compileExprIR(entry.Expr, nil, false, -1)
				cd.vm = &vmFunc{cd: cd, entry: true}
				if reason := rt.compileDefToVM(cd); reason != "" {
					b.Fatal(reason)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				v, err := rt.RunEntry("")
				if err != nil || v != (IntVal{V: want}) {
					b.Fatalf("sum=%v, err=%v", v, err)
				}
			}
			if (rt.Stats.FusedPipelines != 0) != (m == "Fused") {
				b.Fatalf("wrong execution path: %d", rt.Stats.FusedPipelines)
			}
		})
	}
}
