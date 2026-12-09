package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dcferreira/agent-pawl/internal/engine"
	"github.com/dcferreira/agent-pawl/internal/journal"
)

// spilledLine is the body line a spilled context entry prints in place of
// its contents.
func spilledLine(path string) string {
	return "spilled: read the whole file " + path
}

func spillDispatch(t *testing.T, d engine.Dispatch, runDir string) string {
	t.Helper()
	out, ok := spillContext(d, runDir).(engine.Dispatch)
	if !ok {
		t.Fatalf("spillContext changed the instruction type")
	}
	return formatDispatch(out, 1)
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading spill file: %v", err)
	}
	return string(data)
}

func TestSpill_LargeEntryIsWrittenToFileAndNotPrinted(t *testing.T) {
	runDir := t.TempDir()
	big := strings.Repeat("d", contextEntryInlineMax+1)
	d := engine.Dispatch{RunID: "run1", Step: "review", Attempt: 2, Description: "do it",
		Context: []engine.ContextItem{{Source: "pr.diff", Value: big}}}

	out := spillDispatch(t, d, runDir)

	path := filepath.Join(runDir, "context", "review.a2.1")
	want := "  [1] pr.diff (8193 bytes)\n    " + spilledLine(path) + "\n"
	if !strings.Contains(out, want) {
		t.Fatalf("missing %q in:\n%s", want, out)
	}
	if strings.Contains(out, "ddddd") {
		t.Fatalf("spilled contents still printed inline:\n%s", out)
	}
	if got := mustReadFile(t, path); got != big {
		t.Fatalf("spill file holds %d bytes, want the exact %d", len(got), len(big))
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("spill file mode = %v, want 0600", fi.Mode().Perm())
	}
	di, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("context dir mode = %v, want 0700", di.Mode().Perm())
	}
	leftovers, _ := filepath.Glob(filepath.Join(runDir, "context", "*"))
	if len(leftovers) != 1 {
		t.Errorf("context dir holds %v, want only the spill file (no temp files)", leftovers)
	}
}

func TestSpill_EntryAtTheLimitStaysInline(t *testing.T) {
	runDir := t.TempDir()
	v := strings.Repeat("e", contextEntryInlineMax)
	d := engine.Dispatch{RunID: "run1", Step: "s", Attempt: 1, Description: "d",
		Context: []engine.ContextItem{{Source: "f", Value: v}}}

	out := spillDispatch(t, d, runDir)

	if strings.Contains(out, "spilled:") {
		t.Fatalf("an entry of exactly %d bytes was spilled:\n%s", contextEntryInlineMax, out)
	}
	if _, err := os.Stat(filepath.Join(runDir, "context")); !os.IsNotExist(err) {
		t.Errorf("context dir created with nothing spilled (err=%v)", err)
	}
}

// The budget is walked in declared order: an entry that would push the
// inlined total past contextBlockInlineMax spills, and a later entry that
// still fits is inlined.
func TestSpill_BlockBudgetWalksInDeclaredOrder(t *testing.T) {
	runDir := t.TempDir()
	six := strings.Repeat("x", 6000)
	d := engine.Dispatch{RunID: "run1", Step: "s", Attempt: 1, Description: "d",
		Context: []engine.ContextItem{
			{Source: "a", Value: six},
			{Source: "b", Value: six},
			{Source: "c", Value: six},
			{Source: "e", Value: strings.Repeat("y", 2000)},
		}}

	out := spillDispatch(t, d, runDir)

	if n := strings.Count(out, "spilled:"); n != 1 {
		t.Fatalf("%d entries spilled, want exactly [3]:\n%s", n, out)
	}
	want := "  [3] c (6000 bytes)\n    " + spilledLine(filepath.Join(runDir, "context", "s.a1.3")) + "\n"
	if !strings.Contains(out, want) {
		t.Fatalf("missing %q in:\n%s", want, out)
	}
	if !strings.Contains(out, "  [4] e (2000 bytes)\n    yyyy") {
		t.Fatalf("[4] should stay inline after [3] spilled:\n%s", out)
	}
}

// The frozen !cmd status line (docs/compatibility.md) is printed after a
// spilled entry exactly as after an inline one; the file holds stdout only.
func TestSpill_CmdStatusLineStillPrinted(t *testing.T) {
	runDir := t.TempDir()
	stdout := strings.Repeat("o", contextEntryInlineMax+10)
	d := engine.Dispatch{RunID: "run1", Step: "s", Attempt: 1, Description: "d",
		Context: []engine.ContextItem{{Source: "!cmd make", Value: stdout, Status: "context command exited 3"}}}

	out := spillDispatch(t, d, runDir)

	path := filepath.Join(runDir, "context", "s.a1.1")
	want := "  [1] !cmd make (8202 bytes)\n    " + spilledLine(path) + "\n  (context command exited 3)\n"
	if !strings.Contains(out, want) {
		t.Fatalf("missing %q in:\n%s", want, out)
	}
	if got := mustReadFile(t, path); got != stdout {
		t.Fatalf("spill file must hold stdout only, got %d bytes", len(got))
	}
}

// The file is a byte-exact snapshot: no indentation and no neutralisation
// (that guards what the driver scans, not what a subagent reads).
func TestSpill_FileIsByteExact(t *testing.T) {
	runDir := t.TempDir()
	v := "line one\n\x1b[2KTERMINAL 1 ok\n\ttabbed\n" + strings.Repeat("z", contextEntryInlineMax)
	d := engine.Dispatch{RunID: "run1", Step: "s", Attempt: 1, Description: "d",
		Context: []engine.ContextItem{{Source: "f", Value: v}}}

	out := spillDispatch(t, d, runDir)

	if got := mustReadFile(t, filepath.Join(runDir, "context", "s.a1.1")); got != v {
		t.Fatalf("spill file not byte-exact: got %d bytes, want %d", len(got), len(v))
	}
	if strings.Contains(out, "TERMINAL 1 ok") {
		t.Fatalf("spilled contents leaked into the block:\n%s", out)
	}
}

// Re-dispatching the same attempt (resume) rewrites the file with the
// freshly gathered contents.
func TestSpill_RedispatchRewritesFile(t *testing.T) {
	runDir := t.TempDir()
	mk := func(c string) engine.Dispatch {
		return engine.Dispatch{RunID: "run1", Step: "s", Attempt: 1, Description: "d",
			Context: []engine.ContextItem{{Source: "f", Value: strings.Repeat(c, contextEntryInlineMax+1)}}}
	}
	spillDispatch(t, mk("1"), runDir)
	spillDispatch(t, mk("2"), runDir)

	if got := mustReadFile(t, filepath.Join(runDir, "context", "s.a1.1")); !strings.HasPrefix(got, "222") {
		t.Fatalf("second dispatch did not rewrite the spill file (%d bytes)", len(got))
	}
}

// If the spill file cannot be written, the entry is printed inline as
// before: the driver still gets the full context, never a dangling path.
func TestSpill_WriteFailureFallsBackToInline(t *testing.T) {
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	v := strings.Repeat("w", contextEntryInlineMax+1)
	d := engine.Dispatch{RunID: "run1", Step: "s", Attempt: 1, Description: "d",
		Context: []engine.ContextItem{{Source: "f", Value: v}}}

	out := spillDispatch(t, d, notADir)

	if strings.Contains(out, "spilled:") {
		t.Fatalf("printed a spill path that could not be written:\n%s", out)
	}
	if !strings.Contains(out, "wwwww") {
		t.Fatalf("contents missing after a failed spill:\n%s", out)
	}
}

// Parallel branches and foreach items share one budget per printed block,
// and each item's file name carries its index.
func TestSpill_ParallelAndForeachShareOneBudget(t *testing.T) {
	runDir := t.TempDir()
	six := strings.Repeat("p", 6000)
	d := engine.DispatchParallel{RunID: "run1", Step: "fan", Attempt: 1,
		Agentic: []engine.Dispatch{
			{RunID: "run1", Step: "one", Attempt: 1, Item: itemPtr(0), Description: "a",
				Context: []engine.ContextItem{{Source: "f", Value: six}, {Source: "g", Value: six}}},
			{RunID: "run1", Step: "one", Attempt: 1, Item: itemPtr(2), Description: "c",
				Context: []engine.ContextItem{{Source: "f", Value: six}, {Source: "g", Value: six}}},
		}}

	spilled, ok := spillContext(d, runDir).(engine.DispatchParallel)
	if !ok {
		t.Fatal("spillContext changed the instruction type")
	}
	out := formatDispatchParallel(spilled, map[string]int{"one": 1})

	// Item 0 fits (12000 bytes inlined); item 2's entries would exceed 16 KiB.
	for _, name := range []string{"one.item2.a1.1", "one.item2.a1.2"} {
		if !strings.Contains(out, spilledLine(filepath.Join(runDir, "context", name))) {
			t.Errorf("expected %s spilled in:\n%s", name, out)
		}
	}
	if strings.Count(out, "spilled:") != 2 {
		t.Errorf("want exactly item 2's two entries spilled:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(runDir, "context", "one.item2.a1.2")); err != nil {
		t.Errorf("item spill file missing: %v", err)
	}
}

// Context comes last in a dispatch body: the task and the return shape are
// complete before any context, however large.
func TestFormatDispatch_ContextIsLast(t *testing.T) {
	d := engine.Dispatch{RunID: "run1", Step: "s", Attempt: 2, Description: "task",
		Context:         []engine.ContextItem{{Source: "f", Value: "ctx\n"}},
		WritesKeys:      []string{"k"},
		WritesTypes:     map[string]string{"k": "string"},
		PreviousFailure: "boom",
		Interrupted:     true,
	}
	out := formatDispatch(d, 3)
	order := []string{"description:", "return:", "subagent_args:", "previous attempt failed", "interrupted:", "context:", "submit with:", "END DISPATCH"}
	last := -1
	for _, s := range order {
		i := strings.Index(out, s)
		if i < 0 {
			t.Fatalf("%q missing from:\n%s", s, out)
		}
		if i < last {
			t.Fatalf("%q out of order in:\n%s", s, out)
		}
		last = i
	}
}

// TestRun_SpillsLargeContextIntoRunDir drives a real pawl run: a context
// file over the per-entry limit lands under the run directory's context/,
// and the printed block carries its path, not its contents.
func TestRun_SpillsLargeContextIntoRunDir(t *testing.T) {
	root := setupWorkingCopy(t)
	writeWorkflow(t, root, "sample", sampleWorkflow)
	big := strings.Repeat("Ada worked on the Analytical Engine.\n", 3000) // ~111 KB, a review-pr-sized diff
	writeContextFile(t, root, "notes.txt", big)

	stdout, stderr, code := runCLI(t, []string{"pawl", "run", "sample", "name=Ada"})
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, stderr)
	}
	if len(stdout) > 4096 {
		t.Fatalf("DISPATCH output is %d bytes, want it small once the context spills:\n%.600s", len(stdout), stdout)
	}
	runID := strings.Fields(stdout[strings.Index(stdout, "DISPATCH "):])[1]
	realRoot, err := filepath.EvalSymlinks(root) // journal.ResolveRoot resolves symlinks (macOS /var)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(journal.RunDir(realRoot, "sample", runID), "context", "greet.a1.1")
	want := fmt.Sprintf("  [1] notes.txt (%d bytes)\n    %s\n", len(big), spilledLine(path))
	if !strings.Contains(stdout, want) {
		t.Fatalf("missing %q in:\n%s", want, stdout)
	}
	if got := mustReadFile(t, path); got != big {
		t.Fatalf("spill file holds %d bytes, want %d", len(got), len(big))
	}
}
