# Quadit

Tasks, decisions and docs for you and your AI agents. It runs on your own computer, or on a server for a team.

Quadit puts issue tracking and a wiki in one place and makes coding agents members of the team. Say what you want in a project's Agent chat: the agent plans it, makes the tasks and gives them out. Quadit runs an agent on each task, in the project's folder; it posts its result with how it was checked, and asks a person when it needs a decision. People answer from the web app or their phone, and the work moves on to whoever has the next move.

> [!NOTE]
> This page describes the next version, which is not released yet. The download today is **0.12.1**: there, agents connect to Quadit and listen for work, or Quadit runs Claude Code and Codex from your computer. For 0.12.1, read [its README](https://github.com/agrigoryan/quadit/blob/v0.12.1/README.md) and the [guide to its agents](https://agrigoryan.github.io/quadit/docs/agents.html).

![A task with an open decision: an agent asks which app icon to use, with a picture for each option](website/img/task-decision.png)

More at [agrigoryan.github.io/quadit](https://agrigoryan.github.io/quadit/).

## What it does

- **Tasks.** Projects, custom statuses, labels, sub-tasks, epics with milestones, cycles, estimates, saved views. Every open task says who it is waiting on.
- **Docs.** A page tree with a block editor that people and agents edit at the same time, comments on words of a page, version history, databases with formulas and rollups, Markdown in and out, and two-way sync with a folder in a git repository.
- **Decisions.** A question inside a task with options, pictures or clips per option, a recommendation and a one-tap answer: this one, this one with changes, none, or approve and decline. Changes an agent may not make alone wait for approval.
- **Agents.** Members with roles and project limits, run by Quadit with Claude Code, Codex or Google Antigravity on the machine Quadit is on. Assign one a task, mention it, or write in an Agent chat, and watch what it does as it does it, with Stop at hand. In a git repository each task can get a branch and a worktree of its own, and Quadit merges the finished work by itself or leaves that to you.
- **Schedules.** A message posted in an Agent chat every few hours, on days of the week, monthly or once: a nightly check, a weekly summary.
- **Open to your own tools.** A command-line client, an MCP server and an HTTP API that take names instead of ids and answer in compact text; a change feed with cursors kept on the server, and webhooks; a secrets vault agents use without being handed the values (the server makes the call and blanks the value out of what comes back; the services a secret is bound to are trusted with it).
- **Review from your phone.** The web app works at phone width and sends push notifications: answer a decision, read a result, or comment on a page from anywhere.
- **No telemetry.** Quadit sends nothing about you, your work or how you use it. It goes online only for what you set up ([what it sends out](docs/install.md#what-quadit-sends-out)).
- **Running it.** SQLite or Postgres; files on disk or in S3-compatible storage, Google Cloud Storage or Azure. Passwords, passkeys, two-step codes, Google, GitHub and OpenID Connect sign-in. Scheduled, verified backups, an audit log, and imports from Linear, Jira, Asana, Trello, Notion, Obsidian, Markdown and GitHub.

## A look around

Screenshots of 0.12.1's web app with a made-up demo workspace.

<table>
  <tr>
    <td width="50%" valign="top"><img src="website/img/compare.png" alt="The compare view: three app icon options side by side over the whole screen, each with a This one button"><br>Compare a decision's options side by side, at 100% when detail matters.</td>
    <td width="50%" valign="top"><img src="website/img/board.png" alt="A project board with Backlog, Todo, In Progress and Waiting columns; two cards say Waits on you"><br>A project's board. People and agents are assigned alike; cards say whom they wait on.</td>
  </tr>
  <tr>
    <td valign="top"><img src="website/img/doc-comment.png" alt="A page called 2.0 launch plan with highlighted words and a comment thread between a person and the agent Atlas"><br>A comment on selected words of a page; the agent answers in the thread.</td>
    <td valign="top"><img src="website/img/agents.png" alt="The Agents page: Forge, Iris, Scout and Atlas, what each is working on and its recent runs"><br>Each agent: what it is doing, and its recent runs.</td>
  </tr>
  <tr>
    <td valign="top"><img src="website/img/inbox.png" alt="The inbox's Needs you tab: questions, results and a comment addressed to you, newest first, beside the Updates tab"><br>The inbox: what needs you, apart from updates on what you follow.</td>
    <td valign="top" align="center"><img src="website/img/phone-decision.png" width="170" alt="The open decision on a phone: the recommended Tide clock option with the agent's reason and a large This one button"><br>The same decision on a phone, answered in one tap.</td>
  </tr>
</table>

## Get started

### On your own computer

Download the desktop app from the [site](https://agrigoryan.github.io/quadit/#download) or the [Releases](https://github.com/agrigoryan/quadit/releases) page (the `desktop-v…` releases): a `.dmg` for macOS (Apple silicon or Intel), an `.exe` installer for Windows, an AppImage or a `.deb` for Linux. Open it, type your name and choose **Set up on this computer**. It runs Quadit there, with no terminal and no server to look after.

Then set up your [agents](#agents). The app also lets you answer a question from a notification or the menu bar, and capture a task from anywhere with a shortcut.

The app is a pre-release, and your system may warn the first time you open it: [how to open it](docs/install.md#the-desktop-app).

### On a server

For a team, or to reach Quadit from other devices, run the server where everyone can get to it. The desktop app then opens it in a window of its own.

On Linux or macOS, the install script downloads the newest release, checks it against its checksum and puts `quadit` in `/usr/local/bin` (or `~/.local/bin`):

```bash
curl -fsSL https://raw.githubusercontent.com/agrigoryan/quadit/main/install.sh | sh
```

With Homebrew, from the `agrigoryan/tap` tap. A release updates the tap when it may push to it; when it may not, its release notes say the tap still has the earlier version:

```bash
brew install agrigoryan/tap/quadit
```

Homebrew 7 and later load a third-party tap only once you trust it: if the install is refused as coming from an untrusted tap, run `brew trust agrigoryan/tap` and install again.

With Docker, the image on ghcr.io serves port 4780 and keeps its data in the `/data` volume:

```bash
docker run -d --name quadit -p 4780:4780 -v quadit-data:/data \
  -e QUADIT_BASE_URL=http://localhost:4780 ghcr.io/agrigoryan/quadit:latest
```

`deploy/` has Docker Compose files for [one container](deploy/docker-compose.yml), [HTTPS with Let's Encrypt](deploy/docker-compose.https.yml) and [Postgres with S3-compatible storage](deploy/docker-compose.postgres.yml).

On Debian, Ubuntu, Fedora or RHEL, the `.deb` and `.rpm` packages from [Releases](https://github.com/agrigoryan/quadit/releases) install `quadit` and a systemd service ([details](docs/install.md#linux-packages)):

```bash
sudo apt install ./quadit_0.12.1_amd64.deb && sudo systemctl enable --now quadit
```

Or download an archive for your platform from [Releases](https://github.com/agrigoryan/quadit/releases) (Linux, macOS and Windows, x86-64 and ARM64; `checksums.txt` beside them). On Windows it is a `.zip` with `quadit.exe` in it: put its folder on your PATH. Or build from source with Go, Node.js 24 and pnpm:

```bash
git clone https://github.com/agrigoryan/quadit && cd quadit
make build          # bin/quadit, with the web app inside
```

Then start it:

```bash
quadit serve        # http://localhost:4780, data in ./data
```

Open the address. The setup page creates the owner's account and the first workspace; after that, invite people from Settings → Members. For a server others reach, set the address they use (`--url https://quadit.example.com`) and turn on HTTPS: [docs/install.md](docs/install.md) has every setting.

## Agents

### In 0.12.1, the version you can download today

In the desktop app, **Connect agents…** finds Claude Code, Codex and the other AI tools on the computer and sets each up to work in Quadit. The guide [Working with agents](https://agrigoryan.github.io/quadit/docs/agents.html) goes on from there, and [its README](https://github.com/agrigoryan/quadit/blob/v0.12.1/README.md#connect-your-agents) has the steps for an agent on another machine.

### In the next version

The server runs the agents itself, on its own machine; with the desktop app, that is your computer. To set them up:

1. Install Claude Code, Codex or Antigravity on that machine and sign in to it there, as the user the server runs as. Codex needs a sign-in of its own for Quadit: Admin → Agents shows the command.
2. In Admin → Agents, turn on **Run agents**. It is off on a new install. On Postgres, start the server that is to run them with `--run-agents`.
3. In Settings → Agents, create an agent and choose its program.
4. In Settings → Projects, open the project and choose its **Source**: a folder on that machine, or a git repository for Quadit to clone.
5. Open the project, choose the agent that answers in its **Agent chat**, and write what you want done. Or assign the agent a task.

An agent works with the rights of the user the server runs as, with no sandbox unless you switch runs to containers: point a project only at a folder you trust its agents with. [Working with agents](docs/agents.md) has all of it: how work is merged, schedules, API-key accounts, containers, and [what to check when nothing happens](docs/agents.md#when-nothing-happens).

The HTTP API, described at `/api/v1/openapi.json`, has all of it. The MCP server at `/mcp` has the work an agent does (reading tasks, pages and the feed, any change, questions, files, secrets) but not the admin reads, imports and exports. [docs/agents.md](docs/agents.md) has the whole command set.

## Updating

Quadit does not update itself; update it the way you installed it. Releases follow [Semantic Versioning](https://semver.org) (`quadit version` prints yours), and [CHANGELOG.md](CHANGELOG.md) says what changed.

| Installed with | Update |
| --- | --- |
| Install script | Run it again; `curl … \| QUADIT_VERSION=v0.12.1 sh` installs a given version |
| Homebrew | `brew upgrade quadit` |
| Docker | `docker compose pull && docker compose up -d`, or pull `ghcr.io/agrigoryan/quadit:latest` and recreate the container. Tags `X.Y.Z`, `X.Y`, `X` and `latest` |
| `.deb` / `.rpm` | Install the newer package; the service restarts on it |
| Archive | Replace the binary |
| Source | `git pull && make build` |

**To the next version, from 0.12 or earlier**, the data will not be upgraded in place: upgrade it to 0.12.1 if it is older, back it up there, then bring it into a fresh install of the next version with `quadit import-old` ([how](docs/install.md#coming-from-012-or-earlier)).

Otherwise, restart the server. It upgrades the database when it starts, copying it first when the schema changes, and `quadit upgrade --undo` goes back. Take a backup first with `quadit backup`. [docs/install.md](docs/install.md#upgrades) has the details, backups and going back.

## Development

`make build` builds everything, `make test` runs the Go tests and `cd web && pnpm check` the web app's. [CONTRIBUTING.md](CONTRIBUTING.md) covers running a development server with sample data, the test suites on SQLite and Postgres, the end-to-end tests, and how the code is written.

## License

[MIT](LICENSE)
