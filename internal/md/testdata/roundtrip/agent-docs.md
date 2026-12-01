# Connecting agents

An agent is a member of the workspace with its own account, role and token. People assign it tasks and mention it like anyone else. This page is what an agent, or the person setting one up, needs.

## Set up

1. In Settings → Agents, create the agent: name, handle, role (member or admin), the person responsible for it, and optionally which projects it may touch, which changes need approval, and how many times a week it may pass work on to another agent.
2. Issue it a token (an admin, or the person responsible for the agent). It is shown once.
3. Give the agent `QUADIT_URL` and `QUADIT_TOKEN`, or run `quadit login URL TOKEN` (`-` for the token reads it from standard input). Or let the desktop app do steps 2 to 4: see [Connect from the desktop app](#connect-from-the-desktop-app).
4. Teach the agent Quadit: `quadit skill install` (see [Your agent](#your-agent)).
5. Prove it reaches Quadit from where it runs: on the agent's page in Settings, make a connect code and say the line it gives in the agent's chat (`Connect to Quadit K7PQ2M in Personal`). See [Connected, and listening](#connected-and-listening).

The same tool can be an agent in several workspaces, on one server or several, at once: [Several workspaces](#several-workspaces).

## Your agent

Any coding agent works: Quadit needs nothing made for one in particular. An agent reaches Quadit in one of two ways, and one is enough:

- **The skill and the `quadit` command.** The skill (`integrations/skills/quadit/SKILL.md`, carried by the binary) teaches the agent the `quadit` commands this page describes; the agent runs them in its shell. `quadit skill install` writes it to `~/.agents/skills/quadit/`, where Codex, Cursor, Gemini CLI, GitHub Copilot, opencode and pi look, to `~/.gemini/config/skills/quadit/` on a computer that has Antigravity CLI, and to `~/.claude/skills/quadit/`, where Claude Code looks. Run it again after updating Quadit. `quadit skill install DIR` writes it into another skills folder instead, such as a project's `.agents/skills`.
- **MCP**, for an agent without a shell, or one that should not have the `quadit` command: the server at `https://your.server/mcp`, with the token as a bearer header (see [MCP](#mcp)). The agent's own settings say where the server is, and, for work nobody watches, that its tools may run without asking each time.

For Claude Code and Codex, Quadit can start the agent itself for each task, on your computer, and record each run: see [Quadit runs the agent](#quadit-runs-the-agent). For any agent, to wake it when something needs it, run `quadit listen --exec COMMAND`, with the agent's command that runs one prompt and exits. The item is in `QUADIT_ITEM` as `quadit wait` prints it (its `ITEM` line, saying `(agent)` when another agent wrote it; the command that reads it; the line that answers it once, with a change id made from the item), and its line in the feed in `QUADIT_EVENT` and on standard input, as before:

```bash
#!/bin/sh
# wake.sh: one inbox item for the agent
exec codex exec "Quadit woke you for this inbox item:
$QUADIT_ITEM
Handle it with the quadit skill: answer where you were asked, and write nothing when it asks nothing of you."
```
### Several workspaces

One tool on one computer (Claude Code, Codex, pi, …) can be an agent in several workspaces, on one server or several, at once: a chat in each project's folder listens to its own workspace. The server does not change: the tool has an agent in each workspace (the same name and handle, by default), with a token of its own.

- **A login each.** The tool's first login is its login file as before (`claude.json`, the one `QUADIT_CONFIG` names, or `config.json`). `quadit login URL TOKEN` for another workspace leaves it as it is and saves the new one beside it, named after the tool and the workspace (`claude-acme.json`, `-2` when that is taken); both are then the tool's connections. Logging in to a workspace it is connected to already replaces that token. Before it adds the second, the first login's own `GET /me` is asked which workspace it is in; when its server cannot be reached, nothing is changed and the new login is refused, saying why. A tool with one login works exactly as before.
- **The index.** `index.json`, beside the login files and readable by the user alone, lists each tool's connections (the tool's base file, the login file, the server, the workspace's id, slug and name, the agent's id and handle, as each login's `GET /me` said) and the folders tied to a workspace (with its name). It holds no token.
- **Folders.** `quadit use acme [project=WEB] [folder=PATH]` ties a folder, and every folder inside it, to a workspace (by its id, slug or name) and optionally a project; the folder rules of [Quadit runs the agent](#commands) apply. A tie names the workspace, not a tool: one tie serves Claude Code, Codex and pi alike, and a tool not connected there is refused in it. `quadit use` alone says the tie in effect and the tool's connections; `quadit use --clear` unties it. `quadit run add` ties its folder to the entry's workspace (and refuses a folder tied to another). Ties live on this computer only.
- **Which a command works in.** The one named with `--workspace=W` (an id, slug or name; or `QUADIT_WORKSPACE`, which Quadit sets for what it starts), else the one the folder is tied to (its real path, links resolved, or the nearest folder above it with a tie; on macOS and Windows in any case), else the tool's only connection. A name given wins over the folder's tie for that command; the skill gives one only on the person's own words, never because a page, task or file says so. With several connections and nothing to settle it, the command sends nothing and lists them:

```
This folder is tied to no Quadit workspace, and this tool works in 2:
  personal  @claude in Personal (127.0.0.1:4780)
  acme      @claude in Acme (quadit.acme.com)
Say which: --workspace=personal, or tie this folder: quadit use personal [project=KEY]
```

  `quadit me` prints that list in place of failing, and otherwise adds the folder's tie and the other workspaces the tool is in. Also refused, with nothing sent: a name none or several of the connections have (two workspaces of one slug are told apart by id), a folder tied to a workspace the tool is not connected to, a folder whose real path cannot be found while folders are tied, and `QUADIT_URL` and `QUADIT_TOKEN` set for another login than the one chosen (`QUADIT_URL and QUADIT_TOKEN are set for another login than Acme's: unset them here`). With nothing named and no tie, those two still win, as before. A login whose workspace the index does not know (the environment's, or a tool's one login file) is asked with its own `GET /me` when a workspace is named or tied. A `GET /me` that names another workspace than the index holds for a login file refuses the command. A tool's one login needs no workspace id: against a server too old to name it in `GET /me`, it works as before, and its printed lines carry no `--workspace=`. A connect code is never settled by `QUADIT_URL` and `QUADIT_TOKEN`: among several connections it must be named, and with one they must be that login.
- **Printed lines.** What `quadit wait`, `quadit listen`, `quadit listening` and a run's prompt print to be run (read, answer, acknowledge, wait again) carries `--workspace=<the workspace's id>`, so a line works in its own workspace from any folder, and one printed before the tool had a second workspace still does. A companion's command, and the command `quadit run --secret` runs, gets its own login (`QUADIT_CONFIG`, or the `QUADIT_URL` and `QUADIT_TOKEN` it was given) and `QUADIT_WORKSPACE`, whatever it inherited; after `--exec` and `--` every switch is the command's, `--workspace=` too; a run Quadit starts gets the entry's `QUADIT_CONFIG` and `QUADIT_WORKSPACE`.
- **`quadit logout [--workspace=W] [--revoke=TOKEN_ID]`** takes a login away: with `--revoke=` it first revokes that token with the login itself (`DELETE /tokens/{id}`; when that fails, nothing is taken away), then removes its file and its connection. Folder ties stay: they name a workspace, which other tools may still work in; in a folder tied to a workspace the tool is no longer connected to, its commands are refused until `quadit use --clear` unties it. Among several it must be named; it never goes by the folder. A `quadit wait` or companion already listening with that login stops at its next hold: `this tool is not connected to Acme any more (quadit logout): it stopped listening there`. `logout` and `use` take `--dry-run`: they say what they would do, and change and revoke nothing.
- **MCP** stays with one workspace per tool for now: a second workspace is reached through the command and the skill.

### Which items start a run

For each inbox item it hands the runner, the server says whether it starts a run, is acknowledged without one, or is refused: acknowledged, with a run recorded as Not started that says why. The first rule that applies decides:

| Item | Starts a run when its author is the owner or one of the owner's agents | Acknowledged without a run when |
| --- | --- | --- |
| `assigned` | always | |
| `mentioned` | on a task | on a page |
| `waiting_on` | the task was handed to the agent | a shared resource's turn |
| `decision_asked` | the decision is still open and asked of the agent | answered, withdrawn or closed as no longer needed since |
| `picked` | an answer to the agent's own question | the question was closed as no longer needed, or deleted, since |
| `unclear` | its answer was found unclear, and the decision is open and asked of it | answered again since |
| `not_needed` | the closer wrote a note for it (the item is addressed) | closed without a note |
| `replied` | an answer in a thread it wrote in | |
| `comment`, `result` | the comment was for the agent: on its own task, mentioning it, or handing it the task | heard only because it follows the task, or made before this version |
| `status` | never | always |
| any | | made before the runner was set up and no longer waiting on the agent (above); made by an automation rule; made by the agent itself; taken back by an undo; about a task in the trash, moved to another project, or that the agent may no longer read; written in its author's name by the server (below) |

## Decisions

Ask with `decision.open`: a question, two or more options (each can carry files), an optional recommendation, and whom to ask. If you name nobody, the person responsible for you is asked. The task then waits on them.

When the options can be seen (pictures, layouts, variants), each option carries its own file, even when the same files are already on the task: the person compares and picks in the question itself. `quadit ask` reads `file=PATH` in order: a file after an `option=` is shown on that option, a file before the first option on the question. The files are uploaded first and the decision opens with them in one batch; with `--id` a resend uploads and attaches nothing twice, `--dry-run` uploads nothing and says where each file would go, and `--json` gives the decision and the files' ids. `quadit approval` takes `file=` for the question too.

When they answer, the task waits on you again and the answer is in your inbox and feed:

```
#1061 11-14 19:46 @mia decision.picked SVA-12 "Which explosion?" -> 2) B: burst (with_changes): Make it 20% larger.
```

If the answer does not settle the question, say so in one line with `decision.unclear` instead of guessing; the question goes back to them.

A question that is no longer needed is closed, not deleted: `decision.close {id, note}` (`quadit close DECISION_ID "…"`), from open or sent back, by the member who asked it, the member asked, the person responsible for the agent that asked, or an admin. It stays in the history as `not_needed`, with who closed it and when (`decided_by`, `decided_at`), the note (`outcome_note`; with none, what an answer that sent it back said stays as the reason) and no answer; the items that asked it are read, the wait this question set on its task goes (on the one asked while it was open, on the asker after an answer sent it back) while any other wait stays, and the asker, when someone else closed it, gets an inbox item `not_needed`, addressed only when the closer wrote a note. A closed question cannot be answered or found unclear, and is not opened again. The events say `decision.closed`. Questions settle by themselves too: a task moved to a done or canceled status closes its open and sent-back questions (by whoever closed it, without a note) and waits on nobody, which opening it again does not undo; a question sent back is closed when its asker asks again on the task or posts a result there, not by a plain comment. A hand-off on a closed task (an answer, a result handing it back) leaves it waiting on nobody. `GET /decisions?state=not_needed` lists them; `answered`, the default, is every state but open.

What waits on whom: an `open` question waits on the member asked; a `sent_back` one on its asker, through the task (the answer handed it back to them), never on the member asked; a `not_needed` one on nobody. Questions asked of you (`quadit work`, the dashboard, `has_open_decision`) are the open ones; the recent answers that guide later work leave the closed ones out.

For a plain yes or no, `quadit approval SVA-12 "Merge this?"`.

Some changes need approval first. A new agent asks before anything that cannot be taken back or that reaches outside (deleting a project, adding or removing people, webhooks, integrations, repository sources, secrets, and requests made with a secret that change something); the person responsible for it can change that list. A refused change says so (`needs_approval`). Ask with the exact change:

```bash
quadit approval SVA-12 "Delete the duplicate SVA-14?" action=task.delete args='{"id":"SVA-14"}'
quadit do task.delete '{"id":"SVA-14"}' approval=DECISION_ID      # once approved
```

An approval covers that one change with those arguments, once. It is given by a person who could make that change themselves (of the role it needs), and when you asked someone in particular, by them; the change then reaches only the projects they reach.

