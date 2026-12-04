package hook

import (
	"errors"
	"testing"
)

// A spilled context file (#89) lives directly in <runDir>/context/. The
// caller resolves the Read's file_path (clean + symlinks, regular files
// only) into ReadTarget and each run's context dir into ContextDir; the
// decision itself is pure.
const ctxDir = "/s/runs/slug/wf/r1/context"

func readPayload(target string) Payload {
	return Payload{SessionID: "s1", Cwd: "/w", HookEventName: "PreToolUse", ToolName: "Read",
		FilePath: target, ReadTarget: target, AgentID: "a7"}
}

func TestParsePayload_ReadFilePath(t *testing.T) {
	p, err := ParsePayload([]byte(`{"session_id":"s1","cwd":"/w","hook_event_name":"PreToolUse",
		"tool_name":"Read","tool_input":{"file_path":"/x/y.txt"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.ToolName != "Read" || p.FilePath != "/x/y.txt" || p.Command != "" {
		t.Fatalf("got %+v", p)
	}
	if p.ReadTarget != "" {
		t.Fatalf("ParsePayload must not resolve paths (it is pure): ReadTarget=%q", p.ReadTarget)
	}
}

func TestDecidePre_ReadGrantsLiveRunContextFile(t *testing.T) {
	runs := []LiveRun{{RunID: "r1", WorkflowID: "wf", ContextDir: ctxDir}}
	d := DecidePre(runs, readPayload(ctxDir+"/review.a1.1"))
	if !d.Allow || !d.Grant {
		t.Fatalf("got %+v, want an explicit grant", d)
	}
	if d.Reason == "" {
		t.Errorf("a grant should carry a reason naming the run")
	}
}

func TestDecidePre_ReadOtherwiseNoDecision(t *testing.T) {
	live := LiveRun{RunID: "r1", WorkflowID: "wf", ContextDir: ctxDir}
	cases := []struct {
		name string
		runs []LiveRun
		p    Payload
	}{
		{"no live run", nil, readPayload(ctxDir + "/s.a1.1")},
		{"unresolved target", []LiveRun{live}, readPayload("")},
		{"nested below context dir", []LiveRun{live}, readPayload(ctxDir + "/sub/s.a1.1")},
		{"the context dir itself", []LiveRun{live}, readPayload(ctxDir)},
		{"run dir sibling", []LiveRun{live}, readPayload("/s/runs/slug/wf/r1/events.jsonl")},
		{"prefix lookalike dir", []LiveRun{live}, readPayload(ctxDir + "x/s.a1.1")},
		{"unrelated file", []LiveRun{live}, readPayload("/etc/hosts")},
		{"run with no context dir", []LiveRun{{RunID: "r1", WorkflowID: "wf"}}, readPayload("/s.a1.1")},
		{"opaque run", []LiveRun{{RunID: "r1", WorkflowID: "wf", ContextDir: ctxDir, Opaque: true}}, readPayload(ctxDir + "/s.a1.1")},
		{"relative target", []LiveRun{{RunID: "r1", WorkflowID: "wf", ContextDir: "context"}}, readPayload("context/s.a1.1")},
		{"not a Read", []LiveRun{live}, func() Payload { p := readPayload(ctxDir + "/s.a1.1"); p.ToolName = "Write"; return p }()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := DecidePre(c.runs, c.p)
			if !d.Allow || d.Grant {
				t.Fatalf("got %+v, want no decision (allow, no grant)", d)
			}
		})
	}
}

// The hook never denies a Read: not even the fail-closed rule for a run
// whose guards could not be loaded applies to it.
func TestDecidePre_ReadNeverDenied(t *testing.T) {
	runs := []LiveRun{{RunID: "r1", WorkflowID: "wf", ContextDir: ctxDir, GuardsErr: errors.New("bad guard")}}
	for _, target := range []string{ctxDir + "/s.a1.1", "/etc/passwd", ""} {
		if d := DecidePre(runs, readPayload(target)); !d.Allow {
			t.Fatalf("Read of %q denied: %+v", target, d)
		}
	}
}
