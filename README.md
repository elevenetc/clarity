# Clarity

Turns rough task descriptions into structured specs, and specs into merged code, with
[Claude Code](https://claude.com/claude-code).

Work in progress.

| Directory          | What it is                                                                                          |
|--------------------|-----------------------------------------------------------------------------------------------------|
| [`skill`](skill)   | `clarify`, a Claude Code skill that distills a ticket, document or project into a short spec        |
| [`app`](app)       | Electron board that clarifies a task, splits it into sub-tasks and implements them with subagents   |

The skill works on its own. The app needs the skill.

## Install the skill

```sh
git clone https://github.com/elevenetc/clarity.git
cd clarity
mkdir -p ~/.claude/skills
ln -s "$PWD/skill" ~/.claude/skills/clarify
```

Then in Claude Code:

```
/clarify path/to/requirements.md   create a spec from a document, ticket, link or pasted text
/clarify ~/dev/my-service          describe an existing project
/clarify Q2: offset based          answer an open question of the spec
/clarify add endpoint for totals   change the scope
```

Specs are written to `./clarified/` unless you name another path. See [skill/SKILL.md](skill/SKILL.md) for all modes and
[skill/template.md](skill/template.md) for the spec format.

## Run the app

Requires Node.js 22.12 or newer, Go 1.25 or newer, git, a logged-in `claude` CLI and the skill installed as above.

```sh
cd app
npm install
npm start
```

The app runs agents that edit code, commit and merge locally in the directory you choose, without asking for each action.
They are instructed never to push. Read [Permissions](app/README.md#permissions) before pointing it at your code.

[app/README.md](app/README.md) describes the workflow and the files it stores in `~/.clarity`.

## License

[MIT](LICENSE)
