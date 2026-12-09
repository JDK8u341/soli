package main

import (
	"fmt"
	"os"
	"time"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

const version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	sub := os.Args[1]
	switch sub {
	case "run":
		os.Exit(cmdRun(os.Args[2:]))
	case "check":
		os.Exit(cmdCheck(os.Args[2:]))
	case "version", "-v", "--version":
		fmt.Printf("soli %s\n", version)
	case "help", "-h", "--help":
		printUsage()
	default:
		// Convenience: allow `soli file.soli` directly as `soli run file.soli`
		os.Exit(cmdRun(os.Args[1:]))
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `Soli %s — A Lazy Parameterized Singleton Graph Language

Usage:
  soli run [--entry <name>] [--stats] <file.soli> [-- <args>...]
  soli check <file.soli>
  soli version

Examples:
  soli run examples/fib.soli --stats
  soli run examples/di_mock.soli --entry test
  soli run script.soli -- arg1 arg2
  soli check examples/qsort.soli
`, version)
}

func cmdRun(args []string) int {
	var (
		entryName  string
		showStats  bool
		filePath   string
		scriptArgs []string
	)
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			scriptArgs = args[i+1:]
			break
		}
		switch {
		case a == "--stats" || a == "-stats":
			showStats = true
		case a == "--entry" || a == "-entry":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "error: --entry requires a value")
				return 2
			}
			i++
			entryName = args[i]
		case len(a) > 8 && a[:8] == "--entry=":
			entryName = a[8:]
		case len(a) > 7 && a[:7] == "-entry=":
			entryName = a[7:]
		case len(a) > 0 && a[0] == '-':
			fmt.Fprintf(os.Stderr, "error: unknown flag %q\n", a)
			printUsage()
			return 2
		default:
			if filePath != "" {
				fmt.Fprintln(os.Stderr, "error: expected only one .soli file path")
				printUsage()
				return 2
			}
			filePath = a
		}
	}
	if filePath == "" {
		fmt.Fprintln(os.Stderr, "error: expected a .soli file path")
		printUsage()
		return 2
	}

	path := filePath
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error reading %s: %v\n", path, err)
		return 1
	}

	prog, err := parser.Parse(string(src))
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse error in %s:\n  %v\n", path, err)
		return 1
	}

	if err := checker.Check(prog); err != nil {
		fmt.Fprintf(os.Stderr, "check error in %s:\n%v\n", path, err)
		return 1
	}

	start := time.Now()
	rt := eval.New(prog)
	rt.Args = scriptArgs
	_, err = rt.RunEntry(entryName)
	elapsed := time.Since(start)
	if err != nil {
		fmt.Fprintf(os.Stderr, "runtime error in %s:\n  %v\n", path, err)
		return 1
	}

	if showStats {
		fmt.Fprintf(os.Stderr, "\n[soli stats] elapsed=%s memo_hits=%d memo_misses=%d local_new=%d thunks_forced=%d effect_calls=%d\n",
			elapsed.Round(time.Microsecond),
			rt.Stats.MemoHits,
			rt.Stats.MemoMisses,
			rt.Stats.LocalNewNodes,
			rt.Stats.ThunksForced,
			rt.Stats.EffectCalls,
		)
	}
	return 0
}

func cmdCheck(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: soli check <file.soli>")
		return 2
	}
	path := args[0]
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error reading %s: %v\n", path, err)
		return 1
	}
	prog, err := parser.Parse(string(src))
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse error in %s:\n  %v\n", path, err)
		return 1
	}
	if err := checker.Check(prog); err != nil {
		fmt.Fprintf(os.Stderr, "check error in %s:\n%v\n", path, err)
		return 1
	}
	fmt.Printf("ok: %s\n", path)
	return 0
}
