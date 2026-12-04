package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dcferreira/agent-pawl/internal/journal"
)

func readHookPayload(cwd, session, path string) string {
	return fmt.Sprintf(`{"session_id":%q,"cwd":%q,"hook_event_name":"PreToolUse","tool_name":"Read","tool_input":{"file_path":%q},"agent_id":"a7"}`, session, cwd, path)
}

// startHookRunWithContext starts an enforced hookwf run and writes one
// spilled-context file into its run directory's context/, as spillContext
// would. It returns the working copy, the run id and the context dir.
func startHookRunWithContext(t *testing.T) (root, runID, ctx string) {
	t.Helper()
	root, runID = startHookRun(t)
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx = filepath.Join(journal.RunDir(realRoot, "hookwf", runID), "context")
	if err := os.MkdirAll(ctx, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ctx, "fix.a1.1"), []byte("the diff\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, runID, ctx
}

// preGrant reports whether out is Claude Code's PreToolUse allow decision.
func preGrant(t *testing.T, code int, out, stderr string) bool {
	t.Helper()
	if code != 0 {
		t.Fatalf("hook exit = %d, want 0 (stderr %q)", code, stderr)
	}
	if out == "" {
		return false
	}
	var v struct {
		HookSpecificOutput struct {
			HookEventName      string `json:"hookEventName"`
			PermissionDecision string `json:"permissionDecision"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("hook stdout is not a decision: %q", out)
	}
	if v.HookSpecificOutput.PermissionDecision == "deny" {
		t.Fatalf("a Read must never be denied: %q", out)
	}
	return v.HookSpecificOutput.HookEventName == "PreToolUse" && v.HookSpecificOutput.PermissionDecision == "allow"
}

func TestHookPreRead_GrantsLiveRunContextFile(t *testing.T) {
	root, _, ctx := startHookRunWithContext(t)
	for _, path := range []string{
		filepath.Join(ctx, "fix.a1.1"),
		ctx + "/./fix.a1.1", // not clean, still the same file
	} {
		code, out, errs := hookCall(t, "pre", readHookPayload(root, "s1", path))
		if !preGrant(t, code, out, errs) {
			t.Fatalf("Read of %s: want an allow decision, got %q", path, out)
		}
	}
}

// A session reading from another working copy still gets the grant for a
// run it drives (the same run set DecidePre uses for guards).
func TestHookPreRead_GrantsRunDrivenBySession(t *testing.T) {
	_, _, ctx := startHookRunWithContext(t)
	elsewhere := t.TempDir()
	code, out, errs := hookCall(t, "pre", readHookPayload(elsewhere, "s1", filepath.Join(ctx, "fix.a1.1")))
	if !preGrant(t, code, out, errs) {
		t.Fatalf("want an allow decision for the driving session, got %q", out)
	}
}

func TestHookPreRead_NoDecisionOutsideOwnContextFiles(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, ctx string) string // returns the path to Read
		cwd   func(root string) string
		sess  string
	}{
		{"dotdot escape", func(t *testing.T, ctx string) string {
			return ctx + "/../events.jsonl"
		}, nil, "s1"},
		{"symlinked file pointing out", func(t *testing.T, ctx string) string {
			out := filepath.Join(t.TempDir(), "secret")
			mustWrite(t, out, "secret")
			link := filepath.Join(ctx, "fix.a1.2")
			if err := os.Symlink(out, link); err != nil {
				t.Fatal(err)
			}
			return link
		}, nil, "s1"},
		{"symlinked context dir", func(t *testing.T, ctx string) string {
			other := t.TempDir()
			mustWrite(t, filepath.Join(other, "fix.a1.1"), "secret")
			if err := os.RemoveAll(ctx); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, ctx); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(ctx, "fix.a1.1")
		}, nil, "s1"},
		{"non-regular file", func(t *testing.T, ctx string) string {
			d := filepath.Join(ctx, "fix.a1.3")
			if err := os.Mkdir(d, 0o700); err != nil {
				t.Fatal(err)
			}
			return d
		}, nil, "s1"},
		{"missing file", func(t *testing.T, ctx string) string {
			return filepath.Join(ctx, "fix.a9.9")
		}, nil, "s1"},
		{"another working copy's run", func(t *testing.T, ctx string) string {
			return filepath.Join(ctx, "fix.a1.1")
		}, func(string) string { return "" }, "s2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, _, ctx := startHookRunWithContext(t)
			path := c.setup(t, ctx)
			cwd := root
			if c.cwd != nil {
				cwd = t.TempDir()
			}
			code, out, errs := hookCall(t, "pre", readHookPayload(cwd, c.sess, path))
			if preGrant(t, code, out, errs) || out != "" {
				t.Fatalf("Read of %s: want no decision, got %q", path, out)
			}
		})
	}
}

// Once the run is terminal it is no longer live: its files get no grant.
func TestHookPreRead_NoDecisionForTerminalRun(t *testing.T) {
	root, runID, ctx := startHookRunWithContext(t)
	var out, errb bytes.Buffer
	if code := Run([]string{"pawl", "submit", "--run", runID, "--step", "fix", "--json", `{"done":"x"}`}, &out, &errb); code != 0 {
		t.Fatalf("submit: %d %s", code, errb.String())
	}
	code, hookOut, errs := hookCall(t, "pre", readHookPayload(root, "s1", filepath.Join(ctx, "fix.a1.1")))
	if preGrant(t, code, hookOut, errs) || hookOut != "" {
		t.Fatalf("terminal run's file granted: %q", hookOut)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

const spillHookWF = `workflow: spillwf
start: review
state:
  done: {type: string, default: ""}
steps:
  - id: review
    kind: agentic
    description: "review the diff"
    context: ["big.diff"]
    writes:
      done: {type: string}
    postcondition: {all_set: [done]}
    next: done
terminal:
  done: {status: ok, message: "ok"}
`

// startSpillRun starts spillwf, whose one context entry is over the
// per-entry limit, with PAWL_STATE_DIR pointing through a symlink (as
// macOS's /var does), and returns the working copy and the path the
// DISPATCH block printed for the spilled entry.
func startSpillRun(t *testing.T, enforced bool) (root, printed string) {
	t.Helper()
	root = setupWorkingCopy(t)
	realState := t.TempDir()
	linkedState := filepath.Join(t.TempDir(), "state-link")
	if err := os.Symlink(realState, linkedState); err != nil {
		t.Fatal(err)
	}
	t.Setenv(journal.EnvStateDir, linkedState)
	if enforced {
		t.Setenv("PAWL_ENFORCEMENT", "")
		if err := journal.WriteHeartbeat(root, "s1", nowFunc()); err != nil {
			t.Fatal(err)
		}
	}
	writeWorkflow(t, root, "spillwf", spillHookWF)
	writeContextFile(t, root, "big.diff", strings.Repeat("+x\n", contextEntryInlineMax))
	var out, errb bytes.Buffer
	if code := Run([]string{"pawl", "run", "spillwf"}, &out, &errb); code != 0 {
		t.Fatalf("run: %d %s", code, errb.String())
	}
	const marker = "spilled: read the whole file "
	i := strings.Index(out.String(), marker)
	if i < 0 {
		t.Fatalf("no spilled entry in:\n%s", out.String())
	}
	printed = strings.SplitN(out.String()[i+len(marker):], "\n", 2)[0]
	return root, printed
}

// The whole feature end to end: the exact path `pawl run` prints for a
// spilled entry is the one the hook grants, even through a symlinked
// state directory.
func TestHookPreRead_GrantsThePathPawlRunPrinted(t *testing.T) {
	root, printed := startSpillRun(t, true)
	if !strings.Contains(printed, "state-link") {
		t.Fatalf("printed path %q should go through the symlinked state dir", printed)
	}
	code, out, errs := hookCall(t, "pre", readHookPayload(root, "s1", printed))
	if !preGrant(t, code, out, errs) {
		t.Fatalf("Read of the printed path %s: want an allow decision, got %q", printed, out)
	}
}

// A run started with enforcement off gets no grant: the hooks do nothing on
// its behalf, so its spilled files go through the normal permission check.
func TestHookPreRead_NoGrantForEnforcementOffRun(t *testing.T) {
	root, printed := startSpillRun(t, false)
	code, out, errs := hookCall(t, "pre", readHookPayload(root, "s1", printed))
	if preGrant(t, code, out, errs) || out != "" {
		t.Fatalf("enforcement-off run's file got a decision: %q", out)
	}
}
