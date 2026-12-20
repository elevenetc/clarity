---
name: clarify
description: Turn a vague, messy or over-long task source (ticket, pasted text, PDF, doc, link) into a short standardized Markdown brief with Goal, Actors, Entities, Flows, Implementation steps and Unclear questions. Use when the user says "clarify", "/clarify", "what does this ticket actually want", "make sense of this spec", or hands over a long AI-written requirement and asks what to do.
---

# Clarify

Convert uncertain input into a compact, structured brief the user can act on. The brief is a **distillation**, not a
rewrite: shorter than the source, every line earns its place, gaps become explicit questions.

## 1. Collect sources

Accept any mix of:

| Input                        | How to read                                                                                                                                                                                                          |
|------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Issue / ticket ID or link    | Use the issue tracker's CLI or MCP tool if available (check user instructions for which one and for any local ticket-notes location). Prefer the authenticated tool over web fetch: tracker links are often private. |
| Other link (wiki, doc, spec) | Matching CLI/MCP tool if available, else web fetch for public pages; if inaccessible, ask the user to paste the content                                                                                              |
| File path (pdf, md, txt)     | Read tool (PDFs: use `pages` for long docs)                                                                                                                                                                          |
| File path (docx, rtf, odt)   | Convert to text first (e.g. `pandoc`, or `textutil -convert txt` on macOS), then read                                                                                                                                |
| Pasted text                  | use as-is                                                                                                                                                                                                            |

If no source is given, ask for one. If several are given, merge them and note conflicts in **Unclear**.

## 2. Verify against reality

Don't trust the source blindly. It is often written by a PM or an AI without knowledge of the actual system. If you have
access to more context (related code in cwd or known project dirs, issue tracker, linked tickets, docs, CLI tools), use
it to check the source and fill gaps:

- **Existence**: do mentioned services, classes, tables, endpoints, configs already exist? Mark new vs existing, use the
  names the code uses.
- **Blocking limits**: find constraints in the real system that the source ignores or contradicts: hard limits, quotas,
  schema constraints, API contracts, auth boundaries, missing capabilities, dependencies on other teams. These must
  appear in the brief. They go into the relevant section (Entities constraints, Flows, Implementation steps), and if
  they conflict with the source, into **Unclear → Blocking**.
- **Wrong statements**: if the source claims something the code/tracker disproves, say so explicitly.
- **Self-answer**: resolve questions from evidence instead of asking the user.

Cite evidence briefly: `(code: path/File.kt:42)`, `(ticket: PROJ-456)`. Keep it targeted. Check what the task touches,
don't audit the whole system.

## 3. Distill

Rules:

- **Compress hard.** Drop motivation essays, restatements, generic best practices, boilerplate "considerations". Target:
  brief is a fraction of the source length.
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
  account for discovered blocking limits. Skip when the input already has a plan or isn't an implementation task.
- **Unclear** — open questions blocking or shaping the work. See below.

### Unclear questions

- Numbered `Q1`, `Q2`… across both subsections, so the user can answer by ID. IDs are stable: never renumber on update;
  new questions continue from the highest existing ID.
- Split into **Blocking** (can't start or will likely redo work) and **Non-blocking** (default is fine for now).
- Both subsections are always present so they can be filled manually later. If empty, write exactly
  `No blocking questions.` / `No non-blocking questions.`. No other placeholders or references to Decisions.
- When options are clear, list them `a) b) c)`, put the recommended/default first and mark it `(default)` with a few
  words why.
- Include conflicts between sources, conflicts between source and real system (with evidence), and suspicious statements
  (contradictions, impossible numbers, AI-hallucinated-looking details).
- No filler questions. If a sensible default exists and stakes are low, state it as an `(inferred)` assumption instead
  of asking.

## 4. Write the file

Use the template in `template.md`.

Location (first match wins):

1. path specified by the user in the request;
2. ticket-notes location from user instructions, if a ticket ID is given → `<notes-dir>/<ID>/clarified.md`;
3. ticket ID given → `./clarified/<ID>.md` in cwd;
4. otherwise → `./clarified/<short-kebab-slug>.md` in cwd.

Create missing directories. Don't overwrite an existing brief silently: if it exists, update it in place (preserve Q IDs
and Decisions) and say so.

Omit `## Decisions` on first write; add it with the first resolved question.

## 5. Resolve questions (interactive)

After writing, print to chat: path, Goal line, and the count of blocking/non-blocking questions. In non-interactive runs
stop here. Otherwise offer to go through **Blocking** questions with AskUserQuestion (max 4 per call, options from the
brief, default first). Apply answers back into the brief:

- move answered item out of Unclear (leave the emptied subsection with its `No ... questions.` line),
- fold the decision into the relevant section,
- record it under `## Decisions` as `Q<n>: <answer>`.

Stop when the user declines or blocking questions are exhausted.
