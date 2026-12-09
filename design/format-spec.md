# Authoring format spec

Normative definition of *what the author writes*; `DESIGN.md` defines *what the engine does*, and
`docs/` teaches. A workflow is **one YAML file, pure data**. Step implementations (shell scripts) are
referenced by path; an agentic step's prompt is not one of them (§B.6). Sequencing and branching live
only in `next:` / `outcomes:` / `catch:`. New to `pawl`? See `docs/README.md`.

---

## A. Concept model — eight nouns

| Noun | Description |
|---|---|
| **Workflow** | One YAML file naming its `args:`, its state, a start step, its steps and its terminals. The unit you author, validate and run. |
| **Step** | A named state that does one thing and is either running, satisfied, or failed. |
| **Kind** | Which of **five** executors runs the step: `deterministic`, `agentic`, `wait`, `human`, `parallel` (§C). |
| **Outcome** | A named result of a step that selects the next step. Which kinds produce which outcomes: §C. |
| **State key** | A value the run carries, declared up front, read and written by steps: `string`/`integer`/`number`/`boolean`/`json`. `args:` are read-only state keys; a `default:` counts as a write. |
| **Postcondition** | A command or predicate the **engine** evaluates before it will leave the step; `soft:` labels one judgement-bounded (§B.7). |
| **Guard** | A command pattern that may only run while its designated steps are active — or, with `only_in: []`, nowhere. Pre-hoc, pattern-matched, advisory. |
| **Invariant** | A condition that must hold for the whole run, re-checked after every step; breaking it sends the run to `BLOCKED`. |

Not nouns: hook, state file, lock, session id, poller, attempt counter, run id — the engine owns
them. There is no working-tree noun (the engine never touches files; only steps do — §B.8) and no
read-set noun: the engine derives what a step reads from the `${key}` occurrences in its `run:`,
`description:`, `context:`, `postcondition:` and `question:`.

---

## B. The rules

### 1. One stdout grammar, for `deterministic` and `wait`

The two kinds that run a shell command. The engine reads the **last non-empty line** of stdout;
everything else is logged, never parsed.

```
<line> ::= [TOKEN] [payload]
```

`TOKEN` is present if and only if the step declares author-named `outcomes:` (names other than the
reserved `success` / `failure` / `timeout` / `exhausted` / `partial` / `chosen`). Which TOKENs a script may then
print is the rule under "Which tokens a script may print" in §C: an author-named `outcomes:` key, `failure`, or
`success` if declared. The `payload` is parsed per `emits:`:

| `emits:` | payload shape |
|---|---|
| `json` (default) | a JSON object whose keys are a subset of `writes:` |
| `pairs` | whitespace-separated `k=v` tokens; values are whitespace-free scalars only |

**`pairs` grammar (frozen).** The payload is split on runs of whitespace (Go `strings.Fields`); each
token must contain `=`, else the step fails as unintelligible stdout. The key is everything before
the **first** `=` and the value everything after it, so a further `=` belongs to the value
(`url=a=b` writes `a=b`). A key must be in `writes:`; an empty value (`k=`) is a value like any
other (an empty string, or a coercion error for a non-`string` type). A key repeated in one line is
not an error: the **last** occurrence wins. Because tokens split on whitespace, a value cannot
contain a space, tab or newline; anything that must (free text, a diff, a multi-line message) or
that has structure (a list, an object) uses `emits: json`.

`emits:` is the **maximum** payload shape, not a per-emission obligation: a TOKEN-only line is valid
under both modes, writes nothing, and leaves the declared keys at their previous values or their
`default:`. A step that writes nothing declares no `writes:`.

Values are coerced to the declared `state:` type and rejected loudly if they do not fit — the engine
never quietly stringifies an integer or reinterprets a string. **The coercion table (frozen):**

| declared type | `emits: json` | `emits: pairs` | `agentic` submit (JSON object) |
|---|---|---|---|
| `integer` | a JSON number that parses as a base-10 `int64` (`3` yes; `3.0`, `1e2` no); a JSON string, whitespace-trimmed, parsed the same way (`" 3 "` is 3); anything else rejected | the token value, whitespace-trimmed, parsed as a base-10 `int64` | as for `emits: json`: submit decodes numbers keeping their written text, so a JSON number must parse as a base-10 `int64` (`3` yes; `3.7`, `1e2` rejected, not truncated; any value in the `int64` range is kept exactly), or a string as above; anything else rejected |
| `number` | a JSON number as `float64`; a JSON string, whitespace-trimmed, via `strconv.ParseFloat`; anything else rejected | the token value via `strconv.ParseFloat` | a JSON number as `float64`; or a string via `strconv.ParseFloat`; anything else rejected |
| `boolean` | a JSON `true`/`false`; a JSON string, whitespace-trimmed, via `strconv.ParseBool` (`1 t T TRUE true True 0 f F FALSE false False`); a JSON number is rejected | the token value via `strconv.ParseBool` | a JSON `true`/`false` **only** — a string is rejected (frozen: unlike `emits:`, no `ParseBool` strings) |
| `string` | a JSON string; a JSON number is accepted and stored as its own written text (`42` becomes `"42"`); `true`/`null`/arrays/objects rejected | the token value, verbatim | a JSON string; a JSON number is accepted and stored as its own written text, as for `emits: json` (`42` stays `"42"`, `1000000` stays `"1000000"`, `1e6` stays `"1e6"`); anything else rejected |
| `json` | any JSON value, kept as-is (numbers keep their written text) | the token value parsed as exactly one JSON value (trailing data such as `k={"a":1}x` or `k=1,2` is a type error) | any JSON value, kept as-is |

A value that does not fit fails as unintelligible stdout (`emits:`) or a failed submit (`agentic`),
naming the key, the value and the declared type; nothing is written.

**Control characters.** State keeps real newline (LF) and TAB characters in a value. Every other C0
control character (U+0000–U+001F) and DEL (U+007F) is stored as a visible `\u00XX` escape, uniformly
for `emits: json`, `emits: pairs` and `agentic` submit, for `string` values and for every string inside
a `json` value (object keys included). A multi-line `string` therefore just works; there is no need
for a `type: json` workaround. There is no migration: a value an older `pawl` (≤ 0.7) already stored
with a literal `\u000a` stays literal on resume. The engine's *output* boundary — the `DISPATCH` /
`ASK` / `TERMINAL` / `WAIT` block writer — separately neutralises into visible escapes every control
character except LF and TAB, plus DEL, U+0085, U+2028/U+2029 and the bidi controls U+202A–U+202E and
U+2066–U+2069, and keeps a multi-line value indented beneath its header so it can never forge a
column-0 instruction or sentinel line.

A `string` value is also rejected when it is longer than its `max_length:` — counted in Unicode code
points (like `wc -m`) on the value as stored (a newline counts as 1). The cap is the tighter of the
`state:` entry's and the writing step's own typed `writes:` entry's; it fails exactly like a type
mismatch (`key "title": value is 80 characters, longer than max_length 72`).

**Non-zero exit is always `failure`**, whatever was printed; token parsing happens only on exit 0.
Distinct non-zero exit codes do not select distinct outcomes — one signalling mechanism, not two.
When the step declares `retry:`, a non-zero exit is instead a hard failure retried per §B.16; this
rule is what applies once `retry:`'s attempts (if any) are exhausted.

### 2. `${key}` substitution — exactly where, and how

**Works in:** `run:`, `poll:`, `check:`, `postcondition:` (the `command:` string and the values of
`equals:`), `description:` (rendered before it is printed in the `DISPATCH` block), every `context:`
entry — including inside a `!cmd` string, resolved **before** the command runs — `question:`,
`attempt_key:` templates, and terminal `message:`.

**Does not work in:** `id:`, `kind:`, `next:`, `outcomes:` keys or targets, `catch[].next`, guard
`match:`, or any path the validator must resolve statically — the graph and the file set must be
knowable without running anything.

**Rendering.** In *shell* contexts (`run:`, `poll:`, `check:`, `postcondition.command`) the value is
substituted as **one shell-quoted token**. In *prose* contexts (`description:`, `question:`,
`message:`) the raw value is substituted, JSON pretty-printed. `$${` renders a literal `${`.

**Numbers render by declared type, never in exponent form.** An `integer` state/arg value renders
as a plain decimal integer (`1000000`, `123456789`, `-5`). A `number` renders as the shortest
decimal that round-trips exactly, never exponent form (`1e6` renders `1000000`, `0.1` renders `0.1`,
`1e-7` renders `0.0000001`). This holds in shell, `$PAWL_<KEY>` and prose contexts alike, and
regardless of how the value was stored (the engine rebuilds state from the journal on every
invocation).

**Never additionally double-quote a `${key}` in a shell context.** The substitution already is a
single shell-quoted token (e.g. `'value'`), so `${key}` should stand alone, or be concatenated only
with literal text outside any quotes (`origin/${branch}` is fine). Writing `"${key}"` embeds the
rendered value's own quoting *inside* a second, literal pair of double quotes; the shell then
re-interprets the result, and command substitution (`$(...)`/backticks) inside the value stays live
even though the value was single-quoted — turning a `${key}` sourced from a `state:` key (e.g. one an
agentic step wrote) into a command-injection vector, and, even when the value is inert, silently
breaking equality checks like `[ "${key}" = true ]` (the comparison sees the literal apostrophes,
never `true`). See `docs/dogfood.md`'s "traps" section for a worked example.

**Engine-provided pseudo-keys**, readable everywhere, never declared and never written by a step:
`run_id`, `step`, `attempt`, `visits`, `last_error` (a `branches:` branch's or `foreach:` item's own result never sets it; a failed `branches:` group sets it to a summary — §B.15), `blocked_reason`. Two more, `item` and
`item_index`, are scoped to a `foreach:` body's own fields and reserved everywhere else (§B.15,
§H rules 27, 38).

In a terminal's `message:`, `step`, `attempt` and `visits` are not about a step of the run: `${step}` is
the terminal's id, `${attempt}` is `0`, and `${visits}` is the visit count of the step that routed to the
terminal (for an invariant block, the step the cursor was at) — not the run's total step entries.

**`blocked_reason`** is set by the engine, and only the engine, when a run enters `BLOCKED`: the
violated invariant's `message:`, or a fixed engine string naming the step and outcome (e.g.
`"wait_for_ci: timeout"`, `"fix_tests: exhausted"`). It is always set by the time a `blocked`
terminal's `message:` is rendered.

**Environment export (frozen).** Each command — a `run:`, a `poll:`, a `check:` or postcondition
`command:`, a `!cmd` context entry — is exported, as `PAWL_<KEY>` (upper-cased), **only the keys that
command's own template references via `${key}`**: not every state key, and not keys the step reads
elsewhere (its `description:`, another command). A pseudo-key (`run_id`, `step`, `attempt`, `visits`,
`last_error`, `blocked_reason`, and `item`/`item_index` in a `foreach:` body) is exported the same way
when the template references it, and not otherwise. The reason: exporting all state would put large
`json` values (a 126 KB diff, say) into every command's environment, and Linux caps one environment
string at 128 KiB (`MAX_ARG_STRLEN`), failing the exec. A script that wants a key in its environment
names it in its own command (`${branch}` in `run:` also makes `$PAWL_BRANCH` available). That is why every key name in `state:`, `args:` and `writes:` must be identifier-like —
letters, digits and `_`, not starting with a digit (`^[A-Za-z_][A-Za-z0-9_]*$`; rule 21). `${key}`
itself parses any text up to the closing `}`, so this restriction is enforced by `pawl validate`, not
by the substitution grammar.

**Reserved key names** (`state:`, `args:`; §H rules 38, 39). A key may not be an engine pseudo-key
name, matched case-insensitively (`run_id`, `step`, `attempt`, `visits`, `last_error`,
`blocked_reason`, `item`, `item_index`; `Attempt` is rejected too, since both export as `PAWL_ATTEMPT`);
may not start with `_`; and may not export as an environment variable `pawl` itself reads
(`PAWL_ENFORCEMENT`, `PAWL_STATE_DIR`, and the plugin launcher's `PAWL_WRAPPER_ACTIVE` — reserved by
name, so the keys `enforcement`, `state_dir` and `wrapper_active` are rejected). Two keys across `state:` ∪ `args:` that are equal case-insensitively, or the same key
in both, collide on one `PAWL_<KEY>` and are rejected.

**Script base (frozen).** For `run:`, `poll:`, `check:`, a postcondition `command:` and a `!cmd`
context entry, the engine decides on the *unrendered* template whether the first token is a path: if
it contains a `/` (after substituting any `${key}` in it, raw) and is not absolute, it is resolved
relative to the **workflow file's directory** and then shell-quoted as one token (`scripts/x.sh a b`
runs `<workflow dir>/scripts/x.sh`). A bare command name (`git`, `jq`, `sh`) is left alone and found
via `PATH`; an absolute path is used as is. Only the first token is rewritten: every other argument
is passed through, and the command's working directory is always the working-copy root (never the
workflow's directory). A plain (non-`!cmd`) `context:` entry is a file path, relative to the workflow
file's directory unless absolute. For a file produced during the run, use `!cmd cat <path>` or a
`${key}` path; a literal path must exist at validate time (§H rule 16).

**Forward-compatibility promise.** Any environment variable `pawl` reads in future is named
`PAWL__<NAME>` (double underscore). `state:`/`args:` keys may not start with `_`, so they can never
collide with one. `PAWL_ENFORCEMENT`, `PAWL_STATE_DIR` and `PAWL_WRAPPER_ACTIVE` predate this rule and are reserved by
name.

### 3. Deterministic steps get named outcomes

A `deterministic` step with author-named `outcomes:` takes its outcome from the stdout TOKEN of §B.1 —
the only way a step selects among more than success and failure.

### 4. Attempts, visits, and the two backstops

**`attempts:`** re-runs the *same step* when its postcondition fails, with the failure text appended
to the next attempt's `DISPATCH` block (agentic) or environment (deterministic). Keyed
`(run_id, step_id, attempt_key)`, it is:

- persisted for the life of the run, and crash-safe;
- **not** scoped to the incoming edge: re-entering a step by any edge continues the same countdown,
  provided `attempt_key` resolves the same;
- **not advanced by a crash** — the re-run after an interruption is *the same attempt number*;
- cleared when the postcondition passes and the step leaves by a non-`catch` edge, and reset
  wholesale only by `--fresh`.

**`attempt_key:` is automatic**: a hash of the postcondition's failure text, whitespace normalised, so
the same failure continues a countdown and a different one starts a fresh budget. Where the failure
text is noisy, `attempt_key: "${some_key}"` overrides it with a rendered template. An agentic `foreach:`
body's budget is per item — keyed `(run_id, foreach step, item index, attempt_key)` (§B.15).

**`max_visits:`** caps how many times a step may be *entered* in one run, counting every entry from
any edge. Default **10**. It is the cap on a cycle, since every cycle re-enters through at least one
step; two entry points to one cycle means two independent caps. Re-entering a step that a crash interrupted
is the same visit, not a new entry (like an attempt, a crash does not advance it); resuming a *blocked*
run is a fresh visit.

**`max_steps:`** is a workflow-level backstop on total step entries in a run. Default **200**.

Exceeding either cap produces the reserved outcome **`exhausted`** on the step that would have been
entered. Route it in `outcomes:` or `catch:`; with no route it goes to `blocked`.

### 5. `human` steps map 1:1 onto `AskUserQuestion`

A `human` step is what Claude Code's `AskUserQuestion` tool offers: a list of options, optionally
multi-select, and an always-present free-text "Other" (no field turns "Other" off). All of it is
Milestone 1.

- Exactly one of `options:` (a static inline list) or `options_from:` (a state key holding a list of
  strings, resolved at ask time) is required. `multi:` defaults to `false`.
- **Static `options:` with `multi: false`** — the chosen option is the outcome token, routed via
  `outcomes:` exactly as for `wait`. A free-text "Other" answer instead yields the reserved token
  `chosen` and the typed text goes to `writes:`; `writes:` is therefore required whenever a `chosen:`
  route exists.
- **`options_from:` or `multi: true`** — the outcome is *always* `chosen`. The answer (a single value,
  a list, or free text, including free text mixed into a multi-select list) goes to the one `writes:`
  key, typed `string` for a single free-text/static answer or `json` when the value can be a list.
  Branch on the written value from a following `deterministic` router step (§B.6).
- `timeout:` is **required** and must be a valid Go duration greater than zero (§H rule 36), and `timeout` is a reserved outcome. On `timeout` nothing is written.
- **The answer, on the wire.** `pawl submit` (the same command as for `agentic`, no new subcommand)
  accepts a JSON object `{"selected": ["Option Label", …], "other": "free text"}`: `selected` is the
  picked static/dynamic option label(s), verbatim; `other` is present whenever a free-text "Other"
  answer was given, and may sit alongside a non-empty `selected` on a `multi: true` step mixing a
  listed pick with free text. On a plain static single-select with no `chosen:` route (e.g. the
  `choose_reviewer` example in §E: `writes: [reviewer]`, no `chosen:` at all), a normal option pick
  still writes that option's label into `writes:` if one is declared — `writes:` is populated on every
  non-`timeout` path a declared key exists for, not only via the free-text/`chosen:` route.
  `timeout:` itself is enforced at `pawl submit` time (there is no background poller for `human`, unlike
  `wait`): the deadline is the `HUMAN_ASKED` journal event's own recorded time plus the parsed
  `timeout:` duration.

### 6. `agentic` steps yield only `success` / `failure`

An `agentic` step has exactly two outcomes: `success` (the return validated, the postcondition
passed) and `failure`. Declaring author-named `outcomes:` on one is a hard validator error whose
message names the fix: **put the routing in a following `deterministic` step** that reads the agentic
step's typed `writes:` and prints a token — otherwise the branch is chosen by the actor that did the
work.

**The step carries a `description:`, not a verbatim prompt.** `description:` is an inline, multi-line
YAML string (`${key}` substituted at dispatch time). The main agent composes the actual subagent
prompt from it and the gathered `context:` as given — an entry too large to print in full is handed
over as the path of a file holding its exact bytes, and passing that path for the subagent to read
is passing the context as given — adding only mechanical harness details (working
directory, how to return JSON), never its own hints, questions or scope rules, which would steer the
subagent where the author did not ask and which the engine cannot see — then dispatches honouring the
`subagent_args:` map exactly as given. No engine guarantee rests on the prompt text: they rest on the
`writes:` return schema (validated by `pawl`), the postcondition (evaluated by `pawl`) and the guards.

The engine passes `subagent_args:` through to the `DISPATCH` block **verbatim and uninterpreted** —
extra arguments for the subagent launch, no engine opinion on harness vocabulary. In Claude Code
these are typically `model`, `tools`, `effort`; other harnesses use whatever they need. Every
agentic step runs as a subagent. The one rule the `PreToolUse` hook keeps on a subagent is the
VCS-mutation deny, which applies whenever any run that is not blocked is live for the working copy, not only while an
agentic step is live (DESIGN.md §5); nothing in `subagent_args:` is engine- or hook-enforced.

**A `!cmd` context entry's failure is shown, not hidden.** The command's stdout is always the context
body. When it exits non-zero or hits the wall-clock ceiling, `pawl` additionally prints an
engine-written status line under that context item in the `DISPATCH` block —
`(context command exited N)` or `(context command timed out)` — so the subagent can tell a failed
command's partial output from a clean one. A command that cannot even be started (or a context file
that cannot be read) still blocks the dispatch. The status line is the engine's, never part of the
command's own output.

### 7. `soft: true` — what it costs

A soft postcondition is still *executed* and still gates the transition; failure retries and routes
exactly as a hard one does. `soft:` changes bookkeeping only: `pawl validate` prints a census (count,
percentage, list) and the run's terminal summary prints `N of M steps advanced on a soft
postcondition`. `postcondition: "true"` plus `soft: true` is the floor, and it is counted.

`postcondition:` is **required on `agentic`**, **optional on `deterministic` and `wait`**, and
**not accepted on `human` or `parallel`** (§H rule 30); `soft:` requires a `postcondition:` (rule 31). `soft:` has two spellings of one field: at step level (`soft: true` beside `postcondition:`), or inside the map form (`postcondition: {command: …, soft: true}`). If only one is written, it applies. If both are written, the one inside `postcondition:` wins, even when it says `false` and the step-level one says `true`; the two are not compared and a disagreement is not a validate error. Write it in one place. On `deterministic`, exit 0 is success unless declared; add one to check the command's
*effect* when exit code alone can't — e.g. after `git push`:
`[ "$(git rev-parse origin/${branch})" = "$(git rev-parse HEAD)" ]`, or after a PR create: the
returned URL resolves. On `wait` the outcome *is* the check, and a `human` step's answer is; there is no effect to verify.

### 8. Fix-forward across a crashed or abandoned attempt

**The engine never touches files in the working tree. Only steps do.**

- Attempt N+1 runs on the tree exactly as attempt N left it, and its `DISPATCH` block (agentic) or
  environment (deterministic) carries attempt N's postcondition failure text.
- On crash and resume, the interrupted attempt is re-run on the tree as it currently stands, and the
  `DISPATCH` block/environment says a previous attempt was interrupted and current state should be
  inspected first.
- Fix-forward is the only semantics, for every kind, all the time; there is nothing to opt out of.

The engine guarantees declared state keys, `args:` and the counters, and nothing about the working
tree; nothing rolls back a push, an API call or a posted comment. Idempotent scripts and
postconditions that *re-observe reality* — `glab mr view … | jq -e '.state=="opened"'` rather than a
flag the script set itself — are what make a re-run safe.

### 9. `args:` — workflow arguments

A top-level `args:` block, typed exactly like `state:`, each entry taking `type:` plus either
`default:` or `required: true`. Bound on the command line as `key=value`: `pawl run manage-mr
mr_url=https://…`. They enter run state at run start as read-only state keys; no step may write one.
A missing `required:` arg refuses to start and prints a usage line listing every arg, its type and
its default. Its job is to put "what do I pass in" at the top of the file.

### 10. Guards deny; invariants catch

A guard is a regexp over the command string, matched unanchored anywhere in it (Go's `regexp`
package: RE2 syntax, close to POSIX ERE but with no backreferences). `only_in: [step, …]` allows the
pattern only while one of
those steps is active; `only_in: []` denies it for the entire run, in every step. A guard catches the
canonical spelling of an action and nothing else: variable indirection, `$()`, base64 and a renamed
binary all defeat it. **Invariants are the layer that holds**, because an invariant runs a command
that re-observes real external state.

Before matching, `internal/guard.Table.Denied` normalises shell backslash-newline line
continuations — a `\` immediately followed by `\n` or `\r\n` — by deleting the backslash and the
newline entirely: nothing is inserted in their place, so whatever whitespace already sits on either
side of the continuation is all that remains. `\` + `\n` is what POSIX sh itself joins when it
splices a continued line; `\` + `\r\n` is deleted the same way, but that half is a pawl-specific
allowance for CRLF-terminated input, not something a real shell does — in `\` + CR + LF the CR is an
ordinary character, so POSIX sh does not treat the pair as a continuation and does not join the
line. A guard whose `match:` only fires once the two halves are joined into one word, e.g. `git
push` against `git pu\` + newline + `sh origin`, is denied; the same command with the continuation
left alone does not contain `git push` as a substring at all. This is a normalisation of the command
string, not a change to the regexp engine's flags: `.` still does not match `\n`, and `^`/`$` still
anchor only at the ends of the whole string — unless the pattern itself sets `(?s)`/`(?m)`, which RE2
inline flags let an author's `match:` do. A plain newline with no preceding backslash (e.g. two
shell commands separated by a bare newline, or a `&&` chain broken across lines without a trailing
`\`) is left alone; an unanchored `match:` still finds a hit on whichever line it falls on, because
substring search does not stop at `\n` — only `.` and the anchors do.

This normalisation is syntactic, not a full shell parse, and that is a known imprecision: the matcher
does not track quoting, so a backslash-newline inside single quotes, a quoted heredoc body, or after
an escaped backslash is deleted as if it were a continuation, even though POSIX sh would not join the
line in any of those cases (and, as above, POSIX sh would not join a backslash-CRLF pair at all —
deleting that pair is pawl's own CRLF-input allowance, not a POSIX sh behaviour this is mimicking).
For the escaped-backslash case, `echo a\\` + newline + `git push` is, to a
real shell, a literal trailing backslash ending one command followed by a second command on the next
line — but `internal/guard` still deletes that newline, because the regexp has no way to tell an
escaped backslash from an unescaped one. The same blind spot applies inside single quotes and quoted
heredocs: a literal `\` + newline in `echo 'git pu\` + newline + `sh'` is joined the same way, so a
guard for `git push` can be denied by a quoted string that a real shell would never treat as that
command. Guards match the canonical spelling of a command and nothing else (see the paragraph above);
this is one more way, alongside `$()`, variable indirection and base64, that a guard's `match:` can be
defeated or given a false positive by someone constructing the command text specifically to exploit
it.

Invariants are evaluated by the engine after every step completion and after every `pawl submit`.
Exit 0 holds; non-zero violates; a check that *cannot run* — missing script, unparseable output,
network error — counts as violated. A violation blocks the run with the invariant's `message:` as the
reason.

For a `kind: parallel` step, "after every step completion" means once, when the whole group joins
(§B.15) — not once per branch, as each branch's own `pawl submit` lands. A parallel group's branches
are dispatched all at once and its join is all-or-nothing (§B.15): checking invariants per branch
would let the first branch's submit trip a violation and block the run while sibling branches were
still outstanding and already dispatched, so their own eventual submits would land against a run the
engine had already ended blocked. Checking once at the join, after every branch has already
transitioned, keeps the group's own side effects fully accounted for before an invariant gets a say.

### 11. No fall-through: every step names its own routes

Every step must have exactly one of `next:` or a complete `outcomes:` map. "Complete" means every
outcome that kind can actually produce is routed: for `deterministic`, every author-named token; for
`wait`, every named token plus `timeout`; for `human`, every static option plus `timeout` (and
`chosen:` whenever it is producible — §B.5); for `agentic`, `next:` only. `done` and `blocked` are
the only terminal targets.

Two reserved outcomes are exempt, each having an explicit engine-wide default: **`failure`**, handled
by `catch:` (default `failure → blocked`), and **`exhausted`** on hitting `max_visits:`/`max_steps:`
(default `blocked`). An author may still route either explicitly. Every *other* producible outcome
falls under validator rule 3b. There is no implicit fall-through to the next step in the list and no
implicit "the last step goes to `done`".

### 12. `BLOCKED` is paused, not terminal

A run enters status `BLOCKED` on a `blocked` transition (author-routed, e.g. `timeout: blocked`), an
invariant violation, or an unrouted `exhausted`/`failure`. Something unexpected happened; the run is
paused for review before continuing — it is not a dead end.

- `pawl status` shows the reason and the step it stopped at.
- `pawl run <name>` **resumes at the step that produced the `blocked` outcome**, with that step's
  `attempts:` counter reset to 1, journalled as a user intervention (DESIGN.md §4). It resumes when
  exactly one run resolves for this working copy; `--run <id>` is only needed to disambiguate.
- While `BLOCKED`, `PreToolUse` keeps denying guarded commands — the run is still live. The `Stop`
  hook does **not** refuse.
- `pawl abandon --run <id>` ends a blocked run for good, same as any other live run.
- `pawl run <name> --from <step>` (1.1) moves a live run to its current step or to a top-level step
  it has already entered, and continues there: state kept, no counter reset. Invariants are not
  checked on the move itself, only from the target on, as on any run. See docs/cli.md.

`terminal: {status: ok|blocked, …}` (§D) names the *message shown on reaching that outcome*; `done`
is the one status that is final. The step ids `done` and `blocked` are reserved for the implicit
terminals, and a step id may not equal any declared `terminal:` key (§H rule 37). A declared
`terminal: {done: …}` or `{blocked: …}` is allowed: it overrides the implicit terminal's message and
status.

### 13. `pawl poll` submits for itself; the model never does

For a `wait` step the model runs `pawl poll --run <id> --step <step>`, never `pawl submit`. The poller
re-runs `poll:` every `every:`, reads each iteration's last non-empty stdout line per §B.1, and the
first iteration whose line carries a routed token ends the loop; `pawl poll` then submits on its own
behalf (DESIGN.md §3).

### 14. Conditionals and warnings are patterns, not fields

- **A conditional step** is preceded by a `deterministic` router printing `ask` or `skip`, with
  `outcomes: {ask: confirm_story, skip: launch}` — the skip is a visible edge.
- **A non-blocking warning** is a `json` state key with `default: []`, appended to by whichever script
  noticed and rendered in the terminal `message:`; `default:` counts as a write, so it validates.

### 15. `parallel` steps fan out and join all-or-nothing

A `parallel` step names `branches: [step, step, …]` — at least 2, each a **declared, already-existing
`deterministic` or `agentic` step** (no nesting: a branch cannot itself be `wait`, `human` or
`parallel`). The parallel step owns routing and retry for the whole group; each branch owns none of
its own — a branch step declares no `next:`, `outcomes:`, `catch:`, `attempts:`, `attempt_key:` or
`max_visits:` (all rejected by the validator — §H). A branch may not be the workflow's `start:` step,
may not be listed twice in the same `branches:`, and may be claimed by at most one `parallel` step in
the whole file.

```yaml
- id: fanout
  kind: parallel
  branches: [branch_a, branch_b, branch_c]   # ≥ 2, each declared elsewhere, deterministic or agentic
  next: join
- id: branch_a
  kind: deterministic
  run: echo "branch_a_result=$(wc -l < README.md | tr -d ' ')"
  emits: pairs
  writes: [branch_a_result]
  postcondition: {all_set: [branch_a_result]}
  # no next:/outcomes: here — fanout owns routing for the whole group
```

**Dispatch.** Every branch is entered together, under the owning `parallel` step's own attempt/visit
counters (branches carry no independent budget). A deterministic branch runs to completion
in-process, immediately. Every agentic branch is rendered into the **same** `DISPATCH_PARALLEL` block
(DESIGN.md §2–§3) — one dispatch naming all outstanding agentic branches at once, so the model fires
them as genuinely concurrent subagent calls, not a sequential loop. `pawl submit --step <branch-id>`
reports one branch's result; branch step ids are globally unique, so no new flag is needed to
disambiguate which branch a submission belongs to.

**Join, all-or-nothing.** The group's outcome resolves only once every branch has transitioned — a
still-outstanding agentic branch always leaves the run parked, never abandoned. The outcome is
**`success`** iff every branch's own resolved outcome was `success` (a branch's stdout TOKEN plays no
role: with no `outcomes:` of its own, a branch resolves only to `success`/`failure`), otherwise
**`failure`**. There is no partial-success outcome and no per-branch route — the `parallel` step
itself produces exactly `success` / `failure`, routed by its own `next:` or an `outcomes: {success:
…, failure: …}` map exactly like `deterministic`. If a decision needs to see which *branch* failed or
what a branch wrote, route from a following `deterministic` step that reads the branches' `writes:`.

**`${last_error}` and branches.** A branch's postcondition result never sets the run-wide
`${last_error}` (a branch's journaled `POSTCONDITION` is scoped to its group, like a `foreach:` item's).
A *failed* `branches:` group sets it, once, to a summary of the failed branches in `branches:` order —
`branch "lint": <text>; branch "test": <text>` (`branch "x" failed` for a branch with no text) — so
the group's `catch:`/`outcomes: failure:` target can read it. A successful group clears it, as a passing postcondition would.

This is the full extent of `kind: parallel`'s `branches:` form as shipped: one branch group, one
join, all-or-nothing.

**`foreach:` — the alternative to `branches:` (deterministic and agentic bodies run in this build).** A
`parallel` step declares exactly one of `branches:` / `foreach:`:

```yaml
- id: fanout
  kind: parallel
  foreach: {over: files, body: lint_one, collect: lint_results, max_items: 20}
  outcomes: {success: next, partial: triage, failure: blocked}   # partial must be routed
- id: lint_one
  kind: deterministic
  run: ./lint.sh ${item}                # ${item} / ${item_index}: body only
  writes: [lint_result]                 # captured per item into lint_results, never global
  postcondition: {all_set: [lint_result]}
```

`over:` and `collect:` each name a declared `json` `state:` key (distinct, and nothing else writes
`collect:`); `max_items:` (default 20, ≥ 1) caps the list length. `body:` is one declared,
**`deterministic` or `agentic`** step (no nesting) run once per item,
owned by exactly one `parallel` step (as a branch or a body), not `start:`, declaring none of
`next:`/`outcomes:`/`catch:`/`max_visits:` — but it MAY declare `retry:` and `postcondition:`, and an
**agentic** body MAY declare `attempts:` and `attempt_key:` (a deterministic body may not: its
`retry:` is the answer to hard failures). The step resolves to `success`, `partial` or `failure` (plus the reserved
`exhausted`); `partial` has no default route, so the step must route it in `outcomes:` or `catch:`.
The engine pseudo-keys `${item}` and `${item_index}` exist only in the body's own fields and may
not be declared as `state:`/`args:` keys. The body's `writes:` keys are captured per item, so no
other step may read or write them. `${item}` comes from workflow state: `sh -c ${item}` is rejected
(the §B.2 injection trap); the same lint covers an agentic body's `!cmd` `context:` entries.
`${item}`/`${item_index}` are valid in an agentic body's `description:`, `context:` entries and
`postcondition`, and the body's `writes:` is its return schema (item-scoped like any body's).
An **agentic** body is dispatched, not run: on entry every item is entered and rendered (with
`${item}`/`${item_index}` bound) into one `DISPATCH_PARALLEL` block whose nested blocks are headed
`DISPATCH <run> <body>[N]` and closed by `END DISPATCH <run> <body>[N]`; each is answered with
`pawl submit --run <run> --step <body> --item N --json '<object>'`. `--item` is required for a
foreach body and refused anywhere else; an index that does not exist, or whose item already
resolved (a late or duplicate submit), is refused (exit 4). The result is validated against the
body's `writes:` schema, journalled as item-scoped `WRITES`, the `postcondition` evaluated with
the item's own writes, and the item resolves `success` or `failure`. A failed postcondition or an
invalid return spends one of the item's `attempts:` (default 1): with budget left the item is NOT
resolved — the submit answers a `DISPATCH_PARALLEL` carrying only that item's block, headed
`attempt: n of M` and the `previous attempt failed (attempt n-1 …)` text, whether or not siblings
are still pending; spent, the item resolves `failure` and its `collect:` `error` says it exhausted
its attempts, with the last failure text. The budget is per item, keyed `(run, foreach step, item
index, attempt_key)`: `attempt_key:` is the hash of the item's failure text (§B.4) unless
overridden, and `${item}`/`${item_index}` are valid in its template. Because a differing key could
otherwise buy tries without end, an item's total tries are also capped at the foreach step's own
`max_visits:` (default 10); hitting it fails the item as exhausted. Item retries are not visits of
any step. A submit is accepted only for the item's current attempt (a stale one is refused naming
it; the CLI fills the attempt in from the journal, so the command is unchanged). While other items are pending the
submit answers `~ item <body>[N] recorded (foreach <step>: waiting on: <body>[i], ...)`; the last
one runs the join. An item whose `context:` cannot be gathered fails alone and is not dispatched.
After a crash only the items with no resolution are re-dispatched, as an interrupted
`DISPATCH_PARALLEL`, each at its current attempt (a crash never advances a counter) with its
previous failure text. The journal side (per-item `item`/`items` event fields and their replay)
and the engine execution are both in place: deterministic items run sequentially, in-process,
against a list frozen on the step's `STEP_ENTER`; the join writes `collect:` (a json array of `{index, item,
outcome, writes, error}` in list order) before invariants are evaluated. `docs/examples/foreach-fanout`
(deterministic) and `docs/examples/foreach-agentic` (agentic, driven with canned submits) are runnable
examples, covered by `e2e/`.

**Invariants and the join.** `invariants:` (§10) are evaluated once per parallel step, at the join —
after every branch has transitioned and the group's own `success`/`failure` outcome is resolved —
never once per branch as each branch's own `pawl submit` lands. The join is all-or-nothing: a
still-outstanding agentic branch always leaves the run parked, so checking invariants against an
individual branch's submit, before its siblings have reported, would risk blocking the run while a
sibling branch was still outstanding and already dispatched — that sibling's own eventual submit
would then land against a run the engine had already ended blocked. Waiting for the join keeps the
whole group's side effects accounted for before an invariant gets a say, exactly like any other step.

### 16. `retry:` retries the body on a hard failure

`retry:` (`deterministic`, `wait` only) re-runs a step's **body** — `run:` or one `poll:` tick —
when it *hard-fails*, before any outcome is resolved and before `attempts:`/postcondition
evaluation ever sees the try. This is a different failure class from a postcondition failure,
which stays `attempts:`'s domain entirely; `retry:` never sees one.

**"Hard failure" is exactly:**

- `deterministic`: `run:` exits non-zero, `run:` hits the engine-wide wall-clock ceiling, or
  `run:`'s stdout is unintelligible under §B.1 (an author-named-outcomes step with no TOKEN, or one
  routing nowhere).
- `wait`: one `poll:` tick's command exits non-zero, that tick hits the wall-clock ceiling, or a
  *routed* tick's payload fails to parse. An **unrouted** ("not yet") tick is not a hard failure —
  it is `wait`'s ordinary, expected "nothing to report" tick, and never touches `retry:`'s counter.

**`max_attempts:`** is the total number of tries, including the first — `max_attempts: 3` means 1
try plus up to 2 retries. It must be an integer ≥ 2 (1 would never retry, a no-op — the validator
rejects it, §H rule 19).

**`backoff:`** is one duration. Retry *n* (n = 1, 2, …) sleeps `backoff × n` — linear, no jitter —
before the next try.

**Blocking duration and visibility (`deterministic` only).** A `deterministic` retry runs
synchronously inside whichever `pawl` command is currently executing the step (`pawl run`, `pawl
submit`, or `pawl poll` continuing on into a later step) — there is no separate command to poll, the
way `wait`'s `poll:` loop has. In the worst case that call blocks for up to `max_attempts × Timeout`
(the engine-wide wall-clock ceiling, `DefaultTimeout` = 10m unless overridden, plus up to 5s of
SIGTERM-to-SIGKILL grace per timed-out try) plus
`backoff × 1 + backoff × 2 + ... + backoff × (max_attempts-1)` of sleep before it returns an
instruction — a driving session running that command as an ordinary blocking call must budget for
that, not the few-second ceiling a step without `retry:` would need. The engine writes one line per
retried try to `Engine.Stderr` (wired to the CLI process's stderr) —
`pawl: step "<id>" hard-failed (try <k> of <max_attempts>); retrying in <backoff × k>` — so the call is
not silent even though nothing is emitted on stdout (the DISPATCH/WAIT/ASK/TERMINAL grammar,
`internal/emit`) until the retry loop ends. `Engine.Stderr` is nil (no output) unless the caller
sets it; every `pawl` CLI command that can reach a deterministic step's retry loop (`run`, `submit`,
`poll`) sets it to its own stderr.

**`deterministic`:** `max_attempts:` counts tries of the *same* `run:` invocation, all under the
same `attempts:`-level attempt: retries consume neither the `attempts:` budget nor `max_visits:`.
Once retries are exhausted, the step behaves exactly as an un-retried hard failure always has —
the journaled failure diagnostic from the last try, routed via the reserved `failure` outcome
(`catch:`, or the default route to `blocked`). No "previous failure" text is threaded into a
retried try — that context is `attempts:`-only, since a hard failure was never a postcondition
judgement to begin with. Crash-safety: the engine journals its intent to run retry *n* (a
`STEP_ENTER{hard_retry: n}`) *before* sleeping `backoff × n`, not after, so a crash mid-`run:` or
mid-backoff-sleep always resumes at that same retry count — the same way a crash mid-`attempts:`-
retry resumes at the same attempt number. Resuming re-runs exactly the try that was interrupted,
never skipping it and never re-running a try that had already completed; a crash mid-backoff-sleep
does start that retry's `backoff:` sleep over from the top rather than resuming it partway through
— an accepted trade-off, not a bug.

**`wait`:** the counter is **consecutive** hard-failure ticks, reset by *any* clean tick — routed
or "not yet" alike. `backoff:`'s sleep counts against the step's own `timeout:` deadline exactly
like `every:`'s does: if the deadline passes during or after a backoff sleep, the step takes the
normal `timeout` outcome, not a retry. `every:` is not additionally slept on a retry tick —
`backoff:` replaces it for that one tick. A retried hard-failure tick does not end the poll loop
(the loop only ends on a clean routed tick, `timeout:`, or retries exhausted). The whole poll
loop — including every backoff sleep — runs inside one `pawl poll` process; a `pawl poll` that is
killed and restarted simply starts the loop, and its consecutive-failure count, over from
iteration 1, bounded the same way an un-retried `pawl poll` always has been by `timeout:`'s own
journalled deadline.

---

## C. The five kinds

| Kind | Body | Produces |
|---|---|---|
| `deterministic` | a shell command (`run:`) | named outcomes via the stdout TOKEN, or `success`/`failure` |
| `agentic` | a subagent dispatch with `description:`, `context:`, `subagent_args:`, and `writes:` as its output schema | `success` / `failure` only |
| `wait` | a `poll:` command re-run every `every:` until a routed token or `timeout:` | named outcomes, or `timeout` |
| `human` | a question mapped onto `AskUserQuestion` — options and/or a runtime list, optional multi-select, always free-text "Other" | the chosen option (static single-select), or the reserved `chosen`, or `timeout` |
| `parallel` | `branches:` naming ≥ 2 declared `deterministic`/`agentic` steps, dispatched together and joined all-or-nothing (§B.15); or `foreach:` running one `deterministic` or `agentic` body per item of a json list (§B.15) | `branches:`: `success` (every branch succeeded) / `failure` (any branch failed) only; `foreach:`: `success` / `partial` / `failure` |

Reserved outcome names: `success`, `failure`, `timeout`, `exhausted`, `partial`, `chosen`.

**Which tokens a script may print.** A `deterministic` or `wait` script's last-line stdout TOKEN
(exit 0) is routable only if it is one of: an author-named `outcomes:` key (any name not reserved
above); `failure`, always, with or without a `catch:` entry; or `success`, only if the step declares
`success` under `outcomes:`. The engine-owned names `exhausted`, `timeout`, `partial` and `chosen`
are **never** routable from stdout, even when declared under `outcomes:` — such an `outcomes:` entry
routes the outcome the engine itself produces (a spent budget, a wall-clock ceiling, a foreach join, a
human answer), not a token a script prints. `catch:` contributes nothing to this set. Any other token
is unintelligible stdout (a hard failure, to which `retry:` applies). The principle: a script may
always report a clean failure, and may never forge an outcome the engine owns.

**Allowed fields per kind** (§H rule 30; any other authored field is a validate error). Every kind
accepts `id kind next outcomes catch max_visits attempt_key`; beyond that:

| Kind | Also accepts |
|---|---|
| `deterministic` | `run emits writes postcondition soft attempts retry` |
| `agentic` | `description context subagent_args writes postcondition soft attempts` |
| `wait` | `poll every timeout emits writes postcondition soft retry` |
| `human` | `question options options_from multi timeout writes` |
| `parallel` | `branches foreach` |

---
## D. Field reference

| Field | Required | Kinds | Type | Meaning | Default |
|---|---|---|---|---|---|
| `workflow` | yes | file | string | Id; the `pawl run` name. | — |
| `description` | no | file | string | One paragraph. | — |
| `start` | yes | file | step id | First step. | — |
| `max_steps` | no | file | integer | Backstop on total step entries in a run. | `200` |
| `args` | no | file | map | Run arguments, typed like `state:` (`type:` required), read-only, bound as `key=value`. | `{}` |
| `state` | no | file | map | Every key the run may carry: `{type, default, max_length}`; `type` is **required**, one of the five state types listed in §A (rule 32), and `default` must match it (rule 33); `max_length` (`string` only) caps the value in Unicode code points, 0/omitted = no cap. | `{}` |
| `guards` | no | file | list | `{id, match, only_in: [steps]}` — see the guards[] sub-table below. | `[]` |
| `invariants` | no | file | list | `{id, check, message}`; breaking one → `BLOCKED`. | `[]` |
| `steps` | yes | file | list | The graph, read top to bottom. | — |
| `terminal` | no | file | map | `{status: ok\|blocked, message}` per terminal id (§B.12). `done` and `blocked` may be declared to override the implicit terminals; no step id may equal a terminal key (rule 37). | implicit |
| `id` | yes | all | string | Unique step name; transition target. | — |
| `kind` | yes | all | enum | `deterministic` \| `agentic` \| `wait` \| `human` \| `parallel`. | — |
| `run` | yes | deterministic | string | A command. Exit 0 → token/`success`; non-zero → `failure`. | — |
| `emits` | no | deterministic, wait | enum | Payload grammar: `json` \| `pairs`; the *maximum* payload shape (§B.1). | `json` |
| `description` | **yes** | agentic | string | Inline, multi-line string: intent, constraints, definition of done; `${key}` substituted at dispatch time. Never handed to the subagent verbatim (§B.6). | — |
| `context` | no | agentic | list | Files/`!cmd`-tagged command output gathered by `pawl` and included in the `DISPATCH` block; `${key}` resolved first. A plain scalar names a file; only a scalar carrying the YAML tag `!cmd` (e.g. `!cmd "git diff"`) is run as a command — every plain entry starting with `!` (quoted or not) is rejected by rule 18, not just ones that "look like" an attempt at a command. A real file whose name starts with `!` needs the `./!name` escape hatch instead. | `[]` |
| `subagent_args` | no | agentic | map | Extra arguments passed through verbatim for the subagent launch — in Claude Code typically `model`, `tools`, `effort`; other harnesses use whatever they need. Not interpreted or enforced by the engine (§B.6). | `{}` |
| `poll` | yes | wait | string | Command re-run every `every:`; its last stdout line is read per §B.1. | — |
| `every` | no | wait | duration | Poll interval; Go duration syntax, > 0 (rule 36). | `60s` |
| `timeout` | **yes** | wait, human | duration | Hard deadline; on expiry the outcome is `timeout`. Go duration syntax, > 0 (rule 36). | — |
| `question` | yes | human | string | Prompt text; `${key}` substituted. | — |
| `options` | one of `options`/`options_from` | human | list | Static option list (§B.5). | — |
| `options_from` | one of `options`/`options_from` | human | state key | A `json` state key holding a list of strings, resolved at ask time. Outcome is always `chosen` (§B.5). | — |
| `multi` | no | human | boolean | Multi-select. `true` forces the outcome to `chosen`. | `false` |
| `branches` | one of `branches`/`foreach` | parallel | list | ≥ 2 declared `deterministic`/`agentic` step ids, dispatched and joined together (§B.15); a listed step may declare no `next:`/`outcomes:`/`catch:`/`attempts:`/`attempt_key:`/`max_visits:` of its own. | — |
| `foreach` | one of `branches`/`foreach` | parallel | map | `{over, body, collect, max_items}` — fan one `deterministic` or `agentic` body out over a json list (§B.15). `over`/`collect`: declared `json` `state:` keys; `max_items`: ≥ 1, default `20`. | — |
| `writes` | no | deterministic, agentic, wait, human | list/map | Keys produced. Typed map required on `agentic` — it is the output schema; an entry is `{type, max_length}` (`type` one of the state types in §A) and nothing else (an unknown field is a validate error), `max_length` as under `state`. On `human`, exactly one key, required whenever `options_from:`, `multi: true` or a `chosen:` route is used. | `[]` |
| `postcondition` | **yes** on agentic | deterministic, agentic, wait | string/map | Shell string, `{command}`, `{all_set}`, or `{equals}`. Evaluated by the engine; optional on `deterministic` (exit 0 = success unless declared) and `wait`. Not accepted on `human`/`parallel` (rule 30). | — |
| `soft` | no | deterministic, agentic, wait | boolean | Marks the check as judgement-bounded; requires a `postcondition:` (rule 31). Counted at validate *and* run time. May be written at step level or inside the `postcondition:` map: two spellings of one field (§B.7). | `false` |
| `attempts` | no | deterministic, agentic | integer | Re-runs of this step on postcondition failure. ≥ 1. | `1` |
| `attempt_key` | no | all | string | `"${template}"` overriding the automatic failure-text key (§B.4); on a foreach body, per item (§B.15). | automatic |
| `max_visits` | no | all | integer | Cap on entries to this step in one run; exceeding it → `exhausted`. | `10` |
| `retry` | no | deterministic, wait | map | `{max_attempts, backoff}` — retries the *body* on a hard failure, before any outcome is resolved. `backoff` is one duration (e.g. `30s`); retry *n* waits `backoff` × *n*, linear, no jitter. | none |
| `catch` | no | all | list | Ordered `{on, next}` and nothing else (rule 34); `on` must be a reserved non-success outcome the kind can produce — `failure`, `exhausted`, plus `timeout` (wait, human) or `partial` (foreach) — not an author-named outcome, which goes under `outcomes:` (rule 35). | `failure → blocked` |
| `next` | one of `next`/`outcomes` | all | step id | Single successor. Mutually exclusive with `outcomes:`. | — (no fall-through — §B.11) |
| `outcomes` | one of `next`/`outcomes` | all | map | Outcome → step/terminal, covering every outcome the step can produce (§B.11). | — |

**`all_set:` (frozen).** `all_set: [k…]` passes iff every k is present in state AND its value is not empty. Empty = null, `""`, `false`, numeric zero (any spelling: `0`, `0.0`, `-0`, `0e5`), `[]` or `{}`. A key that holds its declared `default:` is present. So a default of `0`, `""`, `false`, `[]` or `{}` still fails `all_set`, and any other default passes. To check "was written, even if zero", use `equals:` or a `command:` postcondition.

### `guards[]` entry fields

| Field | Required | Type | Meaning |
|---|---|---|---|
| `id` | yes | string | Unique across the file's `guards:` list; step-id syntax (letters, digits, `_`, `-`, starting with a letter or digit — same `stepIDPattern` as a step `id:`), since it ends up as a JSON key downstream. |
| `match` | yes | RE2 regexp string | Compiled with Go's `regexp` package; matched unanchored anywhere in the command string (§B.10). Must not be able to match zero characters — a pattern like `a*`, `x?`, `\|git push`, or one that can only ever produce a zero-width match such as `\b`, matches every command, which is rejected as a validation error rather than accepted as a guard that denies everything. |
| `only_in` | yes | list of step ids | The steps where the pattern is allowed; denied everywhere else. The key itself is required — a missing `only_in:` is rejected as a likely-forgotten field, not treated as "deny nowhere". `only_in: []` is the explicit spelling for "deny everywhere, in every step" (§B.10). Rule 15 checks every entry names a declared step — including a `parallel` step's `branches:` steps, which are ordinary top-level steps. |

---

## E. Annotated example

```yaml
workflow: ship-change
start: preflight
max_steps: 60                              # backstop; per-step caps do the real work (§B.4)
args:                                      # pawl run ship-change mr_url=https://…
  mr_url: {type: string, default: ""}      # read-only; no step may write it
state:
  branch:        {type: string}
  title:         {type: string}
  findings:      {type: json,    default: []}
  comment_count: {type: integer, default: 0}   # numeric type, compared numerically
  reviewer:      {type: string,  default: ""}
guards:
  - id: never-rewrite-changelog-by-hand
    match: "(sed|awk) .*CHANGELOG.md"
    only_in: []                            # denied everywhere, all run long (§B.10)
invariants:
  - id: mr-still-open
    check: scripts/mr-open.sh ${mr_url}  # re-observes reality after every step (§B.10)
    message: "The MR was closed out from under the run."

steps:
  - id: preflight
    kind: deterministic
    run: scripts/preflight.sh ${mr_url} && git fetch --quiet
    emits: pairs                           # script prints `FRESH branch=x title=y` (§B.1)
    writes: [branch, title]
    postcondition: {all_set: [branch]}
    outcomes:                              # named outcomes from the stdout TOKEN (§B.3)
      FRESH:    wait_for_mr
      EXISTING: choose_reviewer
  - id: wait_for_mr
    kind: wait
    poll: scripts/refresh.sh ${branch}
    every: 60s
    timeout: 6h
    emits: pairs                           # poller prints e.g. `COMMENTS count=3`
    writes: {comment_count: {type: integer}}
    max_visits: 8                          # caps the wait → fix → wait cycle (§B.4)
    outcomes:
      CI_FAILED: fix_issues
      COMMENTS:  fix_issues
      CLEAN:     choose_reviewer
      timeout:   blocked
      exhausted: choose_reviewer           # stop churning; ask a person instead
  - id: fix_issues
    kind: agentic
    description: |                         # ${findings} substituted at dispatch time (§B.2)
      Fix every issue in ${findings}. Each entry names a file and a problem; make the smallest
      change that resolves it without changing unrelated behaviour. Do not touch CHANGELOG.md
      or push — a later step handles that. When done, re-run scripts/verify.sh yourself and
      report one findings entry per issue you touched, each with a verify_status field.
    subagent_args: {tools: [Read, Edit, "Bash(scripts/verify.sh)"], model: sonnet}   # passed through verbatim (§B.6)
    writes: {findings: {type: json}}       # the typed map is the subagent's output schema
    postcondition: "jq -e 'all(.[]; has(\"verify_status\"))' <<<${findings}"
    soft: true                             # the agent's own claim; counted every run (§B.7)
    attempts: 3                            # same failure text → same countdown (§B.4)
    next: wait_for_mr                      # fix-forward: attempt N+1 runs on the tree as left
  - id: choose_reviewer
    kind: human
    question: "Who reviews ${title}? (${comment_count} comments addressed.)"
    options: [alice, bob, skip]            # the chosen option IS the outcome token (§B.5)
    timeout: 24h
    writes: [reviewer]
    outcomes:
      alice:   assign
      bob:     assign
      skip:    done
      timeout: wait_for_mr                 # ask again next pass rather than blocking
  - id: assign
    kind: deterministic
    run: glab mr update ${mr_url} --assignee ${reviewer} --ready
    postcondition: scripts/mr-assigned.sh ${mr_url} ${reviewer}
    next: done

terminal:
  done:    {status: ok,      message: "MR assigned to ${reviewer}."}
  blocked: {status: blocked, message: "Paused for review: ${blocked_reason}"}
```

## F. Hello workflow

```yaml
workflow: tidy
start: format
steps:
  - id: format
    kind: deterministic
    run: ruff format .
    postcondition: ruff format --check .
    next: test
  - id: test
    kind: deterministic
    run: pytest -q                       # exit 0 = success; no postcondition needed (§B.7)
    next: done
terminal: {done: {status: ok}}
```

Every field beyond these appears only when the workflow branches, loops, waits on a person, or hands
work to an agent. See `docs/quickstart.md`.

## H. `pawl validate` — the static checks

1. `next:` / `outcomes:` / `catch[].next` names a step or terminal that does not exist.
2. A step is unreachable from `start:`.
3. A step has no outgoing edge and is not terminal (missing both `next:` and `outcomes:`).
3b. A step has `outcomes:` but not every outcome its kind can produce is routed (§B.11):
   `"step X has no route for outcome Y"`.
4. A `${key}` names a key that is neither declared in `state:`/`args:` nor an engine pseudo-key; or
   uses `${…}` in a field where substitution does not apply (§B.2).
5. A step declares `writes:` on an `args:` key — args are read-only (§B.9).
6. An `agentic` step has no `postcondition:`. `soft: true` is not an exemption from *declaring* one.
   `deterministic` and `wait` are exempt; `human`/`parallel` do not accept one (§B.7, rule 30).
7. A `wait` or `human` step with no `timeout:`, or with no route for the `timeout` outcome (the duration itself: rule 36).
8. A `human` step with neither `options:` nor `options_from:`, or with both; an unrouted static
   option; a `chosen:` route with no `writes:` key, or a
   `writes:` with other than exactly one key; `options_from:`/`multi: true` without `writes:`.
9. A step declares author-named `outcomes:` but its kind cannot produce a token: `agentic` never can
   (hard error, with "route from a following `deterministic` step" as the named fix — §B.6).
9b. `subagent_args:` is present and is not a map.
10. `emits:` is anything other than `json` or `pairs`.
11. `writes:` conflicts with the `state:` type declaration, or writes an undeclared key.
12. `max_visits:` or `max_steps:` is not a positive integer, or a cycle whose every step has
    `max_visits:` raised above `max_steps:` — a cap that can never bind.
13. `attempts:` is less than 1.
14. A `postcondition:` map uses a key other than `command` / `all_set` / `equals`. (`soft` is also accepted — §B.7.) `all_set:` semantics: §D, "`all_set:` (frozen)".
15. `guards[]`: `id:` is required, unique across the file, and uses step-id syntax; `match:` is
    required, must compile as a Go RE2 regexp (matched unanchored — §B.10), and must not be able to
    match zero characters; `only_in:` is a required key — `only_in: []` is the explicit spelling for "deny
    everywhere", distinct from omitting the key — and every entry in it must name a declared step
    (a `parallel` branch counts; it is a top-level step like any other).
16. A command reference (`run:`, `poll:`, postcondition `command:`, invariant `check:`, `!cmd` `context:`) whose first token is a literal path (contains `/`, no `${`) does not exist or is not executable; a plain `context:` file does not exist or is not readable. Paths resolve relative to the workflow file's directory. Checked by `pawl validate` and when `pawl run` starts a new run, never on resume.
17. `kind: parallel` (§B.15, §H checkParallelBranches): `branches:` has fewer than 2 entries; a
    branch name does not resolve to a declared step; a branch's kind is not `deterministic` or
    `agentic`; a branch is listed more than once in the same `branches:`; a branch is claimed by more
    than one `parallel` step; a branch is the workflow's `start:` step; or a branch declares
    `next:`/`outcomes:`/`catch:`/`attempts:`/`attempt_key:`/`max_visits:` of its own.
18. A `context:` entry starts with `!` but does not carry the YAML tag `!cmd` — either a *quoted*
    string that merely starts with `!` (e.g. `"!git diff main...HEAD"`, read as a FILE PATH, not a
    command), or an *unquoted* entry (e.g. `!git diff main`), which YAML parses as some other
    custom tag (`!git`) applied to the rest of the scalar (`diff main`), not as that literal text.
    The error names the corrected `!cmd "..."` form either way.
19. `retry:` on a `parallel` branch, which owns no `retry:` of its own (§B.15; on any other kind
    that does not accept it, rule 30); `max_attempts:` missing or less than 2; `backoff:` missing, not
    a valid duration, or not greater than zero; or an unknown key inside `retry:`.
20. A `terminal:` entry's `status:` is anything other than `ok` or `blocked` (§B.12, §D) — including an
    omitted `status:`. (Explanatory, not a format change: `blocked` is how a workflow gives up, e.g.
    `terminal: {done: {status: ok}, gave_up: {status: blocked, message: "…"}}` with a `catch:` or
    `exhausted` route to `gave_up`. The run stays live — resumable, or closed with `pawl abandon`; nothing
    is rolled back, and a person decides, §B.12.)
21. A key name in `state:`, `args:` or a step's `writes:` does not match `^[A-Za-z_][A-Za-z0-9_]*$`
    (§B.2): keys are exported as `PAWL_<KEY>` environment variables, so they must be identifier-like.
    A `writes:` key must also be declared in `state:` (rule 11), so the `state:` check already covers
    it; it is reported again against the step that wrote it.

22. `foreach:` shape (§B.15): a `kind: parallel` step declares both `branches:` and `foreach:`, or
    neither (`foreach:` on a non-`parallel` kind: rule 30); `foreach.over`/`body`/`collect` missing; an unknown key
    inside `foreach:`; `max_items:` less than 1.
23. `foreach.over`/`foreach.collect` is not a declared `json` `state:` key (an `args:` key, an
    undeclared key and any other type are each rejected); `collect` equals `over`; or some step's
    `writes:` names the `collect:` key (the foreach step is its only writer).
24. `foreach.body` does not name a declared step; is not `deterministic` or `agentic` (any other
    kind is nesting); is the workflow's `start:` step; is also a
    branch or another foreach's body; or declares `next:`/`outcomes:`/`catch:`/
    `max_visits:`, or is deterministic and declares `attempts:`/`attempt_key:`. (`retry:` and
    `postcondition:` are allowed; an agentic body may also declare `attempts:`/`attempt_key:`, a
    per-item budget.)
25. A `foreach:` body's `writes:` keys are per-item, never global: a step other than the body
    reads one (`${key}` in any step field, a terminal message, an invariant's `check:`, or a
    foreach's `over:`), or another step also writes it.
26. A `foreach:` step routes neither `outcomes: {partial: …}` nor `catch: [{on: partial, …}]`; or a
    `branches:` `parallel` step routes `partial`.
27. `${item}`/`${item_index}` used anywhere except the foreach body's own fields (declaring `item`/
    `item_index` as a `state:`/`args:` key: see rule 38).
28. A foreach body's `run:`, `postcondition.command` or `!cmd` `context:` entry contains `-c ${item}` / `-c ${item_index}`
    (e.g. `sh -c ${item}`): the value comes from workflow state and must never be executed as a
    script (§B.2).
29. `max_length:` on a `state:` or typed `writes:` entry is negative or on a key whose type is not
    `string`; or a `state:` `default:` string is already longer than its `max_length:`.
30. A step authors a field its kind does not accept (§C table; `attempt_key:` is common to every kind, `attempts:` is deterministic/agentic only). The error lists the offending fields,
    sorted, names the kind(s) that do accept each, and says to remove them. Unknown keys are reported
    separately as before; a step with an unknown `kind:` gets no rule-30 error. This subsumes the
    former per-kind clauses (`multi:` off `human`, `foreach:` off `parallel`, `retry:` off
    `deterministic`/`wait`). An authored `multi: false` on a non-`human` step is flagged too.
31. A step authors `soft:` but no `postcondition:` — the flag would be silently dropped. Add a
    `postcondition:` or remove `soft:`.
32. A `state:` or `args:` entry, or a typed `writes:` entry, has no `type:` or one outside
    `string`, `integer`, `number`, `boolean`, `json`. The message suggests the closest valid name.
33. A `default:` does not match its `type:` as YAML decodes it: `string` needs a string; `integer` an
    integer (not a bool or float); `number` an integer or float; `boolean` a bool; `json` anything,
    including `null`. `default: null` on a non-`json` type is an error. Skipped when rule 32 already
    reports the `type:`.
34. A `catch[]` entry has a key other than `on:` and `next:`, or a missing/empty `on:` (a missing
    `next:` is rule 1).
35. A `catch[].on:` is not a reserved non-success outcome the step's kind can produce:
    `deterministic`/`agentic`/`parallel`+`branches:` — `failure`, `exhausted`; `wait`/`human` —
    `failure`, `timeout`, `exhausted`; `parallel`+`foreach:` — `failure`, `partial`, `exhausted`.
    Author-named outcomes are routed under `outcomes:`. Also: two `catch[]` entries with the same
    `on:` (the later can never fire), or a `catch[].on:` that is also a key in `outcomes:` (which
    takes precedence).
36. A `timeout:` (`wait` or `human`) or a `wait` step's authored `every:` is not a valid Go duration
    (`5m`, `1h`, `24h`) or is not greater than zero.
37. A step `id` is `done` or `blocked` (reserved for the implicit terminals), or equals a declared
    `terminal:` key. A declared `terminal: {done: …}`/`{blocked: …}` is itself allowed (§B.12).
38. A reserved key name in `state:` or `args:` (§B.2): an engine pseudo-key (`run_id`, `step`,
    `attempt`, `visits`, `last_error`, `blocked_reason`, `item`, `item_index`), matched
    case-insensitively; a key starting with `_` (the `PAWL__*` namespace is reserved for `pawl`'s own
    future environment variables); or a key that exports as `PAWL_ENFORCEMENT`, `PAWL_STATE_DIR` or
    `PAWL_WRAPPER_ACTIVE`.
39. A key collision: the same key in both `args:` and `state:`, or two keys in `state:` ∪ `args:`
    equal case-insensitively (they would export as the same `PAWL_<KEY>`).

Plus two warnings: a key written and never read; a key read on some path before anything writes it.
And one census, printed every time: the `soft:` count, percentage and list.

Every message names the file and line, the step id, the rule, and the *fix* rather than only the
fault, and shows structured forms by example.

## I. CLI and roadmap

**Milestone 1 — five commands plus three internal ones.**

```
pawl run <name> [key=value …] [--fresh] [--force]   start, or resume a non-terminal run — BLOCKED
             [--run <id>]                          included — when exactly one resolves
pawl validate <name> | --path <file>                the checks in §H
pawl status [--run <id>] [--json]                   where a run is, and its trust surface
pawl abandon --run <id> [--reason <text>]           always available, always terminal
pawl list                                           resolvable workflows and their source
```

`--fresh` starts a new run and resets every counter; `pawl run` refuses to resume a run whose
workflow file has changed since it started, and offers `--fresh`. `--force` breaks a stale lock.
`pawl run` (start and resume) refuses with exit 4, naming both versions, when the binary's version
doesn't match the plugin's: the plugin's `bin/pawl` launcher exports `PAWL__PLUGIN_VERSION` (the
`version` in the plugin's `plugin.json`) and `pawl run` compares it with its own. The check is
skipped when that variable is unset and no hook heartbeat carries a plugin version (the heartbeat's
`plugin_version`, recorded by `pawl hook pre`, wins over the variable when both exist), and, with a stderr note, for a
`dev` source build; no other command checks (see docs/cli.md's `pawl version`). `--run <id>` is
needed only to disambiguate when several runs resolve (§B.12). Internal commands, which the model
calls and an author never writes: `pawl submit --run … --step … --json …`, `pawl poll --run … --step
…` (§B.13), and `pawl hook pre|stop`, the `PreToolUse`/`Stop` enforcement hooks (see
docs/status.md).

Milestone 1 covers the five kinds (`kind: parallel`'s single-group, all-or-nothing `branches:`
included — §B.15), `state:` and `args:`, the stdout grammar, `${…}` substitution, postconditions with
`soft:`, the attempt and visit caps, `retry:`/`catch:`, guards and invariants, fix-forward,
crash-safe resume, `human` steps in full, and `pawl validate`.

**Milestone 2.** `pawl graph` (Mermaid from the parsed graph); `pawl validate --walk step=TOKEN,…`, printing
the step sequence a given outcome assignment produces without executing anything; `pawl status --history`;
`pawl run <name> --from <step>` (built in 1.1); plugin-shipped workflows, "if free".

**Milestone 3.** `foreach:` fan-out over a runtime-discovered list, with per-item postconditions and a
**partial**-success join. *Shipped for `deterministic` bodies* (sequential in-process execution,
`docs/examples/foreach-fanout`; `kind: parallel` itself, single-group and all-or-nothing, shipped in
Milestone 1 — §B.15) *and for `agentic` bodies* (one `DISPATCH_PARALLEL` of per-item blocks answered
with `pawl submit --item N`, `docs/examples/foreach-agentic`); *shipped:* per-item `attempts:` for
agentic bodies, which re-dispatches only the failed item before the join (a `partial` route back to
the list producer would otherwise cost a full round-trip and re-run the whole list); *outstanding:*
concurrent item execution (`concurrency:`). Also outstanding: an `outcome:` member of the agentic return schema, constrained to a declared
enum.

Installation and distribution are in DESIGN.md §9.

---

## K. Rejected alternatives

- **Markdown-with-frontmatter per phase** (`phases/<state>.md` read by the agent): ordering is only as reliable as the agent's prose-following, and the graph must be reconstructed by reading every file.
- **A `prompts/<step>.md` file handed to the subagent verbatim**: a static file cannot fold in session context, and no guarantee rested on the prompt text (§B.6).
- **A JS/TS DSL** (`agent()`, `workpool()`, `wait()`): more expressive, but not statically validatable, visualisable, resumable at a step boundary, or safely editable by a non-author.
- **Memoization of completed step results**: redundant with a single cursor, and blind to the window it was meant to close — a side effect landing just before the process dies.
- **A `loops:` block** naming a cycle by its step list: a ninth noun for what `max_visits:` on the cycle's entry step already does.
- **`attempt_key: {classify: <script>}`**: a classifier script per step, for something the engine already has — the postcondition's failure text.
- **`kind: tool`**, a fifth executor for zero-judgement privileged edits: it is `agentic` with a
  narrow `subagent_args.tools` list, and "no judgement here" is not machine-checkable.
- **`isolation: main | subagent`**: its meaning was "enforcement off here" — the engine enforces only
  the VCS-mutation deny on a live subagent (DESIGN.md §5).
- **Working-tree snapshot and restore**: doubles the durable state the engine must keep correct, for a guarantee a fresh attempt does not need (§B.8).
- **Dynamically installed hooks**, rewritten per run: Claude Code hooks are static, so the hooks ship once and discover the live run on disk.
- **`pawl count` / `pawl reset` as `PATH` shims**: they make a step script a writer of engine state.
- **Fields**: `on_timeout:`/`on_reject:` (reserved tokens), `exit_map:`/`outcomes_from: {exit:}` (§B.1), `reads:` (§A), `loops:` (§B.4), `deny_always:` (`only_in: []`), `writes_format:` (`emits:`), `emits: value`/`none` (§B.1), `snapshot:` (§B.8), `when:`/`warn:` (§B.14), `soft_writes:` (a second census dilutes the first), `timeout:` on `deterministic` (one engine-wide ceiling), `env:`/`defaults:` (Milestone 3).
