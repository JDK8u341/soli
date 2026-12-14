package main

import (
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"time"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/loader"
)

const version = "0.4.0-pure"

func main() {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(30)
	}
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
  soli run examples/outputs.soli --entry prod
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
	prog, err := loader.LoadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load error in %s:\n  %v\n", path, err)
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
		var exitErr *eval.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.Code
		}
		fmt.Fprintf(os.Stderr, "runtime error in %s:\n  %v\n", path, err)
		return 1
	}

	if showStats {
		fmt.Fprintf(os.Stderr, "\n[soli stats] elapsed=%s memo_hits=%d memo_misses=%d auto_hits=%d auto_misses=%d auto_evictions=%d local_new=%d thunks_forced=%d dialogue_steps=%d\n",
			elapsed.Round(time.Microsecond),
			rt.Stats.MemoHits,
			rt.Stats.MemoMisses,
			rt.Stats.AutoHits, rt.Stats.AutoMisses, rt.Stats.AutoEvictions,
			rt.Stats.LocalNewNodes,
			rt.Stats.ThunksForced,
			rt.Stats.DialogueSteps,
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
	prog, err := loader.LoadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load error in %s:\n  %v\n", path, err)
		return 1
	}
	if err := checker.Check(prog); err != nil {
		fmt.Fprintf(os.Stderr, "check error in %s:\n%v\n", path, err)
		return 1
	}
	fmt.Printf("ok: %s\n", path)
	return 0
}
