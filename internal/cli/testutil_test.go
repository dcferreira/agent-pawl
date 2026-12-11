package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/dcferreira/agent-pawl/internal/journal"
)

// runIDPattern matches newRunID's 4-hex-character output, wherever it
// appears in a command's printed output (the run id is random, so tests
// normalise it to a fixed placeholder before comparing against expected
// text).
var runIDPattern = regexp.MustCompile(`\b[0-9a-f]{4}\b`)

// setupWorkingCopy creates a fresh temp directory, chdirs into it (t.Chdir
// restores on cleanup), and points PAWL_STATE_DIR at a separate fresh temp
// directory so no test ever touches the real state directory. It returns
// the working copy root, symlink-resolved (see resolvedTempDir).
func setupWorkingCopy(t *testing.T) string {
	t.Helper()
	root := resolvedTempDir(t)
	t.Chdir(root)
	t.Setenv(journal.EnvStateDir, t.TempDir())
	// The enforcement gate is exercised in enforce_test.go; every other
	// test runs with it explicitly off.
	t.Setenv("PAWL_ENFORCEMENT", "off")
	// Claude Code exports the session id into Bash children; a test
	// running inside such a session must not inherit it.
	t.Setenv(envSessionID, "")
	// The plugin launcher exports its version into pawl, and so into any
	// `go test` run as a step of a plugin-launched run; version-check
	// tests set it explicitly.
	t.Setenv(envPluginVersion, "")
	// Likewise the launcher path: the golden output tests expect plain `pawl`.
	t.Setenv(envLauncher, "")
	return root
}

// resolvedTempDir is t.TempDir() with symlinks resolved. pawl resolves the
// working-copy root through symlinks (journal.ResolveRoot), so a test that
// passes the unresolved path to journal helpers or compares it with pawl's
// output disagrees with pawl wherever TMPDIR sits behind a symlink — on
// macOS it is under /var, a symlink to /private/var.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// writeWorkflow writes yaml as .claude/workflows/<name>.yaml under root.
func writeWorkflow(t *testing.T, root, name, yaml string) {
	t.Helper()
	dir := filepath.Join(root, ".claude", "workflows")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeContextFile writes content next to a workflow file (context: entries
// resolve relative to the workflow file's own directory).
func writeContextFile(t *testing.T, root, name string, content string) {
	t.Helper()
	dir := filepath.Join(root, ".claude", "workflows")
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeExecutable writes an executable file directly under root — where a
// "!cmd" context entry resolves it from (execShell's cmd.Dir is e.Root, the
// working-copy root, unlike a plain context entry, which resolves relative
// to the workflow file's own directory).
func writeExecutable(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

// normaliseRunID replaces every 4-hex-character run id in s with "RUNID",
// so a golden comparison does not depend on newRunID's random output.
func normaliseRunID(s string) string {
	return runIDPattern.ReplaceAllString(s, "RUNID")
}
