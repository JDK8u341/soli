package infer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/loader"
)

// Load the actual roots, including their shared libraries. A missing entry
// or an accidental bottom-only result must not count as a passing workload.
func TestWYPN(t *testing.T) {
	for i := 1; i <= 30; i++ {
		pattern := fmt.Sprintf("../../wypn/cmd/%02d-*.soli", i)
		files, err := filepath.Glob(pattern)
		if err != nil || len(files) != 1 {
			t.Fatalf("%s: expected one command, got %v (%v)", pattern, files, err)
		}
		t.Run(filepath.Base(files[0]), func(t *testing.T) {
			p, err := loader.LoadFile(files[0])
			if err != nil {
				t.Fatal(err)
			}
			if err := checker.Check(p); err != nil {
				t.Fatal(err)
			}
			report, err := Infer(p)
			if err != nil {
				t.Fatal(err)
			}
			var entries int
			for _, line := range report {
				if strings.HasPrefix(line, "entry ") {
					entries++
					if !strings.Contains(line, "Node<host.") {
						t.Fatalf("missing host command: %s", line)
					}
				}
			}
			if entries == 0 {
				t.Fatal("no entry analyzed")
			}
		})
	}
}

func TestFlowProofs(t *testing.T) {
	for _, tt := range []struct{ name, src, want string }{
		{"path", `def box(r)
 def use(b){is(b.r,result.ok): ? b.r.value + 1 : 0}
 entry use(box(parse_int("4"):)):`, "Int"},
		{"same call", `def read(s){is(parse_int(s):,result.err): ? 0 : parse_int(s):.value}
 entry read("1"):`, "Int"},
		{"implication", `def use(b,r){b && !is(r,result.ok): ? 0 : b ? r.value + 1 : 0}
 entry use(2>0,parse_int("2"):):`, "Int"},
		{"alias", `def f(x){using type_of(x): -> kind
 kind=="Int" || kind=="Float" ? x+1 : str.len(x):}
 entry [2,2.5,"x"] |> map(f)`, "List<Float | Int>"},
		{"disjunction", `def f(x){using tuple.first(x): -> tag
 tag==1 || tag==2 ? tuple.second(x):+1 : 0}
 entry [(1,1),(2,3),(3,)] |> map(f)`, "List<Int>"},
		{"recursive containers", `def build(n,stack){n==0 ? stack : build(n-1,list.push(stack,(n,stack)):):}
 entry list.len(build(10,[]):):`, "Int"},
		{"nested different domains", `def build(n,v,acc){n==0 ? acc : build(n-1,v,list.push(acc,(v,acc)):):}
 def top(v){tuple.first(list.last(build(2,v,[]):):):}
 entry (top(4):+1, top("a"):+"!")`, "(Int, Str)"},
		{"recursive dialogue", `def emit(n){n==0 ? host.done() : host.write_stdout(n,emit(n-1):)}
 entry type_of(emit(4):):`, "Str"},
		{"nil close", `entry host.close_fd(nil,host.done())`, "Node<host.close_fd(Nil, Node<host.done(Nil)>)>"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := check(t, tt.src)
			if err != nil || !strings.HasSuffix(got, "entry default : "+tt.want) {
				t.Fatalf("wanted %s got %s (%v)", tt.want, got, err)
			}
		})
	}
}

func TestNoUncheckedFallback(t *testing.T) {
	for _, tt := range []struct{ name, src, want string }{
		{"other call", `def f(x,y){is(parse_int(x):,result.ok): ? parse_int(y):.value : 0}
 entry f("2","bad"):`, "no member"},
		{"other receiver", `def box(r)
 def f(a,b){is(a.r,result.ok): ? b.r.value : 0}
 entry f(box(parse_int("1"):),box(parse_int("2"):)):`, "no member"},
		{"unrelated guard", `def f(a,b,r){a && !is(r,result.ok): ? 0 : b ? r.value : 0}
 entry f(1>0,2>0,parse_int("2"):):`, "no member"},
		{"omitted kind", `def f(x){type_of(x):=="Str" || type_of(x):=="Float" ? 0 : x+1}
 entry [1,"s",false] |> map(f)`, "operator +"},
		{"mixed tagged payload", `def f(x){tuple.first(x):==1 ? tuple.second(x):+1 : 0}
 entry [(1,"bad"),(1,7),(2,)] |> map(f)`, "operator +"},
		{"wrong recursive element", `def build(n,acc){n==0 ? acc : build(n-1,list.push(acc,(n>1 ? "s" : 0,acc)):):}
 entry tuple.first(list.last(build(10,[]):):):+1`, "operator +"},
		{"later host branch", `def bad(r){r.value + 1}
 def emit(n){n==0 ? host.read_file("x",bad) : host.write_stdout(n,emit(n-1):)}
 entry emit(2):`, "no member"},
		{"file identity", `def done(r){host.done()}
 entry host.same_file("a",2,done)`, "expects Str"},
		{"guard cycle", `def bad {using x && true -> x
 x ? 1 : 0}
 entry bad:`, "inference limit"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := check(t, tt.src)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("wanted %s got %v", tt.want, err)
			}
		})
	}
}

func TestImportedErrorLocation(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{"lib.soli": "def lib {def inc(x){x+1}}", "cmd.soli": "import \"lib.soli\"\nentry lib.inc(\"s\"):"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p, err := loader.LoadFile(filepath.Join(dir, "cmd.soli"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Infer(p)
	if err == nil || !strings.Contains(err.Error(), "lib.soli:1:") || !strings.Contains(err.Error(), "lib.inc") {
		t.Fatal(err)
	}
}
