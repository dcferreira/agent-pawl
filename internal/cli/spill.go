package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/dcferreira/agent-pawl/internal/engine"
	"github.com/dcferreira/agent-pawl/internal/journal"
	"github.com/dcferreira/agent-pawl/internal/spec"
)

// Context entries too large to print are written to a file under the run
// directory, and the DISPATCH block names the file instead (#89).
//
// The anchor is Claude Code's Bash tool, which a driving session reads pawl's
// output through: measured, 27 KB of output came back whole and 36 KB came
// back as a 2 KB preview plus a saved file, so a block much past ~27 KB never
// reaches the driver intact. 16 KiB of inlined context per printed
// instruction leaves room for the description, the return shape and (in a
// DISPATCH_PARALLEL or foreach block) the other nested bodies. 8 KiB per
// entry keeps one file from taking the whole budget, so small entries (a
// rubric, a ledger) stay inline next to a spilled diff. Both are internal
// and may be tuned in any 1.x release.
const (
	contextEntryInlineMax = 8 << 10
	contextBlockInlineMax = 16 << 10
)

// spillDirName is the run-directory subdirectory holding spilled entries.
// The PreToolUse hook grants a Read only directly inside it (hook.go).
const spillDirName = "context"

// spillInstruction spills instr's oversized context entries into the run
// directory of the run it belongs to.
func spillInstruction(instr engine.Instruction, w *spec.Workflow, root string) engine.Instruction {
	var runID string
	switch v := instr.(type) {
	case engine.Dispatch:
		runID = v.RunID
	case engine.DispatchParallel:
		runID = v.RunID
	default:
		return instr
	}
	return spillContext(instr, journal.RunDir(root, w.Workflow, runID))
}

// spillContext returns instr with each context entry that is too large to
// print marked Spilled, after writing its exact bytes to
// <runDir>/context/<name>. Entries are walked in print order (branch by
// branch, item by item, entry by entry) against one budget for the whole
// printed instruction, so the same state always prints the same block.
// An entry whose file cannot be written stays inline: the driver still gets
// the whole context, never a path to a file that is not there.
func spillContext(instr engine.Instruction, runDir string) engine.Instruction {
	inlined := 0
	switch v := instr.(type) {
	case engine.Dispatch:
		return spillDispatchContext(v, runDir, &inlined)
	case engine.DispatchParallel:
		agentic := make([]engine.Dispatch, len(v.Agentic))
		for i, d := range v.Agentic {
			agentic[i] = spillDispatchContext(d, runDir, &inlined)
		}
		v.Agentic = agentic
		return v
	default:
		return instr
	}
}

func spillDispatchContext(d engine.Dispatch, runDir string, inlined *int) engine.Dispatch {
	if len(d.Context) == 0 {
		return d
	}
	items := make([]engine.ContextItem, len(d.Context))
	copy(items, d.Context)
	for i := range items {
		n := len(items[i].Value)
		if n <= contextEntryInlineMax && *inlined+n <= contextBlockInlineMax {
			*inlined += n
			continue
		}
		path, err := writeSpillFile(runDir, spillFileName(d, i), items[i].Value)
		if err != nil {
			*inlined += n
			continue
		}
		items[i].Spilled = path
	}
	d.Context = items
	return d
}

// spillFileName is <step>.a<attempt>.<i>, or <step>.item<N>.a<attempt>.<i>
// for a foreach item; i is the 1-based [i] the block prints. Step ids are
// validator-restricted identifiers, so the name needs no escaping.
func spillFileName(d engine.Dispatch, i int) string {
	if d.Item != nil {
		return fmt.Sprintf("%s.item%d.a%d.%d", d.Step, *d.Item, d.Attempt, i+1)
	}
	return fmt.Sprintf("%s.a%d.%d", d.Step, d.Attempt, i+1)
}

// writeSpillFile writes data to <runDir>/context/<name> (directory 0700,
// file 0600) through a temp file and a rename, so a reader never sees a
// partial file, and returns the file's path.
func writeSpillFile(runDir, name, data string) (string, error) {
	dir := filepath.Join(runDir, spillDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, "."+name+".tmp*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if _, err := tmp.WriteString(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}
