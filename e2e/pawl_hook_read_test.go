package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The plugin binds PreToolUse for Read to the same wrapper as Bash, so the
// hook can grant a dispatched subagent's Read of a spilled context file
// (#89) in default permission mode.
func TestHooksJSON_BindsPreToolUseRead(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	want := `"${CLAUDE_PLUGIN_ROOT}/bin/pawl-hook" pre`
	matchers := map[string]bool{}
	for _, e := range cfg.Hooks["PreToolUse"] {
		if len(e.Hooks) == 1 && e.Hooks[0].Type == "command" && e.Hooks[0].Command == want {
			matchers[e.Matcher] = true
		}
	}
	if !matchers["Bash"] || !matchers["Read"] {
		t.Fatalf("PreToolUse must bind both Bash and Read to %s; got %+v", want, cfg.Hooks["PreToolUse"])
	}
}

// With no live run a Read never starts the binary, even when its payload
// mentions pawl (a Read of a file in this repo): the mention escape exists
// only to write the heartbeat for a Bash `pawl` call.
func TestPawlHook_ReadFastPathIgnoresPawlMention(t *testing.T) {
	pathDir, logFile := fakePawl(t)
	stateDir := filepath.Join(t.TempDir(), "runs")
	payload := `{"cwd":"/x/agent-pawl","tool_name":"Read","tool_input":{"file_path":"/x/agent-pawl/skills/pawl/SKILL.md"}}`
	code, _ := runHookScript(t, stateDir, pathDir, "pre", payload)
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	if _, err := os.Stat(logFile); err == nil {
		t.Fatal("binary invoked for a Read with no live run")
	}
}
