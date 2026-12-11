# NOTES — what this example exercises

> **Authoring exercise, not run.** This workflow is a design sketch: it validates (`pawl validate`), but no test runs it and its external dependencies are not stubbed. See [../README.md](../README.md).

## Current format

`manage-mr` now exercises: guards + invariants together; a `wait` step
parsed with `emits: pairs`; a multi-step review cycle capped at 20 round
trips by `max_visits:` on `trigger_coderabbit`, plus the workflow-level
`max_steps:` backstop (200); and a `human` step using `options_from:` +
`multi: true` over a runtime reviewer list. Every agentic step's prompt is now an inline
`description:` composed by the model at dispatch time, not a `prompts/*.md` file — there is no
`prompts/` directory in this example any more.

One nuance was lost simplifying from the older format:

- **Per-item fix retries.** The old `fix_issues_gate`/`fix_issues`/
  `fix_issues_push` triad tracked a retry budget *per finding* with a
  hand-rolled counter script, and could commit a partial round
  (`partial_committed`) while blocking only on the findings that ran out of
  budget. The single `fix_issues` agentic step now has one `attempts:` (per
  entry) and one `max_visits:` (total entries) budget for the *whole*
  worklist — a run either fixes everything it can and pushes, or exhausts
  and blocks the whole round. Per-item partial success is a later milestone.

Reviewer choice is no longer lost: `choose_reviewers` offers
`collect_reviewers`' own ranked username list via `options_from:` with
`multi: true`, so a human can approve any subset of it directly, and
`AskUserQuestion`'s always-present free-text "Other" covers naming someone
off the list or typing "skip" to decline for now — one `human` step and one
tiny deterministic router (`route_reviewers`) replace the old three-step
approve/alternate/decline detour.

---

`manage-mr` is the largest example workflow and stresses scale and fidelity: a
real GitLab merge-request lifecycle from a fresh branch to an assigned,
un-drafted MR. It is the format's stress test for the primitives that only
matter once a workflow has real branches, real loops and a real human in it.

**Guards and invariants, used for their two different jobs.** The `guards:`
deny the canonical spellings of "un-draft or assign reviewers" everywhere
except `assign_reviewer` — cheap, pre-hoc, and defeatable by indirection. The
`draft-until-assigned` invariant re-observes the MR after every step
completion and every `pawl submit`, and catches the *consequence* even when a
guard was bypassed. Neither primitive alone would be enough; the workflow keeps
both. A second invariant, `never-on-trunk`, checks that the feature branch is
not the target branch, `main` or `master`.

**A capped multi-step loop.** The CI-fix cycle (`fix_issues` →
`fix_issues_push`) and the comment-address cycle (`address_comments_collect`
through `address_comments_reply`) both re-enter through `trigger_coderabbit`,
then wait in `wait_for_mr`. The wait's `timeout:` bounds one stay there;
`max_visits: 20` on `trigger_coderabbit` bounds the number of round trips.

A cap on one step of a loop binds only if every other step in that loop allows
at least as many entries, because a step with no `max_visits:` defaults to 10.
So each step in the cycle declares its own:

- The comment-address steps allow 20, one per round trip.
- `fix_issues` and `fix_issues_push` allow 21: `ai_review_route` can send the
  run through them once before the first trip.
- `wait_for_mr` allows 40, because each `API_ERROR` re-poll enters it again.

**A `wait` step with a real payload.** `wait_for_mr`'s poller prints a line such
as `COMMENTS comment_count=3`: the token picks the outcome, and `emits: pairs`
parses the rest into the integer `comment_count`.

**A `human` step with a dynamic option list.** `choose_reviewers` uses
`options_from:` over a runtime-computed reviewer list, so the outcome is
the reserved token `chosen` and the actual pick lands in `writes:`,
branched on downstream.

See `design/format-spec.md` for the field reference these steps use.

## Pitfalls when writing the scripts

Reported from implementing this workflow against a real GitLab project. The
scripts here are placeholders, so these are guidance for whoever writes them.

- **`push-create.sh`: keep git off stdout.** `git push -u` prints its
  "branch ... set up to track" line on stdout, ahead of the JSON the script
  emits, so the step's output no longer parses as JSON. Send git's output to
  stderr (`git push -u ... >&2`) and print only the JSON on stdout.
- **`check-draft-invariant.sh`: ignore bot reviewers.** A bot (an AI review
  bot added as a reviewer, say) is not an assigned human reviewer. Filter by
  user type or an explicit bot list, or `draft-until-assigned` fires or passes
  wrongly.
- **`check-draft-invariant.sh`: exit 0 before the MR exists.** The invariants
  run after every step, including `entry`, when `mr_iid` and `project_path` are
  still empty (they default to `""`). The script must exit 0 when `mr_iid` is
  empty; otherwise every run blocks on its first step. The guard belongs in the
  script because only a command's first token is resolved against the
  workflow's directory.
- **Commit messages: decode JSON strings.** A multi-line message taken from a
  JSON-encoded string without decoding is committed with literal escape text
  (such as `\u000a`) instead of newlines. Decode it with `jq -r`, or write the
  message to a file and use `git commit -F`.
- **`preflight.sh`: `glab mr list` rejects `--state`.** Use `--merged`,
  `--closed` or `--all` (open MRs are the default), or
  `glab mr view --output json` for a known iid.
- **`refresh.sh`: green CI is not a review.** CI can pass before the AI
  reviewer has looked at the head commit. Emit `CLEAN` only once the reviewer
  bot has also posted its review or status for the current head sha;
  otherwise the MR is declared clean before any review exists.

## External dependencies (not shipped)

- Every script under `scripts/` is a placeholder that exits 1; the real logic is not shipped.
- Tools the sketch assumes on `PATH`: `glab` (GitLab API), a VCS CLI, and CodeRabbit on the target MR.
