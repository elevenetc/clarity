# Clarity

Desktop board that turns a rough task into merged code with the local Claude Code CLI.
Part of the [Clarity repository](../README.md). Work in progress.

## Run

Requires Node.js 22.12 or newer, Go 1.25 or newer, git, a logged-in `claude` CLI and the `clarify` skill, see
[Install the skill](../README.md#install-the-skill).

```sh
npm install
npm start
npm test
```

The app is a viewer of [`clarity`](../cli/README.md), the orchestration core in Go. `npm start` and `npm test` build it to
`bin/clarity`, and the app runs it as `clarity serve --stdio`. If it exits, the app starts it again. Tasks that you run
with `clarity run` in a terminal show up on the board too: replies, stops and deletions from the app reach that process.

## How it works

1. **New task** (`Cmd+N`) takes a description and an existing directory, and shows its current git branch. **Implement**
   or `Cmd+Enter` creates the task and starts working on it. **Save as Draft** only stores it with its files and the
   task options. No session runs until you press **Implement** in the bottom right corner of its **Spec** tab.
   Until then you can edit its description and its files there.
   Drop files on the dialog or paste them, for example a screenshot, to attach them to the task. While you drag
   files, the dialog darkens and shows **Drop here**. Attached files are listed under the text field. Click a
   file to open it in its default app, the cross removes it. A pasted image that is not a file yet opens as a temporary
   copy, changes to that copy do not reach the task. The files are copied to the task directory, and the planner reads
   them before it clarifies the task. Folders cannot be attached. If the clipboard has both text and an image of it, the
   text is pasted.
   A directory is a project, and the task is stored under it in `~/.clarity/projects`. To implement the task, the app
   starts one headless `claude` session in the source directory, with [orchestrator.md](../cli/internal/runner/orchestrator.md) as its
   instructions.
2. A planner session calls `/clarify` and splits the work into sub-tasks. Clarity then implements them: one worker
   session per sub-task, each on its own branch and worktree, up to 3 at once across all tasks (`maxWorkers` in the
   settings). Sub-tasks that change the same code run one after the other. Each finished sub-task merges into a
   shared task branch in its own worktree. Dependent sub-tasks can start as soon as their prerequisites land there. A
   conflict goes back to the worker of the sub-task, after 3 attempts to you in `Review`. The agents push nothing.

   **Require review**, **Feature branch** and **Create PR** default to off. Clarity remembers the switches for new tasks.

   - By default Clarity merges the finished task into the local branch checked out when you first pressed
     **Implement**, then removes the task branch and worktree.
   - Turn on **Feature branch** to keep a local branch for a pull request. The agent names the branch after the
     completed change, for example `feature/add-echo-endpoint`. If the name is missing, invalid or already taken,
     Clarity keeps `clarity-task/<task-id>`. Clarity removes the task worktree
     and shows **Ready to push** with the branch name. The initial branch stays unchanged.
   - **Create PR** is available while **Feature branch** is on. Clarity then pushes the finished feature branch, never
     with force, to the remote of the initial branch or else to `origin`, and opens a pull request against the initial
     branch with the GitHub CLI. This needs `gh`, installed and logged in. Until it is created the cards stay in **In
     progress** as one group, **Creating pull request…**, and the task is not done yet. Then the header shows a link to
     the pull request. If it fails, the group returns to **Review** as **Pull request failed**, the header shows the
     error and the branch stays: fix the cause and press **Retry PR** on the group or **Create PR** in the header. A creation interrupted by closing the app continues at the next start. Without
     **Create PR**, or if the task changed nothing, Clarity pushes nothing.
   - With **Require review** on, a reviewer agent reads the finished task branch first, without changing anything, and
     the task shows **Reviewing**. Merged sub-tasks stay in **In progress** until you approve, so cards only move forward.
     Sub-tasks whose worker asks for a review do not stop on the way: the reviewer gets
     their reasons. Then the task and its cards enter **Review** together. **Review task** in the header shows what the
     reviewer found: its findings, labelled such as `R1-2` for the second
     finding of the first review round and marked high, medium or low, with a proposed fix each and a button that copies them, the changed surface, such as endpoints, queries and
     configuration, the places worth reading and what is safe to skip. **Open in IntelliJ** opens the task worktree, the
     checkout of the reviewed commits, as a project in IntelliJ IDEA, and each place opens its file at the line in that
     window. The combined diff is folded below, with the number of added and removed lines. The dialog has one button,
     named after what it does: check the fixes to apply, the fixes of high findings are checked already, and describe further changes for **Apply proposed fixes**,
     **Request changes** or both. A worker makes them in the started sub-task **Requested changes**, the reviewer checks
     them, and the task returns to **Review**. With nothing checked or described the button is **Mark as Done**: it merges
     the task or keeps its feature branch. For a feature branch, **Create PR** next to it decides whether the core pushes
     it and opens a pull request, starting from the choice made when the task was created. It is only available for
     **Mark as Done**: requested changes come back to review first. A review that fails shows its error and leaves the
     decision to you.
     Closing the dialog leaves the task in review. The sub-tasks of a task in final review form one group with a
     **Review** button and need no individual approval.
     Cards marked **Review changes** still need an individual decision. Approving one merges only into the task branch.

   Once all sub-tasks finish, the board shows them as **In progress** while Clarity finishes the task branch.
   If the target checkout has uncommitted changes of tracked files, or untracked or ignored files where the merge adds
   a file, the sub-tasks form one group in **Review** titled **Awaiting clean target branch**. Other untracked files
   never block a merge. Clarity queues one merge for the whole task. Commit or stash your changes and leave the target
   branch checked out. Clarity watches the git directory and the changed files of the checkout while open, checks every
   5 seconds in case it missed a change, and resumes the queue after a restart. **Merge** in the group tries the merge
   at once, logs the attempt and shakes when the target is still not ready. It never forces a merge. Clicking the group
   opens a popup with the source and target branches and the paths that block the merge.
   A conflict or a change to the queued task branch requires review. Cards count as **Done** once the branch is finalized.

   Local merges require the initial branch to be checked out and clean. Resolve conflicts in the task worktree.
   Both modes require a clean task worktree. If either branch advances after you open the diff, review it again
   before approving. Tasks with nothing to merge can finish directly.

   Workers get at most 3 attempts to verify their work. A worker that gets stuck, or whose checks stay flaky, stops
   and the sub-task moves to `Clarify` with what was tried. A worker that fails stops its sub-task with the error. Apps started for checks stay hidden and never take focus.
   With **Auto start** off it stops after the split and leaves the sub-tasks in `To do`.
   **Start** on a card, or **Implement** in its details, implements that sub-task once its dependencies are done.
   **Implement** in the bottom right corner of the **Board** tab implements all of them and switches the task to auto.
   The details of a `To do` card show its brief in a text field until a reply is in flight or any sub-task of the task
   leaves `To do` for `In progress`, `Review` or `Done`. From then on all briefs are read-only, so that they cannot
   contradict work already under way. **Save and close** stores your changes without starting anything, **Implement** stores them and starts the
   sub-task, **Close** and `Esc` discard them. The agent implements the edited brief, even if it differs from the spec.
3. The planner and Clarity write sub-task state to files. The app reads them every second and shows them as cards.
   Click an `In progress` card to follow its worker: the details show its live log. Until a worker starts on the
   sub-task, the log of the planner is shown instead.
   The details show the state in the top left corner, a menu in the top right corner and, under the title, when the
   sub-task was created and last updated and its duration. Values that are not known are left out, for example the
   duration before the work starts.
   The duration is the time spent on the sub-task, counted as on the **Result** tab. It ticks while the agent works on
   the sub-task, stands still in any other state, continues when the sub-task is `In progress` again and is final in
   `Done`.
   A task is named after its description at first. Once the planner has split it, it gets a short name.
4. When only `Clarify` and `Review` cards are left, the task stops. Click a card to reply. Clarity merges an approved
   sub-task itself and sends a change request to the worker of the sub-task. The details of a `Review` card show the
   request of the agent and a field for the required changes. While the field is empty you can approve, text in it
   switches from approving to **Request changes**. The approve button says **Approve and merge** if the approval
   finishes the task and merges it into its target branch, and **Approve and continue** if other sub-tasks, a task
   review or a feature branch follow. An answer resumes the planner session. A card with a reply in flight stays in its column with a
   spinner. A `Clarify` card lists its questions, taken by their IDs from the task spec. In its details each question
   has the agent's options, with its default picked, and a field for your own answer, followed by an optional comment. **Clarify** sends all answers at
   once, a question without an answer stays open. After **Clarify** the planner either moves the sub-task to `To do`, also in auto mode, where it waits for
   **Start**, moves it to `Done` if nothing is left to build, or keeps it in `Clarify` with the remaining questions. It
   also updates the other cards the answer changes, and moves those it contradicts that are already in progress, in
   review or done back to `Clarify` with the question whether to keep, redo or drop them, and Clarity stops their
   workers. Answers sent while the planner works reach it right after its current session.
5. **Re-Spec** in the bottom right corner of the **Spec** tab rechecks the spec of a task that is not running and its
   `To do` and `Clarify` cards against the current code, for example after a rebase. The planner updates or removes
   outdated cards, then Clarity continues as the mode allows. Removed sub-tasks and the reasons are listed under `Changes` in
   the task's spec.

Each column has an icon, and the same icon marks that state in the sidebar and in the details of a sub-task. Until final review, a task shows
the first of `Clarify`, `Review`, `In progress`, `To do`, `Done` that any of
its sub-tasks is in. While it has none, it shows a spinner if the agent is writing the spec, and `Clarify` otherwise.
A draft has a pencil icon instead. The icon at the end of a sidebar row is different: it shows whether the agent stopped
or failed, or whether the task is ready to start.

Up to 3 dots after a project name show what happens in its tasks, one dot per task. Amber dots come first: the task
needs you, because it shows `Clarify` or `Review`. A blue dot is a running task that does not need you, or the agent
writing the project spec. If there are more than 3, each color that applies keeps at least one dot. Drafts, done tasks
and other stopped tasks have no dot.

**New project** takes only a directory. The app runs `/clarify <directory>` headless and writes a description of the
existing project to `spec.json` in the project directory. Until it is written, the center of the **Spec** tab shows
"Writing the spec…".

For an existing implementation, the project spec describes current behavior and constraints. It skips **Unclear**.
New tasks get a snapshot as `project-spec.json` (or legacy `project-spec.md`). The app leaves open questions and
assumptions out of this copy. Each task raises its own questions.

**Update spec (N)** counts finished tasks that await inclusion. Feature branch tasks appear in results but are
excluded from this count because Clarity does not track external merges. After a pull request lands, refresh the
project spec against the updated checkout.
It runs `/clarify` to fold in what was built and verify it against the code. Each task is folded in once.
Without new finished tasks, **Re-Spec** checks the current code. Both actions remove legacy open questions and
assumptions from implemented project specs, preserve recorded decisions and convert older `spec.md` files to JSON.

If the directory has no code yet, only a brief of what to build, such as a README or a PDF, the agent also writes
`new-project.json` to the project directory. The app then creates one task from it, named `Implement <project name>`,
with the brief files and the project spec attached and **Start implementation automatically** off.
Its agent writes the spec and splits it into sub-tasks in `ToDo` and `Clarify`, but builds nothing until you start them.
Blocking questions of the project spec stay blocking: a question that concerns the whole project, such as the stack,
becomes a `Clarify` card that the other cards wait for. A **Re-Spec** does not create a second
task.

Click a task or a project name in the sidebar to open it. The header of a project shows its name, the header of a
task `project-name: task-name`. Under it is the git branch: for a project the one checked out in its source directory, for
a task its merge target, task branch and active sub-task branches. Without a branch the line is left out. Both have the same menu and show the
error of a failed run.

Click **Projects** above the list to open the view of all projects. It has only the **Board** tab and, once any project has
a completed task, the **Result** tab: no spec, branch, menu or task log. To leave it, select a project or a task.

The menu at the right of the header has the action **Delete** and, under **Paths**, the source directory of the project
and the directory of the project or task in `~/.clarity/projects`. Tasks also list their task worktree while it exists. Hover over one of these directories to copy its path or
open it.

After you confirm **Delete** for a project, the app stops its running agents and deletes its directory in
`~/.clarity/projects` with all tasks, specs, logs, attached files and
worktrees, including uncommitted changes in the worktrees. The source directory is never deleted, and the
`clarity/...` branches of unfinished sub-tasks stay in its repository. A project whose directory contains the sources of a
project, for example a worktree that was added as a project, cannot be deleted.

**Delete** for a task, also for a draft, does the same with the task only: the app stops its agent, deletes its directory
and shows its project. Other tasks, the source directory and the `clarity/...` and `clarity-task/...` branches stay. A task whose directory
contains the sources of a project cannot be deleted either.

The entry of a task on the **Result** tab of its project has the same menu at its right end. A sub-task has it in the top
right corner of its details and at the right end of its entry on the **Result** tab of its task. Cards on the board have
no menu. For a sub-task **Paths** lists the source directory, the directory of the task and the worktree of the
sub-task if it has one.

**Delete** for a sub-task removes its file and its worktree, including uncommitted changes in it. Sub-tasks that depend on
it no longer wait for it. If the agent is running, the app interrupts it and continues it with the other sub-tasks. The
agent is told not to create the sub-task again. Merged commits, the `clarity/...` branch and the source directory stay. The
only sub-task of a task cannot be deleted, delete the task instead. A sub-task whose worktree contains the sources of a
project cannot be deleted either.

The **Spec**, **Board** and **Result** tabs switch between the spec, the cards and what is done. **Board** is shown only if
the task or project has cards, including hidden ones. A draft or a task whose first spec is not finished has only
**Spec**. The view of all projects always shows **Board**. With cards **Board** opens first, a tab you pick stays selected
while the task updates.

The tab titles show the progress. The icon of **Spec** turns into a spinner while the agent writes the spec, the first one
or a **Re-Spec**. The icon of **Board** turns into a spinner while the agent works on at least one sub-task. The numbers
after **Board** show completed sub-tasks over the total. `Board (4/8)` means 4 of 8 sub-tasks are done. For a
project they cover all its tasks, for all projects the tasks of all of them, including those hidden by **Hide completed**.
The tabs do not say why an unfinished task is not running, the icons in the sidebar do.

The **Spec** tab of a task starts with the brief: its description as you wrote it and the attached files, click a file to
open it in its default app. The spec, or the progress of writing it, follows. The agent writes the spec as `spec.json`
and the app shows it with the sections of `/clarify`: open questions under `Unclear`, answered and moot ones under
`Decisions`. Tasks from before `spec.json` keep their `spec.md`. A spec that is not valid JSON is shown as text with the
error.

The **Spec** tab of a draft shows only the brief, with the description in a text field. Changes are saved as you type, and
the task is renamed after the new first line. A blank description is not saved: the last text is kept, and **Implement**
is disabled until you type something. **Implement** sends the text in the field to the agent and makes the brief
read-only.

Drop files on the **Spec** tab of a draft or paste them to attach them, with the same rules as in the **New task** dialog.
The cross next to a file removes it from the draft, your original file stays. **Implement** waits for files that are still
being added. If one of them cannot be attached, the error is shown and the task stays a draft. After **Implement** the
files cannot be changed.

The **Result** tab of a task is shown once at least one of its sub-tasks is done. It lists each done sub-task on one
line: its title, the hash of its commit, the number of added and removed lines and the time spent on it. A sub-task has
no price, because only the cost of the whole task is known. The time counts while the sub-task is `In progress`, the
agent runs and you have not stopped the sub-task. The stretch before a crash of the app is not counted, because its
length is unknown. What is not known is left out, for example the commits of sub-tasks from before this feature.

Hover over the hash to copy it in full, its tooltip shows the subject of the commit. With several commits the line shows
the latest one and **+N more**, with the others in the tooltip. For a commit that is gone from the repository, for example
after a rebase, the tooltip says **Commit not found**. Such a commit is shown only if no other one is left.

A summary above the list shows the total number of added and removed lines, the cost of the task and the total duration.
The duration runs from the first start of a listed sub-task to the last end: parallel work counts once, idle time in
between counts too. A commit of several sub-tasks counts once. Without any known value there is no summary.

Once a task is completed, a **Timeline** below the list shows how it was built, from `clarity trace`. It has one lane
for the planner and one per sub-task. Each bar is one run of the agent, hatched stretches are waits for your reply: in
the lane of a sub-task for its questions and reviews, in the lane of the planner for questions about the spec, for
**Implement** and for a queued or reviewed merge. Stretches of at least 30 seconds in which no agent ran shrink to a
narrow striped break, so that waiting does not squeeze the work: hover over it for how long it lasted and what it
waited for. Hover over a bar for its duration, outcome, cost and tool calls. Below each lane are the time the agent worked, its tokens and
cost, its tool calls with the failed ones, the checks of its last result, restarts and merge conflicts. Tasks from
before workers show no tokens or cost per sub-task. **N failed tool calls** lists each failed call with its command or
file and the lines of its error. A shell command that only exited with 1 without an error line, such as `grep` finding
nothing, counts as minor and is shown muted. **N decisions** lists the choices the worker declared, with why
and the alternatives. Click the title of a lane to open the sub-task with its log.

The **Result** tab of a project looks the same and is shown once at least one of its tasks is completed: all its
sub-tasks are done, no agent works on it and no merge is pending. It lists the completed tasks, newest first, including those hidden by
**Hide completed**. The entry of a task shows the totals of its own **Result** tab, including the cost, and its latest
commit. The summary covers the listed tasks only: time and cost are the sums over them, idle time between tasks does not
count, and a commit of several tasks counts once. The list is read again when a completed task changes and when you open
the tab, not every second.

The **Result** tab of all projects works the same for the completed tasks of all projects, in the order of the sidebar.
The entry of a task starts with the name of its project, and the summary is the total over all projects.

The board columns follow the life of a sub-task: `Clarify`, `To do`, `In progress`, `Review`, `Done`. `Clarify` comes
first because its questions hold back the work, for a new project from a brief as for a task on existing code.
The board leaves out empty columns by default.
The board of a task shows its own sub-tasks, the board of a project shows the sub-tasks of all its tasks, each with the
name of its task. The board of all projects shows the sub-tasks of every project, each with `project-name: task-name`, and
says so if there are none yet. It has no **Stop All**. The arrow next to the project name collapses the project.

The task log is docked below the tabs. Click its title to fold it, drag its top edge to change its height. Both are
kept after a restart. It follows new entries while it is scrolled to the bottom.

The log lists what happened to the task, oldest first: its creation, your replies, starts, stops and requests to clarify again,
changes of the spec, sub-tasks that were added, removed or changed their state, and when the agent started, resumed,
finished, failed or stopped. Hover over a time for the full date, or over a shortened text to read all of it. Tasks from
before this feature show only their creation and your replies until their next run.

**Settings** at the bottom of the sidebar holds the defaults for all four task switches and, under **Board
view**, the options that apply to all boards. **Hide completed** removes tasks with the status `Done` from the sidebar and
their cards from the boards of a project and of all projects. Their projects stay listed, and running or failed tasks are
never hidden. Turn on **Hide sub-task details** to hide the note on sub-task cards. The sub-task dialog still shows
it. Turn off **Hide empty columns** to show all five columns.

**Stop** in the bottom right corner of the **Spec** tab stops the agent while it writes the spec, the first one or a
**Re-Spec**. Once the implementation has started, only **Stop All** in the same corner of the **Board** tab stops it. On
the board of a project it stops all running tasks that have cards. Both buttons are shown only while there is something to
stop.

The stop icon on an `In progress` card stops only the worker of that sub-task: the card stays in its column, marked
**Stopped**, and keeps its branch and worktree. The other workers continue undisturbed. The play icon on a stopped card
resumes its worker in the same session. **Stop All** stops every `In progress` card. They stay stopped until you resume
them one by one, or all together with **Resume**.

Closing the app interrupts the agents too. The icon at the end of the sidebar row shows why a task stopped. **Resume** on
the **Board** tab of a task, or on its **Spec** tab if the spec is not finished, continues from the saved state. Tasks
interrupted by closing the app, or by the app crashing, resume on their own at the next start.

## Permissions

Agents run with `--permission-mode auto`: Claude Code's classifier decides which actions are allowed, and anything that
would need a prompt is denied. Use it on code you trust.

## Files

```
~/.clarity/
  state.json
  projects/
    <directory-name>-<path-hash>/
      state.json
      spec.json
      new-project.json
      tasks/
        <task-id>/
          state.json
          events.jsonl
          title.txt
          branch-name.txt
          attachments/
          sub-task-<slug>.json
          ...
```

| File                   | Written by | Content                                                            |
|------------------------|------------|--------------------------------------------------------------------|
| Root `state.json`      | app        | Settings: **Auto**, **Require review**, **Feature branch**, **Create PR**, **Hide completed**, **Hide sub-task details**, **Hide empty columns**, log height and folding |
| Project `state.json`   | app        | Source path, collapsed or not, project spec status, task created for a new project, tasks folded into the project spec |
| Task `state.json`      | app        | Description, attachment names, auto, requireReview, featureBranch, createPullRequest, review rounds, task branch and outcome, pull request URL or error, session, run status, stop reason, replies, stopped and deleted sub-tasks, sub-task creation times |
| `events.jsonl`         | app        | Runs, sub-task state changes, spec changes and git operations, one event per line |
| `branch-name.txt`      | agent      | Suggested name for a completed feature branch                     |
| `title.txt`            | agent      | Short task name, replaces the first line of the description        |
| `attachments/`         | app        | Copies of the files attached to the task                           |
| `sub-task-<slug>.json` | agent, app | Brief, state, priority, complexity, dependencies, branch, worktree, commits, note, questions of a `clarify` sub-task. The app changes only the brief of a `todo` sub-task, and removes a deleted sub-task here and from the dependencies of the others |
| `spec.json`            | agent      | Output of `/clarify`, in a project or a task, see `skill/spec.schema.json`. Older tasks have `spec.md` |
| `new-project.json`     | agent      | Description and brief files of a project without code, see **New project** |
| `task-worktree/`         | app        | Task worktree, removed when the task finishes                       |
| `worktrees/<slug>/`    | agent      | Removed after merge, or by the app with a deleted sub-task         |
| `agent.log`            | app        | Raw output of `claude`                                             |
| `reviewer.log`         | app        | Raw output of the reviewer agent                                   |
| `run.lock`             | app, CLI   | Held by the process that runs the agent of the task or project     |
| `requests/`            | app, CLI   | Requests of other processes to the one that runs the agent         |

Do not move a project directory while it has unfinished tasks: their sessions and worktrees contain absolute paths.

Sub-task states: `todo`, `clarify`, `in_progress`, `review`, `done`.

`CLARITY_HOME` replaces `~/.clarity`, which is useful for trying things out.
