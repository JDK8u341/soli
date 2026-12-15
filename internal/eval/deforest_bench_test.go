package eval

import (
	"fmt"
	"testing"
)

// Each iteration runs an entry with a fresh producer. A scalar top-level
// wrapper with constant operands would allow the result cache to answer
// the entire request from iteration two onward. Reductions either run in
// a builtin or take a list or lazy stream outside the scalar key domain.
// b.Loop excludes parsing, compilation, and full list validation.
func BenchmarkDeforestation(b *testing.B) {
	scalar := func(name, src string, want int64) {
		b.Run(name, func(b *testing.B) {
			rt := runtimeFor(b, src)
			b.ReportAllocs()
			for b.Loop() {
				got, err := rt.RunEntry("")
				if err != nil || got != (IntVal{V: want}) {
					b.Fatalf("got %v, %v; want %d", got, err, want)
				}
			}
		})
	}
	list := func(name, src string, want []int64) {
		b.Run(name, func(b *testing.B) {
			rt := runtimeFor(b, src)
			b.ReportAllocs()
			var xs *ListVal
			for b.Loop() {
				got, err := rt.RunEntry("")
				xs, _ = got.(*ListVal)
				if err != nil || xs == nil || xs.Len() != len(want) {
					b.Fatalf("expected a list of %d elements, got %T, %v", len(want), got, err)
				}
			}
			for i, x := range want {
				if got := xs.Get(i); got != (IntVal{V: x}) {
					b.Fatalf("element %d: got %v, want %d", i, got, x)
				}
			}
		})
	}

	const nats = `
def nats(head) { using nats(head + 1) -> tail }
def take_stream(k, s) {
    using take_stream(k - 1, s.tail) -> rest
    k <= 0 ? [] : concat([s.head], rest:):
}
`
	for _, n := range []int{4000, 100000} {
		want := make([]int64, n)
		for i := range want {
			want[i] = int64(i + 1)
		}
		prefix := fmt.Sprintf("take_stream(%d, nats(1)):", n)
		list(fmt.Sprintf("nats/list/%d", n), nats+"entry "+prefix, want)
		scalar(fmt.Sprintf("nats/sum/%d", n), nats+"entry sum("+prefix+"):", int64(n)*int64(n+1)/2)
	}

	// The two-state recurrence deliberately wraps signed 64-bit addition.
	var fibSum int64
	current, next := int64(0), int64(1)
	for range 4000 {
		fibSum += current
		current, next = next, current+next
	}
	scalar("std/nats/4000", "entry sum(stream.take(4000, stream.nats(1)):):", 4000*4001/2)
	scalar("std/fib-pair/4000", "entry sum(stream.take(4000, stream.fib_pair(0,1)):):", fibSum)
	scalar("std/map/4000", `
def square(x) { x*x }
entry sum(stream.take(4000, stream.map(square, stream.nats(1))):):`, 4000*4001*8001/6)
	scalar("recursive/walk/4000", nats+`
def walk(n, s) {
    n <= 0 ? 0 : s.head + walk(n-1, s.tail):
}
entry walk(4000, nats(1)):`, 4000*4001/2)

	// Order matters. Folding while returning from recursion would reverse it.
	acc := int64(7)
	for i := range 4000 {
		acc = acc*31 + int64(2+3*i)
	}
	scalar("recursive/fold/4000", `
def stride(k, x) {
    k <= 0 ? [] : concat([x], stride(k-1, x+3):):
}
def step(a, x) { a*31 + x }
entry stride(4000, 2): |> fold(7, step)`, acc)

	const stages = `
def lift(x) { x*3 + 7 }
def keep(x) { (x & 7) < 3 }
def source(n) { range(n): }
def transform(xs) { map(xs, lift): }
def select_items(xs) { filter(xs, keep): }
def total(xs) { sum(xs): }
entry source(100000): |> transform |> select_items`
	var selected []int64
	var total int64
	for i := range 100000 {
		x := int64(i*3 + 7)
		if x%8 <= 2 {
			selected = append(selected, x)
			total += x
		}
	}
	list("pipeline/list/100000", stages, selected)
	scalar("pipeline/sum/100000", stages+" |> total", total)
}
