package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dcferreira/agent-pawl/internal/engine"
	"github.com/dcferreira/agent-pawl/internal/render"
	"github.com/dcferreira/agent-pawl/internal/spec"
)

// printLine writes one line to w: parts are space-joined and the whole
// joined line is neutralised through singleLine before being written —
// exactly blockWriter.line's own treatment, for every plain stdout/stderr
// message in this package that is not part of a DISPATCH/TERMINAL/resume/
// status block but may still carry content derived from a workflow file,
// run state, argv, an error message, or the filesystem (fix round 5: a
// spec validator message, a soft-census step id, a filename, or an
// arg-refusal message reaching stderr with no guard at all is exactly the
// same class of hole blockWriter was built to close — stderr is in scope,
// since a session sees stdout and stderr interleaved). Every Fprint*/
// Fprintf/Fprintln in this package that carries anything but a compile-time
// constant string goes through this function or a blockWriter.
func printLine(w io.Writer, parts ...string) {
	fmt.Fprintln(w, singleLine(strings.Join(parts, " ")))
}

// blockWriter is the single guarded writer for everything this package
// prints that carries run-time or author-supplied content: the
// DISPATCH/TERMINAL block, the resume line, and pawl status's own output.
//
// Fix rounds 1-3 found three separate places — a context entry's Source on
// its header line, spec.Terminal.Status (which then had no format validator
// at all: an author could write status: "ok<U+2028>TERMINAL 9999 evil_step"
// and spec.Validate accepted it), and formatResumeLine's restored-key list
// (state key names had no format validator either, and joining them
// unguarded put a raw control byte on the line immediately before the real
// DISPATCH line — the worst possible position) — each discovered only by a
// fresh adversarial pass after the previous fix landed. Three separate
// "remember to call singleLine/indentN here too" sites is a pattern, not
// three unrelated bugs: an ad hoc per-call-site guard leaves exactly as many
// holes as sites someone remembered to guard, and "author-declared" is not
// a safety property — the author of a workflow file is not necessarily the
// person running it.
//
// blockWriter closes the whole class at once, the same "unspoofable by
// construction" reasoning that motivated indentation over trust: line and
// field are the only way anything reaches the underlying buffer, and both
// neutralise internally, unconditionally, with no parameter or code path
// that skips it. A forgotten guard is no longer a possible mistake — the
// only way to introduce one now is to bypass blockWriter entirely and write
// to a strings.Builder directly, which is visible by inspection of this
// file (every block-producing function below is built only from
// w.line/w.field/w.body/w.literal calls). literal is reserved for this
// package's own fixed, compile-time-constant strings, never for anything
// derived from a workflow file, run state, or a subagent's output.
type blockWriter struct {
	b strings.Builder
}

// String returns everything written so far.
func (w *blockWriter) String() string { return w.b.String() }

// line writes one line at the given indent depth (2 spaces per level):
// parts are space-joined and the *entire joined line* is passed through
// singleLine, so no individual part — however it was produced — can
// introduce an embedded break once combined with the others. Used for
// DISPATCH/TERMINAL/END header and sentinel lines, every "label: value"
// one-liner (including ones whose value is author-declared or
// run-supplied data, such as a bound arg value or a context source — and,
// as defence in depth, a key name or terminal status that the validator now
// restricts but this writer does not rely on), and a
// context entry's own "[i] <source> (<n> bytes)" header.
func (w *blockWriter) line(indent int, parts ...string) {
	w.b.WriteString(strings.Repeat("  ", indent))
	w.b.WriteString(singleLine(strings.Join(parts, " ")))
	w.b.WriteByte('\n')
}

// body writes text indented one level deeper than indent, neutralised
// through indentN, which — unlike line — preserves real multi-line
// structure: a field's body is meant to read as multiple indented lines,
// not be collapsed onto one.
func (w *blockWriter) body(indent int, text string) {
	w.b.WriteString(indentN(text, (indent+1)*2))
}

// field writes "<label>:" at indent (label is this package's own static
// text, never guarded content) followed by body indented one level deeper.
func (w *blockWriter) field(indent int, label, text string) {
	w.line(indent, label+":")
	w.body(indent, text)
}

// literal writes s exactly as given, with no neutralisation. Every call site
// in this package passes it a hardcoded string literal — never a variable,
// never the result of another function call — so that a reviewer scanning
// for ".literal(" never has to ask whether its argument is actually safe
// (fix round 5: formatSoftCensus used to be passed to literal as a
// dynamically-built string believed safe on the strength of its doc
// comment, which was wrong; it is now writeSoftCensus, a blockWriter
// builder, precisely so nothing dynamic ever reaches literal again).
func (w *blockWriter) literal(s string) {
	w.b.WriteString(s)
}

// formatBanner renders pawl run's start banner: which workflow file was used
// (design/format-spec.md §I), the enforcement line, an additional guards:
// line whenever guardCount > 0 (below), and the soft: census
// (design/format-spec.md §H, last line: "printed every time"). The
// enforcement line has three shapes, chosen by mode (enforce.go's
// checkEnforcement/resumeEnforcement): when mode.On, the PreToolUse hook
// has a fresh heartbeat for this session and the banner says so — or, for
// a resume of a run bound on at start with no fresh heartbeat
// (mode.BoundNoHeartbeat, a person resuming from a plain terminal), it says
// enforcement is on as bound at run start with no heartbeat for this
// resume — and in both a declared guard is "advisory (pattern-matched)":
// the PreToolUse hook denies a match, but only by the same pattern match
// spec.Validate already checked, not a semantic guarantee; when !mode.On
// (an explicit --no-enforcement or PAWL_ENFORCEMENT=off, or a resume of a
// run bound off — cmdRun refuses a fresh start before ever calling this
// when enforcement is on but no heartbeat was found), the banner says
// enforcement is off and, if guards exist, that they are declared but not
// enforced. The banner precedes the
// instruction grammar and is not itself instruction-shaped (DESIGN.md §2's
// column-0 sentence names only DISPATCH|ASK|WAIT|TERMINAL and END), but it
// is still built through blockWriter for the same reason pawl status is
// (see formatStatus): a workflow file's path is the least attacker-adjacent
// value in this package, yet "least" is not "never", and there is no cost
// to guarding it anyway.
//
// guardCount is the number of guards: entries the workflow declares
// (spec.Validate now accepts and validates guards:, where it used to
// reject the block outright — Ruling R8 still applies to invariants:).
//
// invariantCount is the number of invariants: entries the workflow
// declares. Unlike guards:, invariants: IS engine-checked in this build
// (internal/engine evaluates every declared invariant after every step
// completion and every pawl submit/pawl poll — see internal/engine's own
// invariants.go), so its banner line says so rather than disclaiming
// enforcement, and — deliberately — sits on its own separate line rather
// than folded into the guards: line: the two lines report two different
// things (guards: declared-but-inert vs invariants: actually enforced), and
// a future PreToolUse hook will change only the guards: line's wording,
// not this one. Nothing extra is printed when invariantCount == 0, so every
// banner golden output that predates invariants: support is unchanged.
func formatBanner(rw *resolvedWorkflow, report *spec.Report, guardCount, invariantCount int, mode enforcementMode) string {
	w := &blockWriter{}
	w.line(0, "workflow:", rw.Path, "("+rw.Source+")")
	if mode.On {
		if mode.BoundNoHeartbeat {
			w.literal("enforcement: on (bound at run start; no hook heartbeat for this resume)\n")
		} else {
			w.literal("hooks: PreToolUse ✔ (heartbeat)  Stop assumed (same hooks.json)\n")
		}
		writeGuardsLine(w, guardCount, guardsEnforced)
	} else {
		w.line(0, "enforcement: off ("+mode.OffReason+")")
		writeGuardsLine(w, guardCount, guardsOff)
	}
	writeInvariantsLine(w, invariantCount)
	writeSoftCensus(w, report)
	return w.String()
}

// guardsLineMode picks writeGuardsLine's wording. pawl run knows whether
// its run is enforced (guardsEnforced / guardsOff); pawl validate has no run
// and no mode at all (guardsValidate), so it gets neutral wording that is
// true whichever way a later run starts.
type guardsLineMode int

const (
	// guardsEnforced: the run is enforced — the PreToolUse hook denies a
	// matched command, but only by the same pattern match spec.Validate
	// already checked, not a semantic guarantee, hence "advisory".
	guardsEnforced guardsLineMode = iota
	// guardsOff: the run's enforcement is off, so nothing denies anything.
	guardsOff
	// guardsValidate: pawl validate — no run exists to be on or off.
	guardsValidate
)

// writeGuardsLine appends one guards: line to w whenever guardCount > 0,
// and nothing at all when guardCount == 0 — factored out of formatBanner so
// pawl run and pawl validate share one helper rather than risk their
// wording drifting apart. The wording depends on mode (guardsLineMode):
// "guards: N advisory (pattern-matched)" for an enforced run, "guards: N
// declared, NOT enforced (enforcement off)" for a run with enforcement
// off, and, for pawl validate, "guards: N declared (enforced only when a
// run starts with the pawl hooks installed)". pawl validate needs this
// too: it is the command an author runs while writing guards:, and a
// workflow that declares guards but never mentions their enforcement
// status leaves exactly the silent-acceptance gap Ruling R8 exists to
// prevent (see checkGuards's doc comment in internal/spec).
//
// guardCount is an int, never attacker-controlled content, but this still
// goes through w.line rather than w.literal — literal is reserved for this
// package's own hardcoded string literals (see its doc comment), and
// mixing a Sprintf result into a literal call is exactly the pattern that
// doc comment asks reviewers to be able to rule out at a glance.
func writeGuardsLine(w *blockWriter, guardCount int, mode guardsLineMode) {
	if guardCount <= 0 {
		return
	}
	switch mode {
	case guardsEnforced:
		w.line(0, fmt.Sprintf("guards: %d advisory (pattern-matched)", guardCount))
	case guardsOff:
		w.line(0, fmt.Sprintf("guards: %d declared, NOT enforced (enforcement off)", guardCount))
	default:
		w.line(0, fmt.Sprintf("guards: %d declared (enforced only when a run starts with the pawl hooks installed)", guardCount))
	}
}

// writeInvariantsLine appends the "invariants: N (engine-checked after every
// step)" line to w whenever invariantCount > 0, and nothing at all when
// invariantCount == 0 — the invariants: sibling of writeGuardsLine above,
// factored out into its own helper (rather than inlined in formatBanner) so
// the wording has exactly one home if pawl validate ever needs to print it
// too. Unlike guards:, invariants: IS engine-checked in this build
// (internal/engine evaluates every declared
// invariant after every step completion and every pawl submit/pawl poll —
// see internal/engine/invariants.go), so its wording says so rather than
// disclaiming enforcement, and it is written as its own line rather than
// folded into writeGuardsLine's: the two lines report two different things
// (guards: declared-but-inert vs invariants: actually enforced), and a
// future PreToolUse hook will change only the guards: line's wording, not
// this one.
func writeInvariantsLine(w *blockWriter, invariantCount int) {
	if invariantCount > 0 {
		w.line(0, fmt.Sprintf("invariants: %d (engine-checked after every step)", invariantCount))
	}
}

// writeSoftCensus appends the soft: count, percentage and list
// (design/format-spec.md §H) to w. Its doc comment used to claim its step
// ids "only ever list ids of steps that parsed" and print them via
// blockWriter.literal on that assumption — false (fix round 5): parsing is
// not the same as format-validated, and a step id containing a newline
// reached output at column 0 through exactly that literal call. It is now
// built through blockWriter.line like everything else, with no exception.
func writeSoftCensus(w *blockWriter, report *spec.Report) {
	ids := "(none)"
	if len(report.SoftStepIDs) > 0 {
		sorted := append([]string(nil), report.SoftStepIDs...)
		sort.Strings(sorted)
		ids = strings.Join(sorted, ", ")
	}
	w.line(0, fmt.Sprintf("soft: %d/%d steps (%.1f%%):", report.SoftCount, report.TotalSteps, report.SoftPercent()), ids)
}

// formatResumeLine renders DESIGN.md §4 step 6's resume line: run id, step,
// attempt and restored state keys. This line precedes the actual DISPATCH
// line, so an unguarded value here is the worst possible position for one
// to leak (fix round 4's finding: formatKeySet's join had no guard at all —
// a state key name had no format validator then; spec.Validate rule 21 now
// requires an identifier, but the guard stays: this reads keys back from the
// journal, not from a freshly validated file, and
// TestFormatters_GuardValidatorClosedFields pins it).
func formatResumeLine(runID, step string, attempt int, state map[string]any) string {
	w := &blockWriter{}
	w.line(0, "resume:", "run", runID, "step", step, "attempt", strconv.Itoa(attempt), "restored", "keys:", formatKeySet(state))
	return w.String()
}

// formatMoveLine is formatResumeLine's counterpart for `pawl run --from`:
// the run moved from step from to step to, with state kept (restored keys)
// and no counter reset. Guarded through blockWriter for the same reason.
func formatMoveLine(runID, from, to string, state map[string]any) string {
	w := &blockWriter{}
	w.line(0, "resume:", "run", runID, "moved", "from", "step", from, "to", "step", to, "(state", "kept,", "counters", "not", "reset)", "restored", "keys:", formatKeySet(state))
	return w.String()
}

// formatKeySet joins m's keys, sorted, for a human-readable list. Its
// result is never printed except through a blockWriter line (see
// formatResumeLine, formatStatus): this function itself performs no
// neutralisation, deliberately — fix round 4's point is to make guarding
// structural (every path to output goes through blockWriter) rather than to
// patch this one function and leave the next caller exposed again.
func formatKeySet(m map[string]any) string {
	if len(m) == 0 {
		return "(none)"
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// formatInstruction renders the one line — and, for DISPATCH/TERMINAL, the
// indented, sentinel-terminated block beneath it — that the /pawl skill reads
// to know what to do next (DESIGN.md §2). w supplies a Dispatch step's
// declared attempts: budget (not carried on engine.Dispatch itself) and, for
// a blocked Terminal, root+w.Workflow locate the run directory so the
// journal's own diagnostic text (finding I2) can be surfaced instead of just
// the generic "<step>: <outcome>" reason.
func formatInstruction(instr engine.Instruction, w *spec.Workflow, root, cwd string) string {
	instr = spillInstruction(instr, w, root)
	switch v := instr.(type) {
	case engine.Dispatch:
		maxAttempts := 1
		if step := w.StepByID(v.Step); step != nil {
			maxAttempts = step.Attempts
		}
		return formatDispatch(v, maxAttempts)
	case engine.DispatchParallel:
		maxAttempts := make(map[string]int, len(v.Agentic))
		for _, branch := range v.Agentic {
			n := 1
			if step := w.StepByID(branch.Step); step != nil {
				n = step.Attempts
			}
			maxAttempts[branch.Step] = n
		}
		return formatDispatchParallel(v, maxAttempts)
	case engine.BranchRecorded:
		return formatBranchRecorded(v)
	case engine.ItemRecorded:
		return formatItemRecorded(v)
	case engine.Wait:
		return formatWait(v)
	case engine.Ask:
		return formatAsk(v)
	case engine.Terminal:
		detail := ""
		var hint resumeHint
		if v.Status == "blocked" {
			detail = blockedDetail(root, w.Workflow, v.RunID)
			hint = blockedResumeHint(w.Path, v.RunID, cwd)
		}
		return formatTerminal(v, detail, hint)
	default:
		return fmt.Sprintf("pawl: internal error: unknown instruction type %T\n", instr)
	}
}

// formatDispatch renders the DISPATCH block (DESIGN.md §2, §3): description
// (rendered), return (the writes: schema), subagent_args (printed verbatim
// and uninterpreted), on attempt >= 2 the previous attempt's postcondition
// failure text, and the gathered context last. Interrupted carries its own section
// (DESIGN.md §4 step 7).
//
// Every value this function prints — including ones that look safe, like a
// writes: key name or a step id — goes through blockWriter's line/field, not
// because each one is individually known to be dangerous but because
// "known to be safe" is exactly the judgement that let three holes through
// across fix rounds 1-3 (see blockWriter's own doc comment). The block ends
// with an "END DISPATCH <run> <step>" sentinel (finding C3): without
// indentation and a sentinel, a multi-line description: (rendering ${key}
// values including a subagent-written json state key verbatim) or a
// postcondition's captured stderr in "previous attempt failed:" can place an
// instruction-shaped line — "TERMINAL 9999 ok", say — at column 0, exactly
// where a session scans for its next instruction, with no malicious author
// required (DESIGN.md §2's new sentence: "the instruction is the first
// column-0 line matching DISPATCH|ASK|WAIT|TERMINAL, and
// END <KIND> <run> <step> at column 0 closes it").
func formatDispatch(d engine.Dispatch, maxAttempts int) string {
	w := &blockWriter{}
	w.line(0, "DISPATCH", d.RunID, d.Step)
	writeDispatchBody(w, 0, d, maxAttempts)
	w.line(0, "submit with:", fmt.Sprintf("%s submit --run %s --step %s --json '<the object above>'", pawlCommand(), d.RunID, d.Step))
	w.line(0, "END", "DISPATCH", d.RunID, d.Step)
	return w.String()
}

// writeDispatchBody writes the body shared by a standalone DISPATCH block
// (formatDispatch) and each branch's nested DISPATCH block inside a
// DISPATCH_PARALLEL block (formatDispatchParallel) — attempt, description,
// return, subagent_args, (on retry) the previous attempt's postcondition
// failure, and context last — at indent, so the same rendering logic produces
// either a column-0 block or a one-level-deeper nested one. It deliberately
// excludes the "submit with:" line and the opening DISPATCH/closing END
// sentinel: those are written by the caller, since a branch's own "submit
// with:" line and END sentinel are printed inside its nested block by
// formatDispatchParallel, not here (see that function).
func writeDispatchBody(w *blockWriter, indent int, d engine.Dispatch, maxAttempts int) {
	w.line(indent, "attempt:", fmt.Sprintf("%d of %d", d.Attempt, maxAttempts))

	w.field(indent, "description", d.Description)

	if len(d.WritesKeys) == 0 {
		w.line(indent, "return:", "(none)")
	} else {
		w.line(indent, "return: a JSON object with exactly these keys (key order does not matter)")
		for _, k := range d.WritesKeys {
			w.line(indent+1, k+":", d.WritesTypes[k])
		}
	}

	w.line(indent, "subagent_args:", formatVerbatim(d.SubagentArgs))

	if d.Attempt >= 2 {
		w.field(indent, fmt.Sprintf("previous attempt failed (attempt %d of this step, postcondition output)", d.Attempt-1), d.PreviousFailure)
	}
	if d.Interrupted {
		w.field(indent, "interrupted", "a previous attempt on this step did not finish (a crash, or a person intervened after a block); inspect current state before acting.")
	}

	// Context comes last (#89): whatever happens to the tail of a long
	// block, the task and the return shape above it are already complete.
	// An entry spillContext wrote to a file prints its path in place of its
	// contents; the header keeps the true byte count either way.
	if len(d.Context) == 0 {
		w.line(indent, "context:", "(none)")
	} else {
		w.line(indent, "context:")
		for i, c := range d.Context {
			w.line(indent+1, fmt.Sprintf("[%d]", i+1), c.Source, fmt.Sprintf("(%d bytes)", len(c.Value)))
			if c.Spilled != "" {
				w.line(indent+2, "spilled: read the whole file", c.Spilled)
			} else {
				w.body(indent+1, c.Value)
			}
			if c.Status != "" {
				w.line(indent+1, "("+c.Status+")")
			}
		}
	}
}

// formatDispatchParallel renders the DISPATCH_PARALLEL block (DESIGN.md §2,
// §3): a header line naming the run and the parallel step itself, then one
// nested DISPATCH block per outstanding agentic branch — built by
// writeDispatchBody at indent 1, the same body-rendering formatDispatch uses
// for a standalone DISPATCH, so the two never drift apart — each closed by
// its own "END DISPATCH <run> <branch-step-id>" sentinel (branch step ids
// are globally unique, spec/validate.go's task-1 rule, so that id alone
// still disambiguates which branch a submit answers). The whole block closes
// with "END DISPATCH_PARALLEL <run> <step>". Interrupted mirrors
// formatDispatch's own convention (DESIGN.md §4 step 7) at the parallel
// level, since DispatchParallel — not each individual branch Dispatch —
// carries it (engine.DispatchParallel's doc comment: never re-dispatching a
// branch that already transitioned).
func formatDispatchParallel(d engine.DispatchParallel, maxAttempts map[string]int) string {
	w := &blockWriter{}
	w.line(0, "DISPATCH_PARALLEL", d.RunID, d.Step)
	if d.Interrupted {
		w.field(0, "interrupted", "a previous attempt on this step did not finish (a crash, or a person intervened after a block); inspect current state before acting.")
	}
	for _, branch := range d.Agentic {
		// A foreach item's block is named <body>[N] and its submit line
		// carries --item N; a branch's block is unchanged.
		label, itemFlag := branch.Step, ""
		if branch.Item != nil {
			label = fmt.Sprintf("%s[%d]", branch.Step, *branch.Item)
			itemFlag = fmt.Sprintf(" --item %d", *branch.Item)
		}
		w.line(1, "DISPATCH", branch.RunID, label)
		writeDispatchBody(w, 1, branch, maxAttempts[branch.Step])
		w.line(1, "submit with:", fmt.Sprintf("%s submit --run %s --step %s%s --json '<the object above>'", pawlCommand(), branch.RunID, branch.Step, itemFlag))
		w.line(1, "END", "DISPATCH", branch.RunID, label)
	}
	w.line(0, "END", "DISPATCH_PARALLEL", d.RunID, d.Step)
	return w.String()
}

// formatBranchRecorded renders the single interstitial "~"-prefixed status
// line for a branch report that leaves siblings still outstanding
// (engine.BranchRecorded's doc comment: not a new instruction for the
// session to act on — every agentic branch was already dispatched up front
// in one DISPATCH_PARALLEL). It follows DESIGN.md §2's "~ step → target
// outcome" precedent for a non-instruction status line: prefixed but not
// column-0-instruction-shaped, so a session scanning for
// DISPATCH|ASK|WAIT|TERMINAL never mistakes it for one, and still built
// through blockWriter like every other line this package prints, since
// Remaining holds other author-declared branch step ids with no format
// validator of their own.
func formatBranchRecorded(b engine.BranchRecorded) string {
	w := &blockWriter{}
	remaining := "(none)"
	if len(b.Remaining) > 0 {
		remaining = strings.Join(b.Remaining, ", ")
	}
	w.line(0, fmt.Sprintf("~ branch %s recorded (parallel %s: waiting on: %s)", b.BranchStep, b.ParallelStep, remaining))
	return w.String()
}

// formatItemRecorded renders formatBranchRecorded's counterpart for an
// agentic foreach item: one "~"-prefixed interstitial line, never an
// instruction.
func formatItemRecorded(b engine.ItemRecorded) string {
	w := &blockWriter{}
	remaining := "(none)"
	if len(b.Remaining) > 0 {
		parts := make([]string, len(b.Remaining))
		for i, n := range b.Remaining {
			parts[i] = fmt.Sprintf("%s[%d]", b.BodyStep, n)
		}
		remaining = strings.Join(parts, ", ")
	}
	w.line(0, fmt.Sprintf("~ item %s[%d] recorded (foreach %s: waiting on: %s)", b.BodyStep, b.Item, b.ForeachStep, remaining))
	return w.String()
}

// formatWait renders the WAIT block (DESIGN.md §2): the column-0 WAIT line,
// the step's declared poll interval and deadline (so a session can tell a
// five-second poll from an hours-long one before it starts Monitor), the
// exact pawl poll command to run, and the END WAIT sentinel that closes the
// block — the same "indent everything, close with a sentinel" shape
// formatDispatch and formatTerminal use (finding C3), built through
// blockWriter for the same reason: every: and timeout: are author-declared
// duration strings, validated as durations but never as line-free text in
// this build's own printing path.
//
// It carries no instruction to submit, deliberately: pawl poll submits on
// its own behalf (design/format-spec.md §13), and Engine.Submit refuses a
// wait step outright.
func formatWait(v engine.Wait) string {
	w := &blockWriter{}
	w.line(0, "WAIT", v.RunID, v.Step)
	w.line(0, "every:", v.Every)
	w.line(0, "timeout:", v.Timeout)
	w.line(0, "poll with:", fmt.Sprintf("%s poll --run %s --step %s", pawlCommand(), v.RunID, v.Step))
	w.line(0, "END", "WAIT", v.RunID, v.Step)
	return w.String()
}

// formatPollIteration renders one line per poll iteration (engine's
// PollIteration), so a wait under Monitor is visibly alive rather than
// silent for however many hours it runs: the iteration number, how long the
// run has been parked, what the last non-empty stdout line said, and what
// the poller concluded from it.
//
// It is emphatically not instruction-shaped: it starts at column 0 with
// "poll", which DESIGN.md §2's grammar (DISPATCH|ASK|WAIT|TERMINAL) does not
// match, and every value on it — the poll: command's own stdout above all —
// goes through blockWriter.line, which is the whole reason a script's output
// cannot put a forged TERMINAL at column 0 here.
func formatPollIteration(it engine.PollIteration) string {
	w := &blockWriter{}
	head := fmt.Sprintf("poll %d (%s parked):", it.N, it.Elapsed.Round(time.Second))
	switch {
	case it.TimedOut:
		w.line(0, head, "timeout: expired — routing the timeout outcome")
	case it.Retrying && it.ExitCode != 0:
		w.line(0, head, fmt.Sprintf("poll: exited %d — hard failure, retrying in %s (retry:)", it.ExitCode, it.Next))
	case it.Retrying:
		w.line(0, head, it.Line, "→ unparseable payload, hard failure, retrying in", it.Next.String(), "(retry:)")
	case it.Routed && it.ExitCode != 0:
		w.line(0, head, fmt.Sprintf("poll: exited %d — routing failure (§B.1: a non-zero exit is always failure)", it.ExitCode))
	case it.Routed:
		w.line(0, head, it.Line, "→ routed outcome", it.Token)
	case it.Line == "":
		w.line(0, head, "(no output) — not a routed outcome; polling again in", it.Next.String())
	default:
		w.line(0, head, it.Line, "→ no routed outcome; polling again in", it.Next.String())
	}
	return w.String()
}

// formatAsk renders the ASK block (design/format-spec.md §B.5, DESIGN.md §3:
// "the question and its deadline are journal records"), modeled tightly on
// formatDispatch: question: (via w.field, matching how description: is
// printed on DISPATCH), options: (a numbered list, matching how context:
// entries are numbered), a multi: line, and a submit with: line (a single-select step with options also gets an or: alternative line) — a literal
// example of the JSON answer shape (design/format-spec.md §B.5's new
// paragraph documenting it), not filled in, since unlike Dispatch's return:
// schema the actual answer is free-form input from a person, not a value the
// engine already has in hand. Every value goes through blockWriter for the
// same reason formatDispatch's do (see its own doc comment) — a question:
// can carry a subagent-written state key verbatim, exactly like an agentic
// description: can. The block ends with an "END ASK <run> <step>" sentinel
// (finding C3's convention, applied here too).
func formatAsk(a engine.Ask) string {
	w := &blockWriter{}
	w.line(0, "ASK", a.RunID, a.Step)

	w.field(0, "question", a.Question)

	if len(a.Options) == 0 {
		w.line(0, "options:", "(none — free text only)")
	} else {
		w.line(0, "options:")
		for i, opt := range a.Options {
			w.line(1, fmt.Sprintf("[%d]", i+1), opt)
		}
	}

	w.line(0, "multi:", strconv.FormatBool(a.Multi))

	// The hint mirrors engine.resolveHumanAnswer: only multi: true accepts
	// selected and other together; a single-select step takes exactly one of
	// them (on a static-options step, both is rejected and routes to the
	// step's failure outcome), and with no options there is
	// nothing to select, so only other applies.
	submit := fmt.Sprintf("%s submit --run %s --step %s --json ", pawlCommand(), a.RunID, a.Step)
	switch {
	case a.Multi:
		w.line(0, "submit with:", submit+`'{"selected": ["<option label>"], "other": "<free text, if any>"}'`)
	case len(a.Options) == 0:
		w.line(0, "submit with:", submit+`'{"other": "<free text>"}'`)
	default:
		w.line(0, "submit with:", submit+`'{"selected": ["<option label>"]}'`)
		w.line(0, "or:", submit+`'{"other": "<free text>"}'`)
	}
	w.line(0, "END", "ASK", a.RunID, a.Step)
	return w.String()
}

// formatVerbatim marshals v — a step's subagent_args:, passed through
// uninterpreted (design/format-spec.md §B.6) — as compact JSON. The engine
// and this package have no opinion on harness vocabulary, so the printed
// form is exactly the parsed value, never reinterpreted. encoding/json sorts
// map keys, so the printed order is alphabetical rather than the YAML
// author's own key order; that is a cosmetic loss, not a violation of
// "uninterpreted" (the set of keys and every value are unchanged), so it is
// left as is rather than hand-rolling an order-preserving serialiser.
// encoding/json also unconditionally escapes \r, \n, NUL and U+2028/U+2029
// inside a JSON string (confirmed by direct experiment, fix round 3), so
// this value needs no separate neutralisation of its own before reaching
// blockWriter.line — which still runs singleLine over it regardless, since
// blockWriter makes no exceptions.
func formatVerbatim(v any) string {
	if v == nil {
		return "(none)"
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(data)
}

// singleLine collapses any embedded newline in s into a literal "\n", and
// escapes every other control or line-break-like character indentN also
// guards against (see neutralizeControls: every C0 byte but LF/TAB, DEL,
// U+0085, U+2028/2029, the bidi controls). Unlike indentN, a header line
// collapses every break to a visible escape rather than normalising CRLF to
// a real "\n" — a header must stay one line, never gain an embedded newline
// at all. TAB passes through unchanged: it cannot start a column-0 line. Called only from blockWriter.line; nothing else in this package
// writes a header/sentinel/one-liner without going through it.
func singleLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\\n")
	s = strings.ReplaceAll(s, "\n", "\\n")
	s = neutralizeControls(s)
	return s
}

// indentN prefixes every line of s with n spaces, ensuring the result ends
// with exactly one trailing newline. Real LF and TAB in s are preserved (a
// multi-line value renders as indented lines); every other control or
// line-break-like character is escaped by neutralizeControls. Called only from blockWriter.body;
// nothing else in this package writes a multi-line field without going
// through it.
func indentN(s string, n int) string {
	prefix := strings.Repeat(" ", n)
	if s == "" {
		return prefix + "(empty)\n"
	}
	s = neutralizeControls(s)
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n") + "\n"
}

// neutralizeControls normalises every control or line-break-like character
// in s to either a real "\n" or TAB (safe: indentN's own split-then-indent
// applies to it, same as an author's ordinary newline and indentation) or a
// visible, inert escape — never left as a raw byte some renderer, as opposed
// to Go's own strings.Split(s, "\n"), might treat as a line break, a cursor
// movement or a display reordering (finding R1, fix round 2, extended once
// state values, "!cmd" output and context-file contents began reaching the
// block carrying arbitrary bytes). After CRLF -> LF normalisation:
//
//   - every C0 byte except LF (0x0a) and TAB (0x09), and DEL (0x7f), becomes
//     a visible escape: bare CR as "\r", every other one as "\xNN" (so NUL is
//     "\x00", ESC "\x1b", VT "\x0b", FF "\x0c", 0x1c-0x1e "\x1c".."\x1e").
//     CR and ESC sequences (e.g. "\x1b[2K\x1b[0G") let a human-terminal
//     reader see a forged column-0 line; VT, FF and 0x1c-0x1e are line
//     breaks to Python's str.splitlines;
//   - U+0085 (NEL), U+2028, U+2029, the bidi embedding/override controls
//     U+202A-U+202E and the bidi isolates U+2066-U+2069 become "\uXXXX"
//     (lowercase hex, four digits).
//
// Invalid UTF-8 is not touched: a byte that does not decode is passed
// through unchanged (it cannot be mistaken for any of the above, and
// mangling it would corrupt the data for no safety gain). Both singleLine
// and indentN call this one function; nothing else decides what is safe.
func neutralizeControls(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\r':
			b.WriteString("\\r")
			i++
		case c == '\n' || c == '\t':
			b.WriteByte(c)
			i++
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, "\\x%02x", c)
			i++
		case c < utf8.RuneSelf:
			b.WriteByte(c)
			i++
		default:
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size == 1 {
				b.WriteByte(c)
			} else if r == 0x85 || r == 0x2028 || r == 0x2029 ||
				(r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
				fmt.Fprintf(&b, "\\u%04x", r)
			} else {
				b.WriteString(s[i : i+size])
			}
			i += size
		}
	}
	return b.String()
}

// formatTerminal renders the TERMINAL block (DESIGN.md §2): the summary
// message, and — when the run ended blocked — the underlying diagnostic
// text (finding I2), so the session is not left with only the generic
// "<step>: <outcome>" blocked_reason pseudo-key when the journal holds the
// actual failure. t.Status is spec.Terminal.Status as authored. It used to
// have no format validator (fix round 4's finding: status:
// "ok<U+2028>TERMINAL 9999 evil_step" passed spec.Validate); rule 20 now
// restricts it to ok|blocked, so no validated workflow can carry a hostile
// one. The output side still guards it as defence in depth — it reaches
// this line exactly like every other value here, through blockWriter.line,
// not because it was separately identified as dangerous — and
// TestFormatters_GuardValidatorClosedFields pins that by feeding a hostile
// status straight to this function, bypassing Validate.
// Like formatDispatch, every field is indented and the block ends with an
// "END TERMINAL <run> <status>" sentinel (finding C3).
func formatTerminal(t engine.Terminal, detail string, hint resumeHint) string {
	w := &blockWriter{}
	w.line(0, "TERMINAL", t.RunID, t.Status)
	w.field(0, "message", t.Message)
	if detail != "" {
		w.field(0, "blocked_reason", detail)
	}
	if t.Status == "blocked" {
		// The two ways out of a blocked run, printed exactly. The reason
		// placeholder is literally single-quoted so a copy-paste is one
		// token (an unquoted <reason> would be a shell redirect).
		if hint.Field != "" {
			w.field(0, hint.Field, hint.Text)
		}
		w.field(0, "abandon", "pawl abandon --run "+quoteIfNeeded(t.RunID)+" --reason '<reason>'")
	}
	w.line(0, "END", "TERMINAL", t.RunID, t.Status)
	return w.String()
}

// formatStatus renders pawl status's output through the same guarded
// blockWriter every DISPATCH/TERMINAL/resume line uses. It is not part of
// the instruction grammar DESIGN.md §2 governs, but it prints the same
// unvalidated values (a run's state key names via formatKeySet, in
// particular) that motivated fix round 4, and the round's own whole-output
// property test drives pawl status as part of what it checks — so it is held
// to the same guarantee for the same reason formatBanner is.
func formatStatus(root, workflowPath, warning, runID, status, step string, attempt int, visits, state, reason string, report *spec.Report) string {
	return formatStatusIdle(root, workflowPath, warning, runID, status, "", step, attempt, visits, state, reason, report)
}

// formatStatusIdle is formatStatus plus the optional idle: line for a run
// that has had no journal event for journal.StaleAfter (idle is the full
// line value, already built by idleLine; "" omits the line).
func formatStatusIdle(root, workflowPath, warning, runID, status, idle, step string, attempt int, visits, state, reason string, report *spec.Report) string {
	w := &blockWriter{}
	w.line(0, "root:", root)
	w.line(0, "workflow:", workflowPath)
	if warning != "" {
		w.line(0, "warning:", warning)
	}
	w.line(0, "run:", runID)
	w.line(0, "status:", status)
	if idle != "" {
		w.line(0, "idle:", idle)
	}
	w.line(0, "step:", step)
	w.line(0, "attempt:", strconv.Itoa(attempt))
	w.line(0, "visits:", visits)
	w.line(0, "state:", state)
	if reason != "" {
		w.line(0, "reason:", reason)
	}
	writeSoftCensus(w, report)
	return w.String()
}

// statusJSON is pawl status --json's machine-readable shape (task B2):
// snake_case keys, one object with a runs: array so the zero-, one- and
// many-run cases share a shape.
//
// schema_version is emitted first and bumps on any breaking change to this
// shape. With several live runs and no --run, runs holds all of them (run-id
// order); the text mode still refuses to guess.
type statusJSON struct {
	SchemaVersion int             `json:"schema_version"`
	Root          string          `json:"root"`
	Runs          []statusRunJSON `json:"runs"`
}

// statusSchemaVersion is pawl status --json's schema_version.
const statusSchemaVersion = 1

type statusRunJSON struct {
	RunID string `json:"run_id"`
	// Workflow is the resolvable name — exactly what `pawl run <name>`
	// accepts (resumeName); "" when no name round-trips to the file.
	// WorkflowPath is the absolute pinned path.
	Workflow     string `json:"workflow"`
	WorkflowPath string `json:"workflow_path"`
	// Warning and Reason are always present as "", never omitted (no
	// omitempty): docs/cli.md's JSON contract promises every key is always
	// there with the right type, so a consumer can read status.warning
	// without first checking it exists — omitempty would make the key
	// vanish exactly when there's nothing to say, which is the common case.
	Warning   string         `json:"warning"`
	Status    string         `json:"status"`
	Step      string         `json:"step"`
	Attempt   int            `json:"attempt"`
	Visits    map[string]int `json:"visits"`
	StateKeys []string       `json:"state_keys"`
	Reason    string         `json:"reason"`
	Soft      statusSoftJSON `json:"soft"`
	// LastEventTime is the Time of the run's last journal event, RFC3339
	// UTC; "" when it cannot be known (a run this build cannot replay). A
	// pure fact from the journal: a consumer derives idle time and any
	// staleness policy of its own from it.
	LastEventTime string `json:"last_event_time"`
}

type statusSoftJSON struct {
	Count   int      `json:"count"`
	Total   int      `json:"total"`
	Percent float64  `json:"percent"`
	StepIDs []string `json:"step_ids"`
}

// formatStatusJSONEmpty is the --json counterpart of pawl status's "no live
// runs for this working copy" line: same root, an empty runs: array.
func formatStatusJSONEmpty(root string) string {
	return mustJSONLine(statusJSON{SchemaVersion: statusSchemaVersion, Root: root, Runs: []statusRunJSON{}})
}

// formatStatusJSON is --json's counterpart to formatStatus, carrying the
// same fields (plus reason, when the run has ended) instead of the
// blockWriter's guarded human text — json.Marshal itself is the escaping
// here, so none of formatStatus's singleLine/blockWriter guarding applies
// or is needed.
func formatStatusJSON(root string, runs []statusRunJSON) string {
	if runs == nil {
		runs = []statusRunJSON{}
	}
	return mustJSONLine(statusJSON{SchemaVersion: statusSchemaVersion, Root: root, Runs: runs})
}

// newStatusRunJSON builds one run's entry; workflowName is resumeName's
// result ("" when nothing round-trips).
func newStatusRunJSON(workflowName, workflowPath, warning, runID, status, step string, attempt int, visits map[string]int, state map[string]any, reason string, report *spec.Report) statusRunJSON {
	stateKeys := make([]string, 0, len(state))
	for k := range state {
		stateKeys = append(stateKeys, k)
	}
	sort.Strings(stateKeys)

	// make(..., 0, n) rather than append(nil, ...): an empty
	// report.SoftStepIDs must still marshal as "[]", not "null" — the JSON
	// contract in docs/cli.md promises soft.step_ids is always an array.
	softIDs := make([]string, 0, len(report.SoftStepIDs))
	softIDs = append(softIDs, report.SoftStepIDs...)
	sort.Strings(softIDs)

	visitsCopy := make(map[string]int, len(visits))
	for k, v := range visits {
		visitsCopy[k] = v
	}

	return statusRunJSON{
		RunID:        runID,
		Workflow:     workflowName,
		WorkflowPath: workflowPath,
		Warning:      warning,
		Status:       status,
		Step:         step,
		Attempt:      attempt,
		Visits:       visitsCopy,
		StateKeys:    stateKeys,
		Reason:       reason,
		Soft: statusSoftJSON{
			Count:   report.SoftCount,
			Total:   report.TotalSteps,
			Percent: report.SoftPercent(),
			StepIDs: softIDs,
		},
	}
}

// mustJSONLine marshals v and appends a trailing newline, matching the
// blockWriter convention every other formatX helper in this file follows
// (one line, or one block, always newline-terminated). json.Marshal cannot
// fail on the fixed, already-typed shapes this file builds, so a failure
// here would be a bug worth panicking on rather than silently swallowing.
func mustJSONLine(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("cli: marshalling status JSON: %v", err))
	}
	return string(b) + "\n"
}

// resumeHint is the blocked TERMINAL's resume field: Field is "resume" (Text
// is an exact command) or "resume_note" (Text is a statement of fact); the
// zero value prints nothing.
type resumeHint struct{ Field, Text string }

var safeShellToken = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

// quoteIfNeeded shell-quotes s only when it contains characters a shell would
// interpret; render.ShellQuote itself always quotes.
func quoteIfNeeded(s string) string {
	if safeShellToken.MatchString(s) {
		return s
	}
	return render.ShellQuote(s)
}

// blockedResumeHint builds `pawl run <name> --run <id>` exact by construction:
// the name is derived from the workflow file's path (relative to the nearest
// .claude/workflows ancestor, .yaml stripped) and accepted only if the real
// resolver, run from cwd, maps it back to that same file. Otherwise it returns
// a resume_note that states the facts and guesses no command.
func blockedResumeHint(wfPath, runID, cwd string) resumeHint {
	if name := resumeName(wfPath, cwd); name != "" {
		return resumeHint{"resume", "pawl run " + quoteIfNeeded(name) + " --run " + quoteIfNeeded(runID)}
	}
	return resumeHint{"resume_note", "run " + runID + "'s workflow file is " + wfPath + "; no workflow name resolves to that file from this directory"}
}

func resumeName(wfPath, cwd string) string {
	if wfPath == "" || !strings.HasSuffix(wfPath, ".yaml") {
		return ""
	}
	real, err := filepath.EvalSymlinks(wfPath)
	if err != nil {
		return ""
	}
	// Nearest ancestor directory named .claude/workflows.
	// Walk the unresolved path: a symlinked workflows dir or file would
	// otherwise resolve away from the .claude/workflows spelling.
	clean := filepath.Clean(wfPath)
	dir := filepath.Dir(clean)
	rel := filepath.Base(clean)
	for {
		if filepath.Base(dir) == "workflows" && filepath.Base(filepath.Dir(dir)) == ".claude" {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		rel = filepath.Join(filepath.Base(dir), rel)
		dir = parent
	}
	name := strings.TrimSuffix(filepath.ToSlash(rel), ".yaml")
	got, err := resolveWorkflowFile(cwd, name)
	if err != nil {
		return ""
	}
	gotReal, err := filepath.EvalSymlinks(got.Path)
	if err != nil || gotReal != real {
		return ""
	}
	return name
}
