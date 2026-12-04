package hook

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/dcferreira/agent-pawl/internal/guard"
	"github.com/dcferreira/agent-pawl/internal/spec"
)

// LiveRun is what the hook decisions need to know about one live run: one in
// the working copy the hook fired in, or (PreToolUse and Stop) one the
// payload's session drives in another working copy. It is built by the cli layer from
// disk (live/, heartbeat/, driver.json, plan.json) — this package never
// touches the filesystem.
type LiveRun struct {
	RunID, WorkflowID string
	Blocked           bool
	CursorStep        string
	CursorKind        string // spec step kind of CursorStep: "deterministic", "agentic", "wait", "human", "parallel"
	ActiveSteps       []string
	Guards            []Guard // empty when the workflow has no guards
	GuardsErr         error   // non-nil → fail closed for this run
	DriverSession     string  // "" when no driver.json
	// ContextDir is the run directory's context/ (where spilled DISPATCH
	// context lives), symlink-resolved by the caller; "" when it does not
	// exist or is not a real directory.
	ContextDir string
	// Opaque marks a run whose journal this build cannot read (written by a
	// newer pawl, or corrupt); OpaqueStatus is journal.RunRef.StatusText()
	// for it ("newer-format" or "unreadable"). Its cursor, guards and
	// enforcement setting are unknowable, so only the subagent VCS rule
	// applies to it: no guards, never a Stop block.
	Opaque       bool
	OpaqueStatus string
}

// Guard is one compiled guards[] entry. Each is its own single-guard
// guard.Table so the union rule in decideGuards can ask about one guard at a
// time — the Table API only reports the first denying guard of a set.
type Guard struct {
	Decl  spec.GuardDecl
	table *guard.Table
}

// CompileGuards compiles each guard separately, in declaration order. It
// returns the first compile error (naming the guard), as guard.Compile does.
func CompileGuards(decls []spec.GuardDecl) ([]Guard, error) {
	out := make([]Guard, 0, len(decls))
	for _, d := range decls {
		t, err := guard.Compile([]spec.GuardDecl{d})
		if err != nil {
			return nil, err
		}
		out = append(out, Guard{Decl: d, table: t})
	}
	return out, nil
}

// Decision is a hook verdict; Reason is set whenever Allow is false.
type Decision struct {
	Allow bool
	// Grant asks Claude Code to allow the call without a permission
	// prompt. Only a Read of a live run's spilled context file earns it;
	// it is the only permission pawl's hook ever grants.
	Grant  bool
	Reason string
	// GuardID is the id of the guard that denied, when a guard did ("" for an
	// allow and for every other deny). It exists for the opt-in payload
	// capture; it never changes what is decided.
	GuardID string
	// Consumed are the SubagentStop markers a Stop evaluation used up: every
	// marker for the payload's session that DecideStop was given, whatever
	// the decision. The caller must delete them all, so that a marker never
	// outlives the next Stop.
	Consumed []StopMarker
}

var allow = Decision{Allow: true}

// DecidePre applies the enforcement design's PreToolUse rules for a Bash
// call: the fail-closed rule for a run whose guards could not be loaded,
// the guard union across live runs, and the subagent VCS rule (which skips a
// blocked run: guards still apply to it, the VCS rule protects a run that is
// driving). A
// pawl-and-cd-only command (IsPawlOnlyCommand) is exempt from fail-closed so
// `pawl abandon` always works even when a run's guards are broken — but only
// when *every* segment is pawl/cd: `pawl status; rm -rf x` has a pawl
// segment too, but that must not exempt the unrelated, unchecked `rm -rf x`
// from fail-closed, or any stray segment would slip past a broken guard table.
//
// The same pawl-and-cd-only exemption covers the guards: a pawl invocation
// never executes a guarded action itself (deterministic steps run
// in-process, where this hook never sees them), so a guard's match: text
// that only appears in its arguments — a `pawl submit --json` summary, a
// `pawl run` key=value — must not deny the driver's own `pawl submit` and
// strand the run at its agentic cursor.
func DecidePre(runs []LiveRun, p Payload) Decision {
	if p.ToolName == "Read" {
		return decideRead(runs, p)
	}
	// Every rule below classifies a Bash command; any other tool call has
	// none (hooks.json matches Bash and Read, and Read is decided above, but
	// a payload is not trusted to have come through a matcher), so it is
	// never denied — not even by
	// the fail-closed rule for a run with broken guards.
	if len(runs) == 0 || p.ToolName != "Bash" {
		return allow
	}
	cmd := p.Command
	if !IsPawlOnlyCommand(cmd) {
		for _, r := range runs {
			if r.Opaque {
				continue // guards are unknowable for an unreadable run
			}
			if r.GuardsErr != nil {
				return Decision{Reason: fmt.Sprintf(
					"pawl: run %s's guards could not be loaded (%v); every command is denied until it is fixed or abandoned: pawl abandon --run %s",
					r.RunID, r.GuardsErr, r.RunID)}
			}
		}
		if d := decideGuards(runs, cmd); !d.Allow {
			return d
		}
	}
	if p.AgentID != "" && IsVCSMutation(cmd) {
		// A blocked run has no active steps: nothing is driving it, so a
		// subagent's VCS command cannot collide with the workflow's own
		// steps. Only a run that is not blocked (an opaque run's state is
		// unknowable, so it counts) denies, and the first such run is named.
		var r *LiveRun
		for i := range runs {
			if !runs[i].Blocked {
				r = &runs[i]
				break
			}
		}
		if r == nil {
			return allow
		}
		if r.Opaque {
			return Decision{Reason: fmt.Sprintf(
				"pawl: a subagent may not mutate VCS while run %s (%s) is live; that run's journal is %s (written by a newer pawl, or unreadable) so pawl cannot tell what it is doing. Upgrade pawl, or end it: pawl abandon --run %s",
				r.RunID, r.WorkflowID, r.OpaqueStatus, r.RunID)}
		}
		return Decision{Reason: fmt.Sprintf(
			"pawl: a subagent may not mutate VCS while run %s is live (running, step %s); leave commits to the workflow's own steps, or end the run: pawl abandon --run %s",
			r.RunID, r.CursorStep, r.RunID)}
	}
	return allow
}

// decideGuards applies the guard union rule across all live runs, per
// guard: a guard whose match: hits cmd denies it in its own run unless one
// of that run's active steps is in its only_in:. Such a deny is overridden
// only when some live run's active step permits a guard with the same
// match: pattern — a permit for a different pattern (another part of a
// chained command) does not count. A run with no guards is neutral, and a
// blocked run has no active steps, so it permits nothing.
func decideGuards(runs []LiveRun, cmd string) Decision {
	type denial struct {
		run *LiveRun
		g   spec.GuardDecl
	}
	var denials []denial
	permitted := map[string]bool{}
	for i := range runs {
		r := &runs[i]
		if r.Opaque {
			continue
		}
		for _, g := range r.Guards {
			if g.table.Denied(nil, cmd) == nil {
				continue // match: does not hit cmd
			}
			if g.table.Denied(r.ActiveSteps, cmd) == nil {
				permitted[g.Decl.Match] = true
			} else {
				denials = append(denials, denial{r, g.Decl})
			}
		}
	}
	for _, dn := range denials {
		if permitted[dn.g.Match] {
			continue
		}
		where := "no step"
		if len(dn.run.ActiveSteps) > 0 {
			where = "step " + strings.Join(dn.run.ActiveSteps, ", ")
		}
		allowed := "never allowed during this run"
		if len(dn.g.OnlyIn) > 0 {
			allowed = "may only run in step " + strings.Join(dn.g.OnlyIn, ", ")
		}
		return Decision{GuardID: dn.g.ID, Reason: fmt.Sprintf("pawl: denied by guard `%s` (run %s, %s): %s",
			dn.g.ID, dn.run.RunID, where, allowed)}
	}
	return allow
}

// SubagentStopCreditTTL is how long a SubagentStop marker may excuse a Stop.
// In every captured real failure (7 of 7) the last background subagent
// completed 0-5s before the blocked Stop: Claude Code fires SubagentStop and
// drops the task from background_tasks, but the completion notification is
// still queued and will wake the session. 60s is generous over that evidence.
// The bound exists because a marker no Stop has consumed yet (a result
// delivered mid-turn) must not excuse a Stop long after; every Stop
// evaluation consumes the session's markers in any case.
const SubagentStopCreditTTL = 60 * time.Second

// StopMarker is one recorded SubagentStop for a session. ID names it for
// deletion by the caller; DecideStop never interprets it.
type StopMarker struct {
	ID        string
	SessionID string
	Time      time.Time
}

// DecideStop refuses a Stop only for the session driving a run that is
// blocked waiting on its `pawl submit` (cursor at an agentic or parallel
// step), and at most once per turn (Claude Code sets stop_hook_active on
// any retry after a prior Stop refusal, so this package must honor it or
// risk looping the session forever). It also allows whenever the payload
// reports background work still in flight (BackgroundTasks) or a scheduled
// wakeup (SessionCrons): the session is legitimately paused waiting to be
// woken back up, not walking away — e.g. it dispatched the agentic step's
// work to a background subagent and ended its turn to wait for it.
//
// Those rules miss a delivery race: a background subagent can finish after
// the turn's last tool result but before the turn ends, so the Stop payload
// already omits it while its completion notification is still queued and
// will wake the session. markers are the SubagentStops recorded for sessions
// (by `pawl hook subagent-stop`); only if the Stop would otherwise be
// refused, a marker for p's session no older than SubagentStopCreditTTL at
// now excuses it. Every Stop evaluation — allowed by BackgroundTasks,
// SessionCrons or StopHookActive, excused by a marker, or blocked — reports
// all of p's session's markers in Decision.Consumed, so a marker never
// outlives the next Stop and at most one Stop per turn-end is excused.
// Residual hole: a foreground subagent's result delivered mid-turn leaves a
// marker that excuses that turn's Stop if the driver forgot to submit within
// SubagentStopCreditTTL. DecideStop does no I/O and reads no clock.
func DecideStop(runs []LiveRun, p Payload, markers []StopMarker, now time.Time) Decision {
	var consumed []StopMarker
	credit := false
	for _, m := range markers {
		if m.SessionID != p.SessionID {
			continue
		}
		consumed = append(consumed, m)
		if age := now.Sub(m.Time); age >= 0 && age <= SubagentStopCreditTTL {
			credit = true
		}
	}
	allowed := Decision{Allow: true, Consumed: consumed}
	if p.StopHookActive || p.BackgroundTasks > 0 || p.SessionCrons > 0 {
		return allowed
	}
	for _, r := range runs {
		if r.Opaque || r.Blocked || r.DriverSession == "" || r.DriverSession != p.SessionID {
			continue
		}
		if r.CursorKind != "agentic" && r.CursorKind != "parallel" {
			continue
		}
		if credit {
			return allowed
		}
		return Decision{Consumed: consumed, Reason: fmt.Sprintf(
			"pawl run %s (%s) is at step %s awaiting `pawl submit`. Finish it, or: pawl abandon --run %s",
			r.RunID, r.WorkflowID, r.CursorStep, r.RunID)}
	}
	return allowed
}

// decideRead grants a Read of a file pawl itself wrote for a live run: a
// spilled context entry (#89), which lives outside the working copy, so a
// dispatched subagent would otherwise hit a permission prompt (or, headless,
// a refusal). The grant needs p.ReadTarget, the caller-resolved regular file,
// to sit directly inside a non-opaque run's ContextDir. Anything else gets
// no decision; a Read is never denied, not even by the fail-closed rule for
// a run with broken guards, since that rule classifies Bash commands.
func decideRead(runs []LiveRun, p Payload) Decision {
	target := p.ReadTarget
	if target == "" || !filepath.IsAbs(target) {
		return allow
	}
	dir := filepath.Dir(filepath.Clean(target))
	for _, r := range runs {
		if r.Opaque || r.ContextDir == "" || !filepath.IsAbs(r.ContextDir) {
			continue
		}
		if dir == filepath.Clean(r.ContextDir) {
			return Decision{Allow: true, Grant: true,
				Reason: fmt.Sprintf("pawl: context file of live run %s (%s)", r.RunID, r.WorkflowID)}
		}
	}
	return allow
}
