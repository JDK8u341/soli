package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoJITAndTypedExecution(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "sum.soli")
	const source = `def total_to(n,a){ n<=0 ? a : total_to(n-1,a+n): }
 entry total_to(100000,0): == 5000050000 ? host.done() : host.exit(1)`
	if err := os.WriteFile(script, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--types", "--stats", "--no-jit", script}, {script, "--no-jit", "--stats"}} {
		report := filepath.Join(dir, "stderr")
		f, err := os.Create(report)
		if err != nil {
			t.Fatal(err)
		}
		exit := func() int {
			prev := os.Stderr
			defer func() { os.Stderr = prev; f.Close() }()
			os.Stderr = f
			return cmdRun(args)
		}()
		log, err := os.ReadFile(report)
		if err != nil || exit != 0 {
			t.Fatalf("%v failed: %v %s", args, err, log)
		}
		for _, key := range []string{"jit_compiles=0 ", "jit_iterations=0 ", "peak_frames=", "list_scan_steps=", "fused_pipelines="} {
			if !strings.Contains(string(log), key) {
				t.Errorf("missing %s in %s", key, log)
			}
		}
	}
}
