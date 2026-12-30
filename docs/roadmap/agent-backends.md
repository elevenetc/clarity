[Roadmap](roadmap.md)

# BACKEND: Agent backends

**Status** — Proposed.

Clarity runs the `claude` CLI today. Users may want Claude, Codex or another model or agent instead. Put a generic
interface between the core and the agent so the backend becomes a setting.

## Main points

- One interface in the runner: start, resume and stop a session, and a stream of normalized events (turns, tool
  calls, subagents, usage, cost). [agentlog](../../cli/internal/agentlog/agentlog.go) and the [trace](../../cli/internal/trace/trace.go)
  read only normalized events.
- One adapter per backend. Claude is the first, then Codex and others.
- Agents differ in subagents, skills and session resume. The adapter declares what it supports, and the
  orchestrator prompt and the core adapt to it.
- A cheap first step for [benchmarks](benchmarks.md): keep the `claude` CLI and point it at another model
  through `ANTHROPIC_BASE_URL` and a compatible proxy. The log format stays the same.
- Choose the backend per project or per task, and record it in `state.json` and the trace.
