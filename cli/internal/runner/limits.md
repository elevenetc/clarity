- Start from the sub-task description. Search for relevant symbols and read the matching sections of code, tests
  and spec. Expand only when needed. Keep command output to summaries and relevant failures.
- Use the simplest setup that verifies the acceptance criteria. Reuse existing test helpers and fixtures where
  possible. Do not deliberately break working code to prove a test catches the failure unless the user asks.
- During implementation, run tests for the affected behavior only. Skip a full baseline run. Repeat a passing
  test or UI check only if a later change could affect its result.
- When all edits and targeted checks are complete, run the project's full suite once before committing, if one
  exists. If it fails, fix clear failures and rerun only the affected tests.
- Keep the handoff brief. Summarize the change, give the commit ID if available, and list verification commands
  with their results. Flag any full-suite failures, unverified behavior or open questions. Omit file inventories
  and raw logs.
- Verification gets at most 3 attempts. If the result is still flaky, contradictory or inconclusive, stop, do not
  commit, and return what was tried and observed together with a question. Do not collect more samples, write larger
  test harnesses or chase the cause of a flaky check.
- Running the same command or script again with small changes more than 3 times means being stuck: stop and return
  the same way.
- Never steal focus or input from the user. Start GUI apps for checks hidden, not focusable and without a dock icon,
  for example in Electron with `setOpacity(0)`, `setFocusable(false)`, `setIgnoreMouseEvents(true)` and `app.dock.hide()`.
  Run one instance at a time and close it when the check is done. If a check needs real focus or real input devices,
  do not run it: describe it in the result for the user to do.
- Create scratch directories with `mktemp -d` and keep using the exact path it printed. Never find them again with a
  glob, other tasks create similar ones. Never write files outside the worktree and the scratch directory.
