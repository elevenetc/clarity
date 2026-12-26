---
name: clarify
description: Turn a vague, messy or over-long task source (ticket, pasted text, PDF, doc, link), or an existing project directory, into a short standardized Markdown or JSON spec with Goal, Actors, Entities, Flows and, where applicable, Implementation steps and Unclear questions, then iteratively refine it. Use when the user says "clarify", "/clarify", "what does this ticket actually want", "make sense of these requirements", hands over a long AI-written requirement and asks what to do, passes only a project path ("/clarify ~/dev/my-service"), or follows up on a spec this skill wrote earlier ("Q2: ...", "answer Q3", "add to the spec ...", "add question ...").
---

# Clarify

Convert uncertain input into a compact, structured spec the user can act on. The spec is a **distillation**, not a
rewrite: shorter than the source, every line earns its place, gaps become explicit questions. The spec is a living
document: later calls answer questions, extend scope and add questions to it.

## 0. Detect mode and target

Pick the mode from the request (first match wins):

| Mode     | Trigger                                                                          | Example                                            |
|----------|----------------------------------------------------------------------------------|----------------------------------------------------|
| `answer` | starts with or contains `Q<n>:` (one or several)                                 | `Q2: offset based pagination`                      |
| `ask`    | `add question:`, `question:`, or a question to add to the spec                   | `add question: what happens when text is empty?`   |
| `extend` | short imperative change to scope (`add`, `also`, `remove`, `change`, `drop`...)  | `add endpoint returning total amount of words`     |
| `refresh` | `refresh of the project spec <path>`, optionally with finished task specs        | `refresh of the project spec clarified/my-service.json` |
| `project` | the only input is a path to a project directory                                  | `~/dev/my-service`                                 |
| `create` | a source (file, ticket, link, long pasted text), or no spec exists yet           | `doc.md`, `PROJ-123`                               |

If the mode is ambiguous (e.g. pasted text could be a new source or a scope change), ask. A directory path together
with a task or another source is `create` (the directory is verification context, not the source).

`project` describes an existing system instead of a task: it follows steps 1–5 with the overrides in **Project mode**
below, and the spec never gets **Implementation steps**.

For modes other than `create` and `project`, resolve the **target spec** (first match wins):

1. path given by the user;
2. a spec written or read earlier in this conversation;
3. the only spec in `./clarified/` (or in the ticket-notes dir for a given ticket ID);
4. the most recently modified spec there, confirmed with the user;
5. otherwise ask.

Only `refresh` may write a converted follow-up to a new path. Read the target spec fully before changing it.

`create` and `project` follow steps 1–5. Other modes follow step 6. `refresh` takes the target spec from the request.

### Project mode

Overrides for steps 1–5 when the source is a project directory:

- **Collect / verify (steps 1–2)**: the code is both source and reality. Read targeted: README and docs, build files
  (modules, dependencies), entry points, API definitions (routes, controllers, proto/OpenAPI), DB schema / migrations,
  configs and deployment manifests. Map the top level; don't read every file. Also check the issue tracker or docs only
  if the project links to them.
- **Goal**: what the project is for and what it provides (APIs, jobs, UI), 1–3 sentences.
- **Actors**: callers, the service itself and its modules, dependencies (DBs, queues, external APIs), schedulers.
- **Entities**: core domain objects with constraints taken from code (`(code: path:line)`).
- **Flows**: main use cases the project serves, same format rules as step 3.
- **Implementation steps**: never include, not even when the project looks unfinished.
- **Existing implementation**: describe current behavior only. Skip the ambiguity scan, gap analysis, inferred
  requirements, defaults and question resolution (step 5). Record observable constraints such as feature flags,
  rollout conditions and limits in Entities or Flows. Omit unsupported claims about intent or future plans.
  Omit the entire **Unclear** section in Markdown and write `"questions": []` in a fresh JSON spec. Report the path
  and Goal only. These overrides also apply to updates and refreshes, including the legacy cleanup below.
- **Brief only**: if there is no implementation yet and the directory describes what to build, use the usual
  Unclear and resolution rules. Keep blocking questions for the initial implementation task.
- **Location (step 4)**: user-given path, else `./clarified/<project-dir-name>.md` in cwd. `Sources:` line is
  `project <absolute path>` (plus commit hash if it is a git repo).

Follow-ups on a project spec (recognized by `Sources: project ...`) don't add Implementation steps either, unless the
user explicitly asks for them.

## 1. Collect sources

Accept any mix of:

| Input                        | How to read                                                                                                                                                                                                          |
|------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Issue / ticket ID or link    | Use the issue tracker's CLI or MCP tool if available (check user instructions for which one and for any local ticket-notes location). Prefer the authenticated tool over web fetch: tracker links are often private. |
| Other link (wiki, doc, PRD)  | Matching CLI/MCP tool if available, else web fetch for public pages; if inaccessible, ask the user to paste the content                                                                                              |
| File path (pdf, md, txt)     | Read tool (PDFs: use `pages` for long docs)                                                                                                                                                                          |
| File path (docx, rtf, odt)   | Convert to text first (e.g. `pandoc`, or `textutil -convert txt` on macOS), then read                                                                                                                                |
| Pasted text                  | use as-is                                                                                                                                                                                                            |

If no source is given and no spec exists to follow up on, ask for one. If several are given, merge them and note
conflicts in **Unclear**.

## 2. Verify against reality

Don't trust the source blindly. It is often written by a PM or an AI without knowledge of the actual system. If you have
access to more context (related code in cwd or known project dirs, issue tracker, linked tickets, docs, CLI tools), use
it to check the source and fill gaps:

- **Existence**: do mentioned services, classes, tables, endpoints, configs already exist? Mark new vs existing, use the
  names the code uses.
- **Blocking limits**: find constraints in the real system that the source ignores or contradicts: hard limits, quotas,
  schema constraints, API contracts, auth boundaries, missing capabilities, dependencies on other teams. These must
  appear in the spec. They go into the relevant section (Entities constraints, Flows, Implementation steps), and if
  they conflict with the source, into **Unclear → Blocking**.
- **Wrong statements**: if the source claims something the code/tracker disproves, say so explicitly.
- **Self-answer**: resolve questions from evidence instead of asking the user.

Cite evidence briefly: `(code: path/File.kt:42)`, `(ticket: PROJ-456)`. Keep it targeted. Check what the task touches,
don't audit the whole system.

## 3. Distill

Rules:

- **Compress hard.** Drop motivation essays, restatements, generic best practices, boilerplate "considerations". Target:
  spec is a fraction of the source length.
- **Keep facts the source actually states**: names, numbers, limits, formats, deadlines, constraints.
- **Mark inference.** Anything not stated but reasonably implied gets `(inferred)`. Never present a guess as a
  requirement.
- **Don't invent scope.** No extra features, no NFRs the source didn't ask for. If an obviously needed thing is missing,
  raise it in Unclear.
- **Omit empty sections** except Goal and Unclear. Not every input has flows or entities.
- Prefer tables and short lists over prose.

### Section semantics

- **Goal** — 1–3 sentences: what must exist / change when done, and how to know it's done.
- **Actors** — things that *act*: people, roles, services, external systems, schedulers. Who triggers or performs steps
  in flows.
- **Entities** — things that *exist but don't act*: domain objects, data, resources. Capture properties and constraints
  (e.g. task "count words in text": entity `Word` — max length, allowed chars, separator rules). Relations between
  entities if relevant.
- **Flows** — main scenarios, one flow per scenario. Format depends on complexity:
    - simple, linear (≈ up to 6 steps, no real branching): numbered list `Actor → action → result`;
    - multiple actors interacting, branching, async/parallel parts: mermaid diagram (`sequenceDiagram` for actor
      interactions, `flowchart` for branching logic).
    - Keep diagrams readable (≈ up to 10–12 nodes). If more, group related nodes into one higher-level node (e.g.
      "Billing subsystem" instead of 8 billing services), or split into an overview diagram plus a detailed one per
      group.
    - Add failure/alternative branches only where the source mentions them or they are critical (mark inferred).
- **Implementation steps** — include only when the input asks to build/change something and is vague about how. Draft a
  plan: ordered, concrete, each step small enough to verify. Reference real modules/files found during verification, and
  account for discovered blocking limits. End each step with its complexity: `easy` (local, obvious change), `mid`
  (several files or a new piece of logic, known approach) or `hard` (cross-cutting, risky, or the approach is not yet
  clear). Skip when the input already has a plan or isn't an implementation task. Never in `project` mode.
- **Unclear** — open questions blocking or shaping the work. See below.

### Unclear questions

- Numbered `Q1`, `Q2`… across both subsections, so the user can answer by ID. IDs are stable: never renumber or reuse;
  new questions continue from the highest ID ever used (including IDs already in Decisions).
- Split into **Blocking** (can't start or will likely redo work) and **Non-blocking** (default is fine for now).
- Classify the same way in interactive and non-interactive runs. That nobody can be asked right now never makes a
  question non-blocking: a caller may show blocking questions to the user later.
- An existing project's spec provides background and decisions. Ignore its open questions and assumptions.
  Raise a question independently only when the requested work needs it.
- For a task spec or a new project brief used as a source, keep its blocking questions blocking, with their
  options and defaults, unless another source or the real system answers them.
- Both subsections are always present so they can be filled manually later. If empty, write exactly
  `No blocking questions.` / `No non-blocking questions.`. No other placeholders or references to Decisions.
- When options are clear, list them `a) b) c)`, put the recommended/default first and mark it `(default)` with a few
  words why.
- Include conflicts between sources, conflicts between source and real system (with evidence), and suspicious statements
  (contradictions, impossible numbers, AI-hallucinated-looking details).
- No filler questions. If a sensible default exists and stakes are low, state it as an `(inferred)` assumption instead
  of asking.

## 4. Write the file

The output format follows the extension of the output file: `.json` uses `spec.schema.json` (see **JSON format**),
anything else the template in `template.md`. Without a user-given path, write Markdown.

Location (first match wins):

1. path specified by the user in the request;
2. ticket-notes location from user instructions, if a ticket ID is given → `<notes-dir>/<ID>/clarified.md`;
3. ticket ID given → `./clarified/<ID>.md` in cwd;
4. otherwise → `./clarified/<short-kebab-slug>.md` in cwd.

Create missing directories. Don't overwrite an existing spec silently: if it exists, update it in place (preserve Q IDs,
Decisions and Changes) and say so.

Omit `## Decisions` on first write; add it with the first resolved question. Omit `## Changes` on first write; add it
(after Decisions) with the first `extend` change.

### JSON format

Same content and rules as the Markdown spec, as data. Write the complete, valid file every time.

| Markdown                                   | JSON                                                                        |
|--------------------------------------------|-----------------------------------------------------------------------------|
| `Sources:` line, date                      | `sources`, `clarified`                                                      |
| Goal, Actors, Entities                     | `goal` (Markdown), `actors`, `entities`                                     |
| Flow `F<n>`                                | `flows[]`: `body` holds the numbered list or the mermaid block as Markdown |
| Implementation step `... — done when · mid` | `steps[]`: `text`, `doneWhen`, `size`                                     |
| Blocking question                          | `blocking: true`, `status: "open"`, `answer: null`, `source: null`          |
| Non-blocking question, `assumed: <default>` | `blocking: false`, `status: "assumed"`, `answer`: the default, `source: "default"` |
| Option `(default — why)`                   | `options[]` with `default: true` and `why`                                  |
| Moved to Decisions as `Q<n>: <answer>`      | stays in `questions`: `status: "answered"`, `answer`, `source`: `user`, `code` or `task:<id>` |
| `(derived from Q<n>)`                      | `derivedFrom: "Q<n>"`                                                       |
| `moot after Q<n>`                          | `status: "obsolete"`, `answer: null`, `derivedFrom: "Q<n>"`                 |
| `## Changes` line                          | `changes[]`                                                                 |

- Except for existing project cleanup, never remove a question. Change its `status` and keep counting from the
  highest ID in `questions`.
- `(inferred)` marks stay in the text fields. Omit empty arrays except `questions`. No placeholder texts.
- Wherever the steps below say "move to Decisions", "record under Decisions" or "leave an emptied subsection", apply the
  mapping above instead.

## 5. Resolve questions (interactive)

After writing, print to chat: path, Goal line, and the count of blocking/non-blocking questions. In non-interactive runs
stop here. Otherwise offer to go through **Blocking** questions with AskUserQuestion (max 4 per call, options from the
spec, default first). Apply each answer as in **Apply an answer** (step 6).

Stop when the user declines or blocking questions are exhausted.

## 6. Follow-up modes

Every follow-up edits the target spec in place, keeps it distilled (same rules as step 3, no growing changelog prose in
sections) and updates the date in the `Sources` line to today.

### Apply an answer

Used by `answer` mode and step 5.

1. Find `Q<n>` in Unclear. If it doesn't exist, say so and stop. If it is already in Decisions, show the recorded
   answer and ask before replacing it.
2. Verify the answer against reality (step 2, scoped to what the answer touches). If it conflicts with evidence, keep
   `Q<n>` open, note the conflict under it with evidence, and tell the user. Don't silently accept it.
3. Move the item out of Unclear (leave an emptied subsection with its `No ... questions.` line).
4. Fold the decision into every affected section: Goal, Entities, Flows, Implementation steps. Remove `(inferred)`
   marks the answer confirms; rewrite parts it contradicts.
5. Record it under `## Decisions` as `Q<n>: <answer>`.
6. Ripple through the remaining open questions:
    - answered by this decision → move to Decisions as `Q<m>: <answer> (derived from Q<n>)`;
    - made moot → remove, record as `Q<m>: moot after Q<n>`;
    - changed → rewrite in place, keep the ID;
    - newly raised by the answer → add with the next ID.

Several answers in one call (`Q2: ... Q5: ...`) are applied in order, then rippled once.

### `extend` — add or change scope

1. Treat the request as an additional source. Run steps 2–3 on the delta only, using the existing spec (and its
   original sources, re-read if needed) as context.
2. Merge into sections: new actors/entities/flows/steps, edits to existing ones. Re-check whether the Goal changes.
3. Check existing Decisions and open questions against the change: if it contradicts a Decision, add a Blocking question
   instead of overwriting the Decision; re-ripple open questions as in **Apply an answer** step 6.
4. Add new questions for gaps the change introduces, continuing from the highest ID.
5. Append one line to `## Changes`: `<YYYY-MM-DD>: <short summary of the change>`.
6. If new Blocking questions appeared and the run is interactive, offer to resolve them as in step 5.

### `ask` — add a question

1. Search the spec (all sections, Decisions, Changes) and, if cheap, the evidence (code, tracker) for an answer.
2. Then:
    - already answered → don't add it; quote where it is answered (e.g. `Decision Q3`, `Entities: Word`) and offer to
      add it anyway;
    - answered by evidence but not in the spec → propose the answer with evidence and offer to fold it in as a
      Decision instead of a question;
    - duplicate or near-duplicate of an open question → point to it and offer to merge the wording into that ID;
    - otherwise → add it with the next ID, classify Blocking vs Non-blocking, add options `a) b)` with a default when
      clear.

### `refresh` — update a project spec from finished work

The target is a project spec (`Sources: project ...`). Sources: the project directory and the specs of finished tasks
named in the request, each with its task ID. The tasks are merged, so the code shows what was actually built.

1. Read the target and finished task specs. Verify what changed against the code. Without tasks, check the
   current implementation. If the project is still only a brief, retain its questions and follow the brief rules.
2. For an implemented project, apply the existing implementation overrides above. Update Goal, Actors, Entities
   and Flows from what was built. Drop outdated descriptions. Skip question discovery even when tasks disagree.
3. On refresh or regeneration, remove legacy Unclear sections and JSON questions with status `open` or `assumed`.
   Keep Decisions and their IDs, including answered and obsolete records. Never import task questions or defaults.
   If current behavior differs from a recorded decision, describe the behavior and note the discrepancy in Changes.
4. Add one `changes` entry for the refresh with the date and task IDs, or “refreshed against the code” without tasks.
5. Write to the requested path. Apply the same cleanup when converting Markdown to JSON. Report the path and
   changes without question counts for an implemented project.

### Report

For other follow-ups, print to chat: path and a short summary of what changed: sections touched, questions
added / resolved / derived / removed by ID, remaining blocking/non-blocking counts.
