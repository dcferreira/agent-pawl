package cli

import "github.com/dcferreira/agent-pawl/internal/engine"

// Context entries larger than these are written to a file under the run
// directory instead of being printed in the DISPATCH block (#89).
const (
	contextEntryInlineMax = 8 << 10
	contextBlockInlineMax = 16 << 10
)

// spillContext is not implemented yet: it returns instr unchanged.
func spillContext(instr engine.Instruction, runDir string) engine.Instruction {
	return instr
}
