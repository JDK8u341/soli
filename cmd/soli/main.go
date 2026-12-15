package main

import (
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"time"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/infer"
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
		os.Exit(cmdCheck(os.Args[2:], false))
	case "types":
		os.Exit(cmdCheck(os.Args[2:], true))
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
  soli run [--entry <name>] [--stats] [--types] [--no-jit] <file.soli> [-- <args>...]
  soli check [--types] <file.soli>
  soli types <file.soli>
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
		noJIT      bool
		typed      bool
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
		case a == "--no-jit":
			noJIT = true
		case a == "--types":
			typed = true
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

	var hints map[*ast.DefDecl]bool
	if typed {
		if hints, err = infer.NumericDefs(prog); err != nil {
			fmt.Fprintf(os.Stderr, "type error in %s:\n%v\n", path, err)
			return 1
		}
	}
	start := time.Now()
	rt := eval.New(prog)
	rt.Specialize(hints)
	if noJIT {
		rt.DisableJIT()
	}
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
		fmt.Fprintf(os.Stderr, "\n[soli stats] elapsed=%s memo_hits=%d memo_misses=%d auto_hits=%d auto_misses=%d auto_evictions=%d local_new=%d thunks_forced=%d dialogue_steps=%d vm_calls=%d ir_calls=%d peak_frames=%d peak_regs=%d peak_host_depth=%d jit_compiles=%d jit_iterations=%d fused_pipelines=%d list_build_steps=%d list_scan_steps=%d specialized=%d inline_calls=%d fast_branches=%d scalar_steps=%d cross_def_fusions=%d stream_loops=%d stream_steps=%d elided_lists=%d small_records=%d type_tests=%d fast_primitives=%d byte_scan_steps=%d inlined_guards=%d direct_callbacks=%d\n",
			elapsed.Round(time.Microsecond),
			rt.Stats.MemoHits,
			rt.Stats.MemoMisses,
			rt.Stats.AutoHits, rt.Stats.AutoMisses, rt.Stats.AutoEvictions,
			rt.Stats.LocalNewNodes,
			rt.Stats.ThunksForced,
			rt.Stats.DialogueSteps, rt.Stats.VMCalls, rt.Stats.IRCalls, rt.Stats.PeakFrames, rt.Stats.PeakRegisters, rt.Stats.PeakHostDepth, rt.Stats.JITCompiles, rt.Stats.JITIterations, rt.Stats.FusedPipelines, rt.Stats.ListBuildSteps, rt.Stats.ListScanSteps, rt.Stats.Specialized, rt.Stats.InlineCalls, rt.Stats.FastBranches, rt.Stats.ScalarSteps, rt.Stats.CrossDefFusions, rt.Stats.StreamLoops, rt.Stats.StreamSteps, rt.Stats.ElidedLists, rt.Stats.SmallRecords, rt.Stats.TypeTests, rt.Stats.FastPrimitives, rt.Stats.ByteScanSteps, rt.Stats.InlinedGuards, rt.Stats.DirectCallbacks,
		)
	}
	return 0
}

func cmdCheck(args []string, show bool) int {
	typed := show
	if len(args) > 0 && args[0] == "--types" {
		typed = true
		args = args[1:]
	}
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: soli check [--types] <file.soli> | soli types <file.soli>")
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
	if typed {
		report, err := infer.Infer(prog)
		if err != nil {
			fmt.Fprintf(os.Stderr, "type error in %s:\n%v\n", path, err)
			return 1
		}
		if show {
			for _, line := range report {
				fmt.Println(line)
			}
			return 0
		}
	}
	fmt.Printf("ok: %s\n", path)
	return 0
}
