# Working with agents

An agent is a member of the workspace that a program does the work of: Claude Code, Codex or Google Antigravity. You assign it tasks and write to it like anyone else. When you do, the Quadit server starts the program in the project's folder on its own machine; the program works there and answers on the task. The first part of this page is for the people who set agents up and work with them. From [A session in five calls](#a-session-in-five-calls) on, it is the command set the program uses.

## Your agent

A workspace admin creates the agent in Settings → Agents: its name and handle, its role (member or admin), what it runs on (the provider, which is the program it runs as, a model and a reasoning level), instructions of its own, and optionally which projects it may touch, which changes it must ask a person before making, and how many times a week it may hand work on to another agent. Suspending it there turns it off: nothing starts it until it is resumed, and a run already waiting for it ends without starting.

**Model and reasoning level.** The choices are the program's own: Quadit asks Claude Code, Codex and Antigravity which models they offer and which reasoning levels each model takes, when it starts, every six hours and on Check again (`GET /api/v1/w/-/agents/host` has them), so a new model shows up without a new Quadit. No model is started for that. Default leaves the choice to the program. While a program has given no list, and for a model the list leaves out, choose Another model and type its name as the program takes it. A model that goes from the list stays chosen, marked as not in it; if the program no longer takes it, the run fails and says so. A level the model does not take is lowered to the highest it does. A change counts from the agent's next run.

**For one task, chat or schedule.** The same button chooses another provider, model or level where the work asks for it; everything left alone goes on as the agent is set. The agent stays who it is: its name, its instructions and what it may do are the same on every provider.

- **A task** (`task.create` and `task.update {program, model, effort}`, `quadit update SVA-12 program=codex effort=high`, `default` to take it back): what its assignee works on it with. The task says who chose it. A review of it, or another agent asked something there, works as that agent is set. Given to another agent, the task keeps its level, and starts from that agent's own provider and model.
- **An agent chat** (`chat.set_model {id, program, model, effort}`): what its replies work with. Choosing another agent for the chat starts again with how that agent is set.
- **A schedule** (`schedule.create` and `schedule.update {program, model, effort}`): what its messages are answered with, else what the chat's replies are. A reply that also answers a person's words works as the chat does.

A model is always one provider's: named without one, it is of the provider the work is on. Another provider can be chosen in the middle of a conversation, and then starts at the next message. Each has a session of its own there: the one turned to is told what was said in the chat so far, or reads the task, and the one turned back to goes on in the session it had and is told what was said since. What an agent did with one provider and did not write down is not known to the other.

An agent that hands out tasks from a chat chooses the model and the level for each by how hard the work is: lighter for small, clear work, higher for work that is hard to get right, and nothing for ordinary work. What you say holds ("use high for this one"), and an agent working by itself never changes what you or another agent chose. It chooses another provider only when you ask for one. `quadit models` (`GET /agents/models`) lists what each agent is set to and what each program offers.

## Where agents run

Quadit runs every workspace's agents itself, on one machine: the machine of the server that holds them. The programs, their sign-ins and the projects' folders are that machine's. There is no way to attach a computer of your own to a server elsewhere: to have agents work on your computer, run the server there. The [desktop app](install.md#a-server-on-this-computer) does that with its server on this computer, which holds the agents as any server on SQLite does.

**An agent runs as the server's user.** The program works in its folder with the rights of the user the server runs as, and unless runs are [in containers](#several-workspaces-on-one-install) there is no sandbox: it can read and change what that user can, its other projects' folders included. Set a project's source only to a folder you trust its agents with. A process that leaves what the program started and clears its environment can outlive a stop ([Limits](#limits)).

A server on SQLite always holds its install's agents. Of several servers on one Postgres database, only those started with `--run-agents` may, and one of them holds them at a time ([Several servers](install.md#several-servers)). The agents' own files are in the data folder, under `agents`: the tasks' worktrees, the runs' logs (the last 20 runs'), and records of what was started.

### Turning them on

An install admin runs them, in the admin area under Agents (`GET` and `PATCH /api/v1/admin/agents`):

- **Run agents**: off on a new install and after a restore. While off, no run starts in any workspace; runs under way go on to their end, and their agents can still be written to.
- **Agents at work at once**: from 1 to 16, across every workspace, 10 by default. More wait their turn (`busy`). The programs themselves take most of the memory, a few hundred megabytes each and more for what they start, so on a small machine set fewer. A run counts until its program is proven ended. Each workspace can be held to fewer ([Several workspaces on one install](#several-workspaces-on-one-install)).
- **Paused**: nothing new starts until it is resumed; runs under way go on.
- **Continue work after a restart** (`continue_interrupted`): on by default. Off, work cut short as Quadit stopped waits for Continue ([When Quadit stops](#when-quadit-stops)).

Merges, removals and clean-ups are held back too: while the agents are off or paused, in the 30 seconds after they move or the install is restored, and while the server stops for the app's quit, none starts; they wait, and what already started goes on to its end. Every member sees whether the agents are on or paused, how many run at once, and which programs are found and signed in (`GET /api/v1/w/-/agents/host`), never a path.

### Several workspaces on one install

The install's agents serve every workspace on it, each within what the install admin grants it. In the admin area, under Agents, Workspaces (`GET /api/v1/admin/agents/workspaces`, `PATCH /api/v1/admin/agents/workspaces/ID`), an install admin sets for each workspace:

- **Allowed**: whether it may run agents on this install at all. A new workspace is allowed when "New workspaces may run agents" is on (`new_workspaces_allowed` in `PATCH /api/v1/admin/agents`), as it is by default: one company with several workspaces is the usual install.
- **The most runs at once** it may have, from 1 up; none set, the install's own Runs at once.
- **Its folders**: the folders its admins may point projects into. An install admin may point a project anywhere; the workspace's admins only inside these, and a folder whose links lead out of them is refused ([A project's source](#a-projects-source)). None given, only an install admin can set a project's folder there. Each is a full path, neither the data folder, inside it nor holding it; it need not exist yet, the source's check says when a folder is not there.

Within that, the workspace's own admins set in Settings → Agents (`workspace.agents.set {enabled, parallel}`):

- **Run agents in this workspace**: their own switch, on by default.
- **Agents at work at once**: at most the most the install admin gave it; none set, that most.

Every member sees whether agents run in the workspace and the number in force; only its admins see its folders. A workspace's run starts only when the install's agents run, the workspace is allowed and switched on, it has fewer runs under way than its own number, and the install fewer than the install's. When runs of several workspaces wait for the install's slots, the next goes to the workspace with the fewest runs under way, and within it to the run asked for first: one workspace's queue cannot take every slot from another's. Merges, removals and clean-ups start only in a workspace allowed and switched on, and count against no number. Turning a workspace off, or no longer allowing it, stops nothing under way: Stop each run as ever.

**Sign-ins and API-key accounts.** By default, an allowed workspace's agents use the host machine's own sign-ins ([Programs and sign-ins](#programs-and-sign-ins)). Both install admins (in Admin → Agents) and workspace admins (in Settings → Agents) can also add **API-key accounts** for `claude`, `codex` or `agy` and assign individual agents to them in the agent's settings (`account_id`). Workspace-owned API keys are stored encrypted in the workspace's secrets and can only be used by agents in that workspace. Each run under an API-key account starts with its own isolated home directory (`<data>/agents/homes/<account>`) and program config folder (Claude Code's, Codex's or Antigravity's), strips host provider credentials from the environment, masks the key from logs and transcripts, and passes the key only to the agent program — never to setup scripts, hooks, or git. Usage-limit holds are tracked independently per account, and rotating an account's key clears its hold.

**Container isolation (`isolation: "container"`).** An install admin can switch run isolation to **Container (Docker / OCI)** in Admin → Agents (`PATCH /api/v1/admin/agents {isolation: "container", container_image: "..."}`), with optional per-account `container_image` overrides. Container images must include `git`, the agent CLI (`claude`, `codex` or `agy`), and the `quadit` CLI on `PATH`. Container mode enforces strict boundaries:

- Only **API-key accounts** may run in containers (`host_login` agents wait with `needs_api_key_account`), and an image must be configured on the account or install (`no_container_image`).
- Only `worktree` sources (and workspace agent chats) run in containers; `in_place` sources wait with `source_not_ready`, project agent chats mount the main checkout read-only (`/work:ro`), and workspace agent chats do not attach host sources.
- Instead of a linked `git worktree`, each task gets a standalone `--shared` clone at `<data>/agents/work/<id>` (with `origin` removed and only the repository's `.git/objects` mounted read-only), so container hooks and `.git/config` can never touch the host repository.
- Containers launch via `docker run --rm --init --user <uid>:<gid> --cap-drop=ALL --security-opt=no-new-privileges:true --pids-limit=512`, forwarding secret env vars only through a mode-`0600` `--env-file` (never in argv), preserving the host Docker client environment separately, mounting only `/work` and the account's isolated `/home/quadit`, and rewriting loopback `QUADIT_URL` to `host.docker.internal` (override with `QUADIT_CONTAINER_URL` on native Linux hosts where the server listens only on loopback).
- `.quadit/setup` runs inside the container (never on the host, and without the API key).
- Merges fetch the task's branch from `<data>/agents/work/<id>` into a temporary host ref on the **host** using Quadit's hardened git environment (`NoHooksDir`), never inside the container and never overwriting existing host branches.
- Container names are recorded in the runner's group records and labeled per data directory so startup recovery and quarantine checks verify container termination before releasing locks.

**The limit (host mode).** In default `host` mode, every run on the machine runs as the server's operating-system user, whatever its workspace. A workspace's folders limit what its admins can point a project at, not what a running program can read: an agent of one workspace can read and change another workspace's folders, and the server's own files, as that user can ([Where agents run](#where-agents-run)). Switch to container isolation when workspaces must not reach each other's files.

### Programs and sign-ins

When the server takes the agents it looks for `claude` (Claude Code), `codex` (Codex) and `agy` (Antigravity) on its own `PATH`, and asks each whether it is signed in, without signing in (`claude auth status`, `codex login status`, `agy login --status`). Check again, on the Agents page (`POST /api/v1/admin/agents/check`), looks again: after you install a program or sign in to it.

Install the programs on the agents' machine. While one is not signed in there, its agents' pages, the work that waits for it and the Agents page say so. With Quadit open on that machine itself, an install admin presses **Sign in** there: the program's own sign-in opens in the browser, Quadit notices when it is done, and the work that waited starts by itself. Opened from another computer, the Agents page shows the command that signs it in instead, to run in a terminal on that machine as the user the server runs as, then Check again. Either way the program signs in by itself, with its own maker; Quadit never reads or copies a sign-in.

**How agents are set up** is an install admin's choice on the Agents page, one for all three programs (`PATCH /api/v1/admin/agents {"setup": "clean"}` or `"personal"`):

- **Clean setup**, recommended and what a new install has. Agents know only what you tell them in Quadit and what is in the project. The own instructions of the user the server runs as (`~/.claude/CLAUDE.md`, `~/.codex/AGENTS.md`, `~/.gemini/GEMINI.md`), their settings, plugins, hooks, skills, connected tools and memory stay out, and so does the model they chose there: an agent with no model of its own works with the program's default. The project's own setup counts: its instructions, its skills and its settings (`.claude`, `.codex`).
- **My own setup.** The programs work as they do when that user starts them: in their usual folders, with the sign-in, settings, instructions, plugins, hooks, skills and connected tools already there. Nothing else has to be signed in to. All of it can change what an agent does, and where several people share an install, it is the same one person's setup for everyone's agents.

What differs by program:

- **Claude Code** works in that user's home with their sign-in in both setups, or where the server's environment points it (`CLAUDE_CONFIG_DIR`, which Quadit never sets). The clean setup tells it to leave the personal settings out.
- **Codex** keeps its sign-in and its settings in one folder and cannot be told to leave the settings out. So in the clean setup it works in a folder of Quadit's own, `<data>/agents/homes/codex`, and needs a sign-in there, once. In your own setup it works in `~/.codex`, or where `CODEX_HOME` of the server's environment points.
- **Antigravity** keeps its settings and sessions in a folder of Quadit's own, `<data>/agents/homes/agy`, in the clean setup, and in its usual one in your own. Its sign-in is that user's in both, which it keeps in the system's keychain. On a machine without one (a Linux server) it keeps the sign-in in a file instead; whether the runs of the clean setup find it there is not verified yet: use an API-key account if they do not.

**How much of each plan is used** is at the very bottom of the sidebar: every provider with its most used limit, and behind it each limit and when it resets. The model picker shows the same for the provider you look at. Each program tells it by itself (`claude` with `/usage`, `codex app-server`, `agy usage`), which takes nothing off the plan; Quadit asks only while somebody has it on their screen, and not again within 5 minutes. Numbers that could not be read anew are shown with their age. An older program that cannot tell, and an agent with an API-key account, have none (`GET /api/v1/w/WORKSPACE/agents/plans`).

You can switch at any time. A run under way ends in the setup it started in. The programs are then looked at again, and the next runs work in the other setup. An agent on Claude Code goes on in the same conversation; Codex and Antigravity do not find theirs in the other folder, so those agents start a fresh one, told what was said before. Work for a program that is not signed in there waits. An agent with an API-key account always has a clean setup of its own.

The Docker image and the Linux packages run the server as a user of their own, `quadit`, and carry no agent program: install the programs for that user and sign in as it. The machine also needs git 2.29 or later: without it the agents do not start, and the server tries again every 5 seconds, saying why in its log.

### What a program, a setup and git get

What the server starts gets of the server's environment only what is named for it, never the rest; three lists, one for each:

- **Git**, which Quadit runs itself to make, fetch, merge, push and remove worktrees, gets the least: the system's (`PATH`, `HOME`, `USER`, `LOGNAME`, the temporary folder, `LANG` and `LC_*`, `XDG_CONFIG_HOME`, `XDG_RUNTIME_DIR`, `SSH_AUTH_SOCK`, the keyring's `DBUS_SESSION_BUS_ADDRESS`, and on Windows what its programs need to start, `SystemRoot`, `APPDATA`, `USERPROFILE` and the like), proxies and the certificates trusted (`HTTPS_PROXY`, `NO_PROXY`, `SSL_CERT_FILE`…), and git's settings (`GIT_*`, but those that point git at another repository). Quadit's own git runs none of your hooks; a merge and its push run them, with what a setup gets.
- **A worktree's `.quadit/setup`**, and your hooks in a merge, get that and what your commands build with: `SHELL`, `TZ`, the rest of `XDG_*`, `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE`, and where toolchains are (`*_HOME`, `GOPATH` and Go's others, `NVM_DIR`, `VIRTUAL_ENV`, `PKG_CONFIG_PATH`…).
- **The program** gets all of that, `TERM`, `NO_COLOR`, `RUST_LOG`, and its own provider's: for Claude Code `ANTHROPIC_*`, `CLAUDE_CONFIG_DIR`, `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`, `CLAUDE_CODE_USE_FOUNDRY`, the three `CLAUDE_CODE_SKIP_…_AUTH` and `CLAUDE_CODE_OAUTH_TOKEN`; for Codex `OPENAI_*`, `CODEX_API_KEY` and `CODEX_ACCESS_TOKEN`; for Antigravity nothing (a `GEMINI_API_KEY` of the server's environment reaches it, and is used, only when the pass list names it). Its `HOME` is the server user's, and in the clean setup Codex's `CODEX_HOME` is the folder Quadit gives it; in your own setup, the server's environment's.

None of them gets `QUADIT_*` of the server's own environment or another Claude Code session's `CLAUDECODE` and `CLAUDE_CODE_*`, and another token there (`GITHUB_TOKEN`, `NPM_TOKEN`, a database's address) reaches none of them. A setup and a program find the server's own `quadit` first on their `PATH`, and get the run's own `QUADIT_URL`, `QUADIT_TOKEN`, `QUADIT_WORKSPACE`, `QUADIT_RUN`, `QUADIT_SLOT` and `QUADIT_BIN`, the server's own `quadit`: another one that a program's shell finds first, as your shell's settings can have it, hands what it is asked to that one (v0.13.0 and earlier do not know to, so keep an installed `quadit` up to date).

**The pass list** passes more: `quadit serve --agents-pass-env LIST`, or `QUADIT_AGENTS_PASS_ENV`, names between commas, `NAME*` for every one starting so (`QUADIT_AGENTS_PASS_ENV=MY_PROVIDER_KEY,ACME_*`); a name that is neither stops the server from starting, saying which. It is the install's: every workspace's runs get what it names. The Agents page shows an install admin the names it holds, never their values. What it names reaches the program and a setup, never git or your hooks. Another provider's variables, the clouds' sign-ins (`AWS_*`, `AZURE_*`, `GOOGLE_*`, `VERTEX_REGION_*`, `CLOUD_ML_REGION`) and `CLAUDECODE` reach a program only when the list names them, and never a setup. **With Claude Code on Amazon Bedrock or Google Vertex AI, name the cloud's variables in the pass list**: `CLAUDE_CODE_USE_BEDROCK` reaches the program by itself, but the region and the credentials it needs do not (`QUADIT_AGENTS_PASS_ENV=AWS_*` for Bedrock; `GOOGLE_*,CLOUD_ML_REGION,VERTEX_REGION_*` for Vertex).

**What is masked.** What a run shows comes from what its program printed, and a program's tool can print a secret (`env`, a failing script's dump). Before anything is cut, sent or written to the server's log, Quadit masks the secrets it knows of, each at least 8 characters long: the run's token (shown as `[run token]`), the server's database address, its install secret, the desktop app's key, the value of every provider's and cloud's variable of the server's environment, and of each variable the pass list passes whose name holds KEY, TOKEN, SECRET, PASSWORD, PASSWD, CREDENTIAL or AUTH (not AUTHOR), any case, or whose value is an address with a password or token in it; each is shown as `[secret]`, and a text that would still give one away once its escapes are read is left out whole. What it cannot know is not masked: a secret a tool reads from a file and prints, a shorter value, one under another name, and one printed split across lines or cut by the program itself. A message shown as it is written holds back what could begin a secret until the rest says whether it is one, but a secret written with escapes (`qd_…`) may show its first letters before the whole of it is withheld.

## A project's source

A project's agents start once its **source** is set and ready: where its code is on the agents' machine, and how they work in it. A workspace admin who may write in the project sets it, in Settings → Projects → the project → Source (`PUT /api/v1/w/-/projects/KEY/source`); anyone who reads the project sees it.

**Who may set its folder.** Setting a local folder, changing it, taking it as it is now or removing it is for that workspace admin when they are also an install admin, any folder, or when the folder lies inside one of the folders the install admin gave the workspace ([Several workspaces on one install](#several-workspaces-on-one-install)); with none given, only an install admin can set a local folder. A folder outside them is refused (`outside_roots`), saying which folders may be used; so is one whose links lead out of them, found when the agents' machine checks the folder with its links resolved, and that source does not become ready. Changing only the merging or the pushing needs no such check. When the install admin later takes a folder away from the workspace, the sources in it stay as they are, and install admins see them marked as outside the workspace's folders.

**Server-managed git sources (`kind: "git"`).** A workspace admin can also point a project at a remote git repository URL (`https://`, `ssh://`, or `git@host:path`, with an optional workspace secret for HTTPS authentication and an optional relative `subfolder` for monorepos), even when the workspace has no allowed host folders. Quadit clones the repository into `<data>/agents/clones/<source-id>`, always runs it in `worktree` mode with `push: "after_merge"`, injects the HTTPS token transiently via `GIT_CONFIG_COUNT` only during network git calls (never writing credentials to `.git/config` or command arguments), and refuses to clear or replace a git source while any done merge on it still has unpushed commits (`unpushed_work`). Non-install-admins cannot clone `file://` URLs.

| Field                          | What                                                                                                                                                                                                                                                                                                                                            |
| ------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Folder (`path`)                | The folder's full path on the agents' machine, which may not be the machine you set it from. For a git repository, its top folder. Not the data folder, inside it or holding it (with Docker, keep the code out of `/data`), and not a folder another project's source is, holds or lies in, in any workspace                                   |
| How agents work in it (`mode`) | `worktree`: each task gets a worktree and a branch of its own, side by side, made from the base; in the agent chat, the agent works in the main checkout. Needs a git repository with a commit. `in_place`: every run works in the folder itself, on what is checked out there, one run at a time; any folder; Quadit merges and pushes nothing |
| Base branch (`base`)           | Worktree only. Each task's worktree is made from it; a local branch of that name must exist. Left out: origin's default branch when the repository has a remote that says one (`refs/remotes/origin/HEAD`), else the branch the checkout is on when the source is set, else `main`                                                              |
| Merging (`merge`)              | Worktree only. `auto` (the default) or `ask` ([Merging](#merging))                                                                                                                                                                                                                                                                              |
| Pushing (`push`)               | Worktree only. `after_merge` (the default): the base is pushed to origin after a merge when only the merged tasks' work would go; `never`: Quadit never pushes, you do                                                                                                                                                                          |

The agents' machine checks the folder (within 30 seconds), and the source says what it found: ready, not there, not a folder, not a git repository, not the repository's top folder, the base branch not there, overlapping another source, cannot be read, or changed. Its project's runs wait until it is ready (`source_not_ready`). **Changed** means the folder or its repository is no longer the one first found there (moved, cloned again): "Take it as it is now" (`POST …/source/repin`) takes it as it is now, or set another. Check again (`POST …/source/check`) has it looked at again.

Changing the base, the merging or the pushing takes effect at once. Changing the folder or the mode, or removing the source (`DELETE …/source`), is done by the agents' machine, and only while nothing uses the source: no run, merge or removal under way, nothing held there (`in_use`). The project's live worktrees must be named to be given up (`abandon`): they end abandoned, their folders kept as they are, for you to look at. Meanwhile the project's runs wait (`source_changing`); with no source they wait `no_source`. A change made against a source that changed since it was read is refused (`source_changed`), saying what it is now.

## Merging

In a folder of worktrees, each task's agent commits to its task's branch; Quadit merges that branch into the base, never the agent by hand. The source's `merge` says when:

- **`auto`**, for a task an agent chat handed off: the chat's agent merges it once it has read the task's result, with `quadit task merge KEY`. For a task you assigned to an agent directly: Quadit merges it by itself once the task is done (its run ended done, or someone moved it to a done status) and no run of it is open, and says how it went on the task, in fixed words, as the agent. One that failed is tried again when the task's next run ends done.
- **`ask`**, for a task an agent chat handed off: the chat's agent asks with `quadit task merge KEY --ask`, which checks everything a merge checks, then asks the chat's person on the chat, in fixed words: the task, its branch and commit, the base, and "and push to origin" when the source pushes. A yes merges exactly that, once, within 24 hours; anyone who may write in the project and read the chat may give it. For a task you assigned directly: nothing is merged until a person merges it.

**A change that conflicts with the base** goes back to the agent that made it, whoever had it merged (Quadit, a chat's agent, or an approval) and reviewed or not: Quadit says on the task which files conflict, opens it again and starts the agent, which merges the base into its branch. It is merged, or its chat hears of it, once it is done again. Only a merge a person asks for leaves the task as it is: they read the conflict in the answer and say what follows.

**A person merges** with Merge under Branch on the task, or `quadit task merge KEY` with their own login (`POST /api/v1/w/-/tasks/KEY/merge {request_id, intent: "merge"}`): any member who may write in the project, whatever the source's `merge` says, the task done or not, while no run of the task is open. `--ask` is an agent's alone. The call waits for the merge's end; one that ends early leaves a started merge to run to its end, and cancels one still queued.

**What a merge does.** When the main checkout is on the base, it merges there, so what you see in the folder is up to date; it refuses, changing nothing, while a tracked file is changed there or a merge, rebase, cherry-pick, revert or bisect is under way. When the main checkout is on another branch, it merges in a folder of Quadit's own, removed after, and leaves yours as it is; it refuses while the base is checked out in another folder. The task's branch must stand at the commit its last run ended at. Then it merges with your own hooks (`git merge --no-ff`, the message `Merge KEY (BRANCH)` with a trailer `Quadit-Operation: ID`), within 10 minutes, and checks the result: a merge commit whose parents are exactly the base before and the task's commit. A merge that fails is aborted and the checkout checked as it was; a conflict names its paths, and so does a file in the way of what the merge writes. It pushes only when the source's `push` was `after_merge` both when the merge was asked for (for one a person approved, when the question was put) and when it comes to push; then within 10 more minutes (30 in all), and only when origin has one address, the same for fetching and pushing and with no name or token in it, no push or mirror setting of its own, the base follows origin's branch of the same name or none, a fetch of the base worked, the push is a fast-forward, and every commit it would publish was brought in by a merge Quadit made into this source and base, or is such a merge's commit; else it says why, and you push. It pushes with a lease and no tags. **Whose the merge commit is**: the repository's own identity, when git has one for it there (its `user.name` and `user.email`, the server user's git configuration, or `GIT_AUTHOR_*` and `GIT_COMMITTER_*` in the server's environment); when git has none, never one it would make up from the user and the machine's name, the commit is authored and committed as `Quadit <quadit@localhost>`, for that merge alone. The source's check finds which, and its page says it (`merge_identity`: `repository` or `quadit`). It ends `merged_pushed`, `merged_not_pushed` (saying why), `merged_push_unknown` (the push was made and its result could not be read), `already_in` (the task's work is in the base already) or failed, saying why, and it says how many commits it brought in. Then the task's worktree is merged, and the [clean-up](#the-clean-up) removes it.

### Reviews before merging

Another agent can check a task's change before it merges. That is off until somebody asks for it: a project's General settings say which changes are reviewed, under Goals and reviews (`review` in the project's `settings`; the project's source must be worked in worktrees).

| Setting                                  | What                                                                                                                                                                                                                                |
| ---------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Review before merging (`review`)         | When I ask (left out, the default), every change except small ones (`large`), or every change (`every`)                                                                                                                             |
| A small change is up to (`review_small`) | How many added and removed lines a small change has at most, 20 unless the project says otherwise. Quadit counts them on the task's branch each time its agent ends; a change with a picture or another binary file is never small  |
| Reviewer (`reviewer`)                    | The agent that reviews. Left out, Quadit picks an agent of the project that runs another program than the builder's, else another agent, else the builder itself, started afresh. With none that can, the task waits for its person |

**One task can differ, and one goal.** Say it in the agent chat ("just merge this one", "have this reviewed"), change Review on the task, or `quadit update KEY review=yes|no|default`. What a person said of a task goes before what they said of its [goal](#goals) (Review each change before merging, on its approval), and that before the project's setting, both ways. An agent may ask for a review of its own task, never take one away. The task says how it stands and why: "Not reviewed. Small change, 6 lines".

**How it goes.** When the task is done, or its agent has handed back a result, and the agent has ended, Quadit starts the reviewer in the task's worktree, and holds the merge until that exact commit passed; nothing else merges it meanwhile, neither Quadit, a chat's agent nor an approval. The reviewer reads the task and the change, runs the project's checks, changes nothing, and ends with a verdict. Only a change that does not do what was asked, loses or corrupts data, or crashes or breaks something is held up, and only when the reviewer shows it: `quadit review fix "WHAT IS WRONG::HOW IT SHOWS"`, with the exact steps or a failing test. Quadit does not take a problem without that. A suspicion, or a matter of style, holds nothing up, and finding nothing is a good result (`quadit review pass "WHAT YOU CHECKED"`). What must be fixed is posted on the task and goes straight to the builder, which goes on in its session; the new version is reviewed again, a small one too. That review checks only that what was found is fixed and what was changed since, not the whole change again; the same goes for a version that passed and was changed after, for a conflict with the base. A reviewer may add up to three short notes (`note="TEXT"`): they fold into one line under the verdict, and nobody works on them. After three versions in a row that need a fix, the task stops and asks its person. A review that ends with no verdict is tried once more, then waits for a person: Review again, or merge it anyway. A chat that handed the task off hears that it is done once its review passed. A branch that [conflicts with the base](#merging) goes back to the builder, and what comes of it is reviewed.

**A person can always merge** without waiting: Merge on the task says what that leaves out and asks once more, and the task shows that it was not reviewed (`quadit task merge KEY --without-review`, `without_review: true` in the call). With merging set to `ask`, the person is asked only after the review passed.

### Merging into another branch

A task's work goes into the project's base, or into a branch of the task's own: **Merges into** on the task and in the New task dialog, `quadit new SVA "Load faster" merge_into=faster`, `quadit update KEY merge_into=faster` (`default` for the project's), or say it in the agent chat ("do this on a branch of its own"). Use it to keep a larger piece of work apart until all of it is there.

The task's worktree is made from that branch and merged into it; everything above holds, with that branch as the base. A branch that is not there yet is made with the first work that goes into it, from the project's base. The branch cannot change once the task's worktree is made: the next one, after a merge, can go elsewhere. In a folder worked `in_place` nothing is merged, so there is nothing to choose.

A task that waits for another (`blocked_by`) starts once that one's work is in the branch its own work goes into. So a task into `main` that waits for one merged into `faster` waits until `faster` is merged into `main`, by you or by a task; Quadit looks for it every few seconds here, and once a minute at origin.

## Worktrees

A task's worktree is in the data folder, `agents/work/ID` by an id of the worktree's own, on a branch `quadit/KEY-XXXXXXXXXXXX` (the task's key and 12 letters of that id), made from the base: from your local branch when it holds origin's (the same commit or ahead of it), else from `origin/BASE`. With a remote, Quadit first fetches that one branch of origin into `origin/BASE`, within a minute, and nothing else (no other branch, tag or prune, whatever your fetch settings say); a fetch that fails is noted in the agent's work shown, and the base as last fetched is used. A task keeps its worktree from run to run until it is merged or removed. On Windows Quadit's git takes paths past 260 characters (`core.longpaths`), as a worktree's files lie deeper than a checkout's.

**`.worktreeinclude`**, a file at the top of the main checkout (at most 64 KiB), names the files git ignores (`.env`, a local config) to copy into a new worktree: one pattern per line, as Go's globs read them (`*` within one folder; no `**`), `#` for a comment. A file is copied only when git ignores it both in the checkout and in the worktree, never over one the worktree has, and a link only when it points inside the tree; at most 1,000 matches, 10,000 files and 1 GiB. The agent's work shown says what was left out, and the run's log what was copied.

**`.quadit/setup`**, in the worktree itself (what the task's branch holds), runs before the agent's first run there: a file, not a link, in a folder `.quadit` that is not a link, executable on macOS and Linux. It runs in the worktree for at most 8 minutes, with `QUADIT_TASK`, `QUADIT_WORKTREE`, `QUADIT_MAIN_CHECKOUT` (the source's folder) and `QUADIT_SLOT` beside the run's own; whatever it leaves running is stopped before the program starts. A setup that fails fails the run, saying its last lines, and the next run tries it again. The setup is whatever the task's branch holds: an agent, or whoever pushes to the base, can change what runs on the agents' machine, as they can change any script you run. On Windows it is run by the `sh` of the Git for Windows whose `git` Quadit runs, whatever its `#!` line says; with a git without it (MinGit) the agents do not start. Keep the setup's line endings LF there (`.quadit/setup text eol=lf` in `.gitattributes`).

**`QUADIT_SLOT`** is the worktree's number among its source's live worktrees, the lowest free one from 1, kept for its life: what a setup picks ports or a database by, so that tasks side by side do not collide.

A worktree source takes one run per task at a time, its tasks side by side; a chat's run in the main checkout waits only for another chat there, and for a merge into it. A source worked in place takes one run at a time.

### The clean-up

Once a task's worktree is merged, Quadit removes it by itself, its folder and its branch, when nothing in it is at risk; it never asks. Closing a task removes nothing. With anything at risk it stops, changing nothing, and the worktree waits for a project admin, as does any worktree not merged.

A **project admin** (a workspace admin who may write in the project) removes one with Remove branch, in the branch's menu (`POST /api/v1/w/-/worktrees/ID/remove {request_id, confirms?}`). Quadit takes an **inventory** first: the branch and its commit, the commits no other branch or tag holds, the staged and changed files and the conflicts, the files git does not track, the files git ignores (counted, with their size), and your own files in the worktree's git folder. With commits, changes or files not tracked at risk, the removal stops (`needs_confirmation`), naming its inventory, and says what is at risk; Remove again, confirming that inventory (`confirms`), removes it, unless anything changed since (`digest_changed`), when nothing is touched. **What git ignores in a worktree (`.env`, `node_modules`, build output) is never at risk, and is deleted with it.** A removal moves the folder aside (`agents/removed/ID`), takes the inventory again and compares it, removes the worktree, and deletes its branch only at the commit it found it at. Refused: past 8 GiB, 200,000 files or 5 minutes of inventory (`too_large`); a submodule, a repository inside it, a locked worktree or a file-system monitor (`unsafe`); its branch checked out elsewhere (`branch_checked_out`).

Beside Remove: **Abandon** ends a worktree and leaves its folder as it is, for you; **Accept the loss** ends one whose folder, registration and branch are all gone (its task's runs wait `tree_lost` until someone does); **Check again** has the agents' machine look at it.

## Operations

A merge and a removal are **operations**, of an origin (`run`: a chat's agent; `approval`: a person's yes; `person`; `system`: Quadit's own merge or clean-up), shown on the task and read at `GET /api/v1/w/-/operations/ID` (`?wait=SECONDS`, at most 30). Each is `queued`, `running`, then `done`, `failed`, `canceled`, `unresolved` or `closed`. Who asked one, or a project admin, cancels it while queued.

**Unresolved** means Quadit began an act it cannot take back (a merge, a push, deleting a folder or a branch) and could not prove how it ended: the server stopped during it, or git failed in a way that leaves it unknown. Quadit never guesses and never repeats it. While a merge is unresolved, no other merge goes into that source and its chats wait (`merge_unresolved`); a removal unresolved leaves its worktree unknown (`tree_unknown`). Look at the checkout, put right what is wrong, then a project admin closes it (`POST …/operations/ID/close`): for a merge, the agents' machine reads the base, and when the task's commit is in it the worktree counts as merged (`already_in`); a removal is closed and asked again.

An operation or a worktree of another machine (the agents moved, or the install was restored) is only closed or abandoned, never acted on here.

## Held processes and leftovers

Quadit starts each program, setup and git in a group of its own, and stops the whole group at a run's end. A group it cannot prove ended is **held**: what it keeps (its worktree, or its source's folder) takes no run (`tree_busy`, `source_busy`), and it counts against the runs at once. The Agents page lists what is held; Clear (`POST /api/v1/admin/agents/quarantine/ID/clear`, `?stop=false` to only look) stops what is left of it and clears it once it is proven ended, or says what still runs there (`still_held`), with each process. A hold also clears by itself when Quadit later proves the group ended.

**Leftover folders** (`POST /api/v1/admin/agents/leftovers`) lists what is in the agents' folders for worktrees and agent chats that no record names, with its size and when it changed. Quadit never deletes them: look inside, and delete them by hand on that machine.

## Limits

Quadit finds what a program started by the group it started it in, and by a mark in its environment. What it cannot find:

- everywhere: a descendant that leaves its group, closes what it inherited **and** clears its environment;
- on Linux: a process that made itself non-dumpable, whose environment only root can read;
- on macOS: a descendant that leaves its group and closes what it inherited is found only when macOS shows its environment, which it does not for Apple's own programs (`/bin/sh`, `/bin/sleep`, `/usr/bin/git` …);
- on Windows nothing leaves a group: a group is a job, which holds whatever the program started and ends it with the job, when Quadit stops it or the server ends; Quadit proves a group ended by its job.

## Giving an agent work

Assign a task to an agent, mention it in a comment, answer its question, or reply in a thread it wrote in. Each of these asks the agent for work on that task, for you. With no run of the agent open on the task, it asks for a run: one turn of the agent on that task. With one open, what you wrote waits for the agent, who reads it in that run or the next; the next run is for whoever asked first among those still waiting.

- **At once**, a new run shows as a block in the task's timeline, right after what asked for it (after its whole thread, for a reply in a thread); a run that goes on from another, with nothing new asking it, shows where it was made. While you write, the comment box (and a reply's box in a thread) says what sending would do: whether it reads it in a run already open, waits and why, or starts nothing and why; in an agent chat, only what keeps the agent from answering.
- **Working**: from the moment you ask, whatever the server makes ready first (the task's worktree, the program's start: its steps are in the run's log). When nothing comes of it for over a minute, the block says so. As the agent works, its words show in the block as it says them, and its work (commands, edits, reads, searches) is folded into one line per stretch, such as "Ran 6 commands and edited 3 files", that opens to each call, a command's output and an edit's changes. A call that failed and that the agent got past stays folded with the rest: the line ends with "1 failed" in gray, and opens to the command, its output and its exit code; a failure inside a subagent is counted on the subagent's row, which opens to it. Only when the program itself fails right after a failed call is that call shown in red, already open. The call it is at is named on that line, except with messages only. A long run shows its newest part, the earlier ones when you ask. How much shows is yours to choose, kept with your account, in the timeline's menu or Account settings: everything, quiet (the lines are counts, with the call it is at, and open only to what failed) or the agent's messages only, with a line for what failed. With Claude Code, a message shows as the agent writes it, and the agent's to-do list, when it keeps one, shows as its plan in every setting: each entry to do, in progress or done, and how many are done, the list going on from run to run of one conversation, and while the run works its line names the entry in progress, when the list it sends holds it (a long list is cut to its first entries and "… and N more", and an entry in progress past the cut is not named). While the agent only thinks, its line says Thinking, and the thinking row how long so far; Codex shows a message once it is whole, and no plan.
- **Waiting**: something keeps it from starting, and the block says what (see [When nothing happens](#when-nothing-happens)).
- **Done**: the program's last message is posted on the task as the agent's reply to you, unless it is empty or you may no longer comment on the task (the run's summary keeps its start then); it shows as the last message in the run's block, or under the last comment the run took or its agent wrote meanwhile. An ended run shows its reply and one line of what it did, such as "Ran 6 commands and edited 3 files", which opens to its steps, as many as you chose to see ("Show what it did" where it only wrote, or its steps are not read yet); one you watched as it ended stays open, and one whose program failed is open. A run with no reply shows its last words, or its summary. A run that failed, was stopped or did not start says why in words, and, where there is something to do, what. Details on the block's line say the model, how full its context is, the tokens and the cost, each where its program tells it, and the task's branch; the files that changed in its folder since it began show under it, by git's counts of lines (none when the folder is not a git repository, or git takes too long). They are the folder's changes, not the agent's alone: edits someone else made there meanwhile are counted too, and where a file was already changed before the run, its counts are from the last commit and an edit that leaves them the same is not shown. At most 200 files are named, the rest counted.

What a run shows is masked as [What is masked](#what-a-program-a-setup-and-git-get) says.

Write to the agent while it works and Quadit gives it your message in that run, at its next step; what it is doing goes on. Under the message it says how far it got: **Waiting** (Quadit has it, the agent does not yet; you can still edit or delete it), **Received** (the agent took it in this run), or **once the work under way ends** (this run is not given it: a stop was asked, someone else asked for the run, or the agent itself did not take it before). A run is given only what its own person writes to it, not another agent's words nor what a schedule posts, one message at a time and in order; one it had not taken when it ended starts the next run. What the agent does from then on shows under your message, and so does its reply at the end of the run. In an agent chat the agent is told to answer what you write there at once, in a line or two under your message, and then to go on. **Stop and send**, beside Send while the agent works, stops the run and starts the next one with your message, in the same session, with what else waited for it (`run.stop` before `message.create`, in one batch).

A person who may change the task stops a run with Stop on its block (or its line on the Agents page); the server stops the program, and the block says who stopped it. A stop ends that run alone: what waited for the agent meanwhile (messages it had not taken, what a schedule posted, the results of tasks it handed off) starts its next run. Of a run still queued, a stop drops what that run was for and what you wrote with it. While it stops, Force stop (asked to confirm) ends the program at once, which may leave a change it was making half made; it is sent once, at once, and when the server cannot be reached the confirm says it was not sent. If the run has not ended within 2 minutes of a stop (30 seconds of a force stop), the server ends it anyway, and the block says so first: the program may still be running, and new work may wait until it has ended. Only people stop runs.

The Agents page shows each agent with its open runs (the task, for whom, since when, and why a queued one waits) and its last few runs, how each ended, in words; and whether the agents run or are paused, and which programs are signed in.

**Usage limits.** When the program hits its usage limit, the run ends saying so, and when the limit resets if the program said. That program's account is then held (until the reset the program said; when it said none, 30 minutes, doubling with each limit in a row up to 4 hours): new runs for it wait, saying until when, and the run goes on by itself once the hold ends.

A chat or a task that waits this way offers to continue with another provider that is signed in and not at its own limit: a button for each. It is then chosen for that chat or task, as if picked there, until you pick again. A workspace admin can tick "Every time" beside the button, or set it in Settings → Agents under At a usage limit (`workspace.agents.set {at_limit: {"claude": "codex"}}`, `""` to take it back): that provider then goes on by itself with everything that waits for the limit in the workspace, and the work is back on its own provider once the limit resets. It is always another provider, never another account of the same one. A schedule or a review set to a provider of its own only follows the setting.

**Missing sign-in.** A program that is not signed in ends its run saying so. Press Sign in where it is said, on the agents' machine ([Programs and sign-ins](#programs-and-sign-ins)), and the run goes on by itself.

**Going on.** When an agent asks you something and ends its turn, your answer starts it again, in the same session of its program when its folder and program can go on in it, else in a fresh one, told what came before. A run stopped at a usage limit or a sign-in goes on the same way, by itself, if its program had taken the prompt, nobody asked it to stop, and the agent, you and the task still stand (you may still give it work there); else it goes on only when asked again. A session that is lost (the agents moved to another machine, or its program no longer has it) is started fresh.

**Agents going in circles.** Agents start each other as often as the work needs: there is no limit by the hour. What Quadit stops is a line of work that goes round and round. A line is everything that goes back to one thing a person said, across tasks, Agent chats and the tasks agents make. It goes in circles after 12 runs on one task, or 200 in all, that ended with nothing new: no commit on a task's branch (or, where agents work in the project's folder itself, no file changed), and no word from a person. In a plain folder without git Quadit cannot tell what changed, so there only the 200 count. A line that does bring something new each time is stopped after 1,000 runs. Reviews, what a chat hears of its tasks, and runs that go on after an interruption or a limit do not count toward the 12 and the 200; nor do runs still queued or at work.

What would start next then waits: its place in the task or chat says so (`circles`), and the person it was for finds it in the inbox and under Needs you on the agent's page. **Continue** at any of them starts everything that waits in the line for that person, and counting begins anew; what waits for someone else keeps waiting for them. If a run that was still at work brings something new after all, the line goes on by itself. Writing to the agent yourself starts it at once, as a line of its own.

### What reaches an agent

A person's comment on a task that mentions nobody reaches the inbox of the task's assignee and of whoever the task waits on, whether or not they follow it; a reply also reaches whoever wrote earlier in its thread. A comment that mentions someone other than its author is for them: it reaches no other agent through the task or the thread, except an agent that asked its author by mention earlier in the thread (below), and people still hear it as before. Mentioning only yourself counts as mentioning nobody. Whom a comment hands the task to is told either way. An agent's comment reaches another agent only by mentioning it or handing it the task, or when an agent chat comments on an open task it handed off, mentioning nobody (what is still missing: the task's agent goes on), or, as a reply, when that agent asked its author by mention earlier in the thread: the one who asked hears the answer without being mentioned, and its own reply after that does not wake the one it asked unless it mentions it again. So agents answer only what is asked of them, and not each other.

An inbox item is read once its member acts on it. A comment, a reply or a result a member posts on a task, or an answer they give there (`decision.pick`, `decision.unclear`), marks read their own unread items of that task from before it, a person's and an agent's alike; items of other tasks, and those that come after, stay as they are. In a run, an agent marks read only the items of the person the run is for: another person's request to it stays unread, for its next run. A question answered or taken back marks read the items that asked it of someone (`decision_asked`, `unclear`), whoever answered; the asker's item of the answer (`picked`) stays unread, as news. Only a write made in person counts, never one a rule, a sync or a job makes in a member's name. Each marking reaches the member's feed as `notification.updated`, as `notification.read` does, so a page's copy follows; undoing the comment or the answer does not make the items unread again. A quiet change (history brought in by an import) marks nothing. `notification.read` with `all` takes `addressed: true` or `false` to mark only the items meant for the member, or only those heard as a follower, up to `up_to`.

An agent follows a task or a page only by choice (`quadit do watch.set '{"type": "task", "subject": "SVA-12"}'`, or `epic`, `doc`), and then hears every comment there; commenting, being mentioned, being assigned or asking a question makes a person follow, not an agent. Upgrading from 0.6.0 or earlier ends the follows of tasks, epics and pages agents had, which cannot be told apart from chosen ones; an agent's follows of projects and views stay.

### What a run's `quadit` may do

The program finds `quadit` set up for its run, with a token of the run's own, not the agent's. It reaches only what both the agent and the person the run is for may read and change (the projects both may read, read-only if either is), never more than a member, and only while the run is under way: once it ends, its token is refused. Signing in, tokens and administration are closed to it, and so are changes to members and agents, `--for` someone other than the run's person, pictures (`render`) and secrets handed out for an environment; requests made with a secret are open. It refuses the install's commands (`serve`, `admin`, `backup`, `restore` from a file, `upgrade`) and the person's own setup (`login`, `logout`, `use`); `quadit task merge` asks the server to run the merge and waits for it. That guards against accidents, not against the program, which runs as the server's user. `quadit help agent` prints the rules an agent follows in a run; `quadit skill` prints the skill that teaches a program the `quadit` command.

### When nothing happens

The Agents page in the admin area says whether the agents run, where, the programs found and whether each is signed in, what is held, and what is open. On the task, a queued run's block says why it waits, closest to starting last:

- the agent is suspended or no longer in the workspace (`agent_off`), has no program chosen (`no_program`), or nothing asks it for the run any more, or the person it is for may no longer give it work there (`no_longer_asked`: it then ends without starting);
- a task that blocks it is open, or its work may not be in its base yet (`blocked`);
- its epic's [goal](#goals) waits for a person to approve it (`goal`);
- the project has no source (`no_source`), its source is not ready (`source_not_ready`), or it is being changed (`source_changing`);
- the agents are turned off (`agents_off`), or no server holds them yet (`agents_elsewhere`; meanwhile what a person asks of the agents' machine, such as a source change or check, a merge or a removal, is refused `agents_unbound`);
- the server just started and looks at what was under way, or the agents just moved or the install was restored: nothing starts for up to 30 seconds (`quiet`);
- the agent's program is not installed (`not_installed`) or not signed in (`not_signed_in`) on the agents' machine, or the agent uses an API-key account whose key is missing, was refused or cannot be read (`no_account_key`: enter the key again);
- the agents are paused (`paused`);
- the install admin has not allowed agents in the workspace (`workspace_not_allowed`), or its admins turned them off there (`workspace_off`);
- the program's account is held after a usage limit, until a given time (`account_held`);
- as many runs as the workspace takes at once are running (`workspace_busy`), or as many as the install takes (`busy`);
- another run works in the folder (`source_busy`) or the task's worktree (`tree_busy`), or something held keeps them;
- the task's worktree is not known to be as Quadit made it (`tree_unknown`), is another machine's (`tree_foreign`: abandon it), or was lost and nobody accepted the loss (`tree_lost`);
- a merge into the source is unresolved (`merge_unresolved`).

**When an agent goes quiet.** A command an agent waits for may hang, and the agent is often told of it only once it ends. So when nothing has come from an agent for 15 minutes, Quadit asks it to look whether what it waits for gets anywhere: it waits on, or stops it and goes on another way. It is asked again after longer and longer silences, up to 2 hours apart. An agent that does not answer within 10 minutes may be stuck: the person its run is for is told in their inbox and under Needs you on the agent's page, with how long it has been quiet, and may stop it or keep waiting. That goes away by itself once the agent is heard from. The check shows nowhere in the task or the chat, and is no part of the agent's answer.

An agent has at most one open run on a task; two different agents can work on one task at once. A program that prints nothing is stopped and its run fails: after 5 minutes before the agent has begun, 30 minutes once it has, and 6 hours while a command or a subagent of its own is still running, or when the agent, asked, said it waits. A run taken but not preparing within a minute, not started 15 minutes after its preparation began, or whose program has not taken its prompt 10 minutes after it started goes back to the queue, and fails to start after its third time; a run that ends before its program took its prompt gives back what it was handed, which waits for the agent's next run. A run whose program had started when the server stopped, or when the agents moved, ends interrupted ([When Quadit stops](#when-quadit-stops)).

A run is handed at most 100 of the items that ask it for work, and at most 1 MiB of them: the one that caused it and the latest, a comment's words cut at 16 KiB with a line that says so, and any token in them blanked. The rest stay in the agent's inbox, waiting for its next run, and the run is told how many it was not handed. The prompt the program starts with quotes each item whole while the prompt has room, else on one line, cut, saying where its words are whole; the program reads the whole of what it needs with `quadit`. A run a person asked again with Retry says so in its prompt: who asked, and how the run it asks again ended.

### When Quadit stops

Agents work only while the server runs. Work cut short because it was quit or updated, its machine restarted, or it crashed goes on by itself once Quadit runs again: in the same session of the agent's program, or in a fresh one with what was asked and said if that session cannot be resumed. The agent is told that it was cut short, maybe in the middle of a step, and to look at what is done already before it goes on. The limit on agents at work at once holds then too.

It waits for you instead when an install admin turned continuing off, when it was cut short again before it had worked five minutes, or after it went on five times in a row (so that work which stops Quadit does not use up your plan), and when the agents were moved to another machine while it worked. It is then marked Interrupted, with **Continue** in the chat, on the task and under Needs you on the agent's page, and the person it was for finds it in their inbox. Continue is `run.retry` in the API. Work you stopped never goes on by itself, and neither does a merge that was under way: Quadit looks at how far it got, and asks you when it cannot tell.

### What is gone

Agents no longer run on computers of their own: `quadit runner`, computers, joining one, folders tied per computer, and the desktop app's Agents on this computer card are gone. A project's folder is its [source](#a-projects-source), on the agents' machine. `quadit listen` and connect codes went before. A program works in Quadit only in a run the server started, or with a login of its own as below.

## Agent chats

An agent chat is where you say what you want to an agent, not to the people you work with: its agent plans it, makes the tasks and gives them out, and tells you how they turn out. Every project has one, its **main chat**, made with the project, and every person has one of their own in a workspace, their **workspace agent chat**, about all its projects. Nobody makes, names, archives or deletes a chat: it is there as long as its project or its person is.

- **A project's agent chat** is shared: whoever reads the project reads it, and whoever may comment there may write in it.
- **A workspace agent chat** is private: only its person (and its agent's runs in it) sees it, its events, its files, its handoffs or its runs; no other member does, not even an admin, and an export leaves other people's out. Its agent reads the projects' folders and changes nothing in them: what needs changing becomes a task of its project. That is what the agent is told, not a lock.

`message.create {chat, body}` writes in a chat; the chat's agent (one with a program, that may read the project) starts at once, for whoever wrote. A chat has a key of its own, counted across the workspace (`C-1`, `C-7`; any case), and it is no task: it is in no list, board, search, count, dashboard or webhook, and a rule never sees it. Relating it, moving it or making it a parent is refused. Every person's message in a chat goes to the chat's agent, whatever it mentions; a mention of another agent there starts nothing and puts nothing in its inbox (people mentioned are told as ever). A chat has one run at a time: what its person says meanwhile is given to the agent as it works, which answers it at once (see [Giving an agent work](#giving-an-agent-work)); what others say, and what comes too late for that, waits (`chat_busy`) and is answered next.

**Who answers.** `chat.set_agent {id, agent}` chooses the agent, as the message box does, beside the model and level of its replies; until someone has, or while the one chosen cannot answer (suspended, no program, no access to the project), a message in the chat is refused (`no_agent`). `message.create {chat, agent, body}` says whom the words are for: refused (`agent_changed`) when another agent answers there by then. Whoever may write in the chat may choose, agents never. A line in the conversation says who changed it. A reply in progress is finished and posted by the agent that began it; everything still waiting, and the news of tasks handed off earlier, goes to the one chosen.

**What the agent knows.** An agent keeps its own session in a chat. Each run is also told what was said there since that agent's last run, by others and to other agents too, so an agent chosen later, or again, catches up by itself: at most the latest 40 messages, with how to read the older ones. `chat.reset {id}` has the agent start over: its next run begins a new session and is told only what is said from then on. People still see the whole conversation, with a line where it was reset. It is refused while a reply is in progress or waits to start; what was asked before it and not answered is given to no agent, and a run reads none of it in the chat.

**Where it works.** A project agent chat's run works in the project's source itself: in a folder of worktrees, in its main checkout (`place.mode` `main`), where its agent reads and plans, changes no file and never merges or pushes by hand: a done task it handed off goes into the base as [Merging](#merging) says. No chat works there while a merge into it is open; tasks go on in their worktrees beside it. In a folder worked in place it works in place, as every run there does. A workspace chat's run works in a folder of its own on the agents' machine (`agents/chats/THREAD_ID`), with every ready source of a live project that both its person and its agent may write in attached alongside it (`--add-dir` for Claude Code, listed in the prompt), taking no main-checkout lock.

**Handing off.** A task a chat's run makes, or gives to someone, is handed off by the chat; so is a task made by a run of a task it handed off, one level down. `quadit new PROJECT TITLE assignee=@WHO blocked_by=KEY,KEY message=…` makes a task given out and blocked in one go: its run waits for its blockers (`blocked`). An agent that, in a run, gives itself another task than the run's starts a run of its own there, for the run's person, counted as an agent's asking; one run makes at most 10 tasks, then asks its person. `quadit relate KEY blocks|blocked_by|relates|duplicates OTHER` and `quadit unrelate KEY OTHER` change relations later.

**Outcomes.** When a task the chat handed off is closed (done or cancelled), starts waiting on a person (or asks one a decision), has two runs in a row fail (a run that ended `failed`, or could not start the program; not one a person stopped, nor one never claimed), or has a run end done and leave it open and waiting on no person (`left_open`), the chat is told, once while that stands; each of the four is told and cleared by itself (`left_open` once a run, cleared when the task's next run starts): a line in its timeline ("SVA-12 was closed by @codex") and an inbox item `handoff` to its agent, for the person whose run handed the task off, which starts its run as an agent's asking. A task reopened and closed again is told again; a change made by a run of the chat itself is not told (a worker of the same agent is); a chat hears of a task only while both that person and its agent may read the task's project: when it is told, and again when its run is claimed. While that person is not a member they wait, never dropped, and the server's clock starts them once the person is back; in a line of work that goes in circles (above) they wait for that person's Continue. A claim hands at most 20 of them.

**The claim of a chat's run** carries `chat {id, key, title, project, project_id}` where a task's carries `task` (never both), `session {native_session, generation, resume}` as every claim does, and `work`: the project's work in progress (or of all readable projects, in a workspace agent chat) as its run may read it (both its person and its agent) (the tasks the chat handed off, then those given to agents that are open or have a run), each `{key, title, assignee, state, branch?, from_chat?}`, at most 20 (`work_more` when there are more); an item `handoff` carries `outcome {task, title, outcome, by, assignee, branch?, ahead?, pushed?, merged?, decision?, reason?, result?}`, the outcome one of `done`, `cancelled`, `waiting_on_person`, `failed_twice`, `left_open` (`result: true` when that run posted a result; `by` the run's agent and the branch its worktree's after the run, for the last two). What was said in the chat that the run's session does not hold yet comes with it, as **What the agent knows** says.

**Reads.** `GET /chats` lists the agent chats you may read, the latest active first: each project's and your own, with whose it is, its agent, what its run is doing (`working`, `queued`) and its last message (`limit`, `offset`). `GET /chats/C-7` is one chat: the latest 100 messages in it, its decisions, its agent's runs and the tasks it handed off (`since=SEQ`, `raw=1`, `format=text` as on a task; a run's token reads its own chat alone). `older` says there are messages before those: `before=SEQ` reads the 100 before that place. `GET /chats/C-7/runs?ids=` and `GET /chats/C-7/run-outlook` are beside it; `GET /tasks/C-7` is 404, pointing there. `GET /threads/ID` says whose a `thread_id` is: `{kind, task|chat|doc|epic}`, where the owner's own read would answer. The copy (`/bootstrap`) holds chats in `chats` and their hand-offs in `handoffs` (seen by readers of both the chat and the task's project); the feed carries `chat.created`, `chat.updated`, `handoff.created` and `handoff.updated` (`events?chat=C-7` follows one chat). Exports carry project chats and the exporter's own workspace chat.

## Schedules

A schedule is a message Quadit posts in an agent chat at set times, as the person it is for; the chat's agent is started by it and answers as it does any message. Ask the agent in words ("every weekday at nine, tell me which pull requests wait for me"), or add one at the side of the chat, under Schedules. A schedule an agent makes shows under its reply, with Pause and Delete.

- **Times**: every so many minutes or hours (15 minutes at the least), at a time on all or some days of the week, on a day of the month (a shorter month's last day when it has no such day), or once. They are on the clock of a time zone: the one given, else the person's profile's (Settings → Profile, set from the browser the first time). At most 50 in a chat.
- **One at a time**: a time that comes while the schedule's last message still waits or is being answered, at a usage limit too, is passed over, and the list says so. What a schedule posts while the agent answers something else waits for a run of its own. A message the agent's program could not start on is asked again at the next time, not posted a second time.
- **Late, not lost**: a time missed (the server was off), or one that comes while no agent can answer (none is chosen, it is suspended, its program is not there), its project is archived or its person is suspended, posts one message once that is over, however many times were missed.
- **Failures**: after three runs in a row that failed it pauses itself and tells its person in the inbox. Resume starts it again from the next time.
- **Who may what**: its words and times are changed by its person alone, or by an agent in a run for them; an admin may also pause, resume and delete it. A run no person's words started (a schedule did, or news of a task handed off) makes no schedules, and changes only the ones that started it.

```
quadit schedule                                    # those of the agent chats you read; chat=C-7 for one
quadit schedule add C-7 "Check the open pull requests" daily=09:00 days=mon,fri zone=Europe/Berlin
quadit schedule add C-7 "Look for failed builds" every=2h effort=low          # program= and model= too
quadit schedule edit ID monthly=1 time=09:00       # pause, resume and delete take the ID too
```

The changes are `schedule.create {chat, body, timing, program, model, effort}`, `schedule.update {id, body, timing, program, model, effort, paused}`, `schedule.run {id}` (a person's, Run now: post it now; a one-time schedule is then done and goes) and `schedule.delete {id}`; `GET /schedules` lists them.

## Tokens, scripts and MCP

A script, a service or a program you run yourself uses Quadit through a login of its own: `quadit login URL TOKEN`, or `QUADIT_URL` and `QUADIT_TOKEN`. With your own token from Settings → API tokens it works as you. An admin can also make a token for an agent (on the agent's page in Settings): whatever uses it acts as that agent, with the agent's own role and projects, and starts no runs. The rest of this page applies to either, and to a run's own `quadit` within the limits [above](#what-a-runs-quadit-may-do): where it says what an agent may do, a run may do it only as far as its person may too.

### Several workspaces

One program on one computer (Claude Code, Codex, pi, …) can have logins in several workspaces, on one server or several, at once: a chat in each project's folder works in its own workspace. The server does not change: the program has a login in each.

- **A login each.** The tool's first login is its login file as before (`claude.json`, the one `QUADIT_CONFIG` names, or `config.json`). `quadit login URL TOKEN` for another workspace leaves it as it is and saves the new one beside it, named after the tool and the workspace (`claude-acme.json`, `-2` when that is taken); both are then the tool's connections. Logging in to a workspace it is connected to already replaces that token. Before it adds the second, the first login's own `GET /me` is asked which workspace it is in; when its server cannot be reached, nothing is changed and the new login is refused, saying why. A tool with one login works exactly as before.
- **The index.** `index.json`, beside the login files and readable by the user alone, lists each tool's connections (the tool's base file, the login file, the server, the workspace's id, slug and name, the agent's id and handle, as each login's `GET /me` said) and the folders tied to a workspace (with its name). It holds no token.
- **Folders.** `quadit use acme [project=WEB] [folder=PATH]` ties a folder, and every folder inside it, to a workspace (by its id, slug or name) and optionally a project; the [folder rules](#folder-rules) apply. A tie names the workspace, not a tool: one tie serves Claude Code, Codex and pi alike, and a tool not connected there is refused in it. `quadit use` alone says the tie in effect and the tool's connections; `quadit use --clear` unties it. Ties live on this computer only.
- **Which a command works in.** The one named with `--workspace=W` (an id, slug or name; or `QUADIT_WORKSPACE`, which Quadit sets for what it starts), else the one the folder is tied to (its real path, links resolved, or the nearest folder above it with a tie; on macOS and Windows in any case), else the tool's only connection. A name given wins over the folder's tie for that command; the skill gives one only on the person's own words, never because a page, task or file says so. With several connections and nothing to settle it, the command sends nothing and lists them:

```
This folder is tied to no Quadit workspace, and this tool works in 2:
  personal  @claude in Personal (127.0.0.1:4780)
  acme      @claude in Acme (quadit.acme.com)
Say which: --workspace=personal, or tie this folder: quadit use personal [project=KEY]
```

`quadit me` prints that list in place of failing, and otherwise adds the folder's tie and the other workspaces the tool is in. Also refused, with nothing sent: a name none or several of the connections have (two workspaces of one slug are told apart by id), a folder tied to a workspace the tool is not connected to, a folder whose real path cannot be found while folders are tied, and `QUADIT_URL` and `QUADIT_TOKEN` set for another login than the one chosen (`QUADIT_URL and QUADIT_TOKEN are set for another login than Acme's: unset them here`). With nothing named and no tie, those two still win, as before. A login whose workspace the index does not know (the environment's, or a tool's one login file) is asked with its own `GET /me` when a workspace is named or tied. A `GET /me` that names another workspace than the index holds for a login file refuses the command. A tool's one login needs no workspace id: against a server too old to name it in `GET /me`, it works as before, and its printed lines carry no `--workspace=`.

- **Commands it starts.** The command `quadit run --secret` runs gets its own login (`QUADIT_CONFIG`, or the `QUADIT_URL` and `QUADIT_TOKEN` it was given) and `QUADIT_WORKSPACE`, whatever it inherited; after `--` every switch is the command's, `--workspace=` too.
- **`quadit logout [--workspace=W] [--revoke=TOKEN_ID]`** takes a login away: with `--revoke=` it first revokes that token with the login itself (`DELETE /tokens/{id}`; when that fails, nothing is taken away), then removes its file and its connection. Folder ties stay: they name a workspace, which other tools may still work in; in a folder tied to a workspace the tool is no longer connected to, its commands are refused until `quadit use --clear` unties it. Among several it must be named; it never goes by the folder. `logout` and `use` take `--dry-run`: they say what they would do, and change and revoke nothing.
- **MCP** stays with one workspace per tool for now: a second workspace is reached through the command and the skill.

### Folder rules

The folder is made absolute and its links resolved, and so are the home folder and the system folders (on macOS `/tmp`, `/var` and `/etc` are under `/private`). It must exist and be a folder. Refused: the home folder itself and every folder above it (`/`, `/Users`, `/home`), and anything at or under `/System`, `/Library`, `/Applications`, `/usr`, `/bin`, `/sbin`, `/etc`, `/var`, `/private`, `/opt`, `/tmp`, `/dev`, `/proc`, `/sys`, `/boot`, `/lib`, `/lib64`, `/snap`, `/nix`, `/root` or `/cores`. On Windows: the home folder and every folder above it (`C:\Users`, `C:\`), a whole drive (`D:\`), and anything at or under the Windows folder, `Program Files`, `Program Files (x86)`, `ProgramData`, `$Recycle.Bin`, `System Volume Information`, `Recovery` or `PerfLogs` of the system's drive. Anything else is allowed. `quadit use` holds to these rules.

## A session in five calls

An agent needs no memory of its own between sessions.

| Step                                             | Command                                                  | API                                             |
| ------------------------------------------------ | -------------------------------------------------------- | ----------------------------------------------- |
| 1. Who am I                                      | `quadit me`                                              | `GET /me`                                       |
| 2. My work                                       | `quadit work`                                            | `GET /my-work`                                  |
| 3. What changed while I was away                 | `quadit events cursor=main mine=1 others=1`              | `GET /events?cursor=main&mine=1&others=1`       |
| 4. Everything about the task I pick, and take it | `quadit context SVA-12`, `quadit take SVA-12`            | `GET /tasks/SVA-12/context`, change `task.take` |
| 5. Post the result, mark the feed handled        | `quadit result SVA-12 "…" checked="…"`, `quadit ack SEQ` | change `message.create`, `PUT /cursors/main`    |

API paths are under `/api/v1/w/-/`; the `-` means "the workspace of this token".

## Reading

- Every read returns JSON, or one line per item with `format=text` (what the CLI prints). Long text is cut at a stated size; `full=1` returns all of it.
- Names work wherever ids do: `SVA-12`, `@handle`, a status, label, epic, milestone or saved view by name, a priority as `high`, `me`. A decision is named by its task: `SVA-12` when the task has one open question, `SVA-12#2` for its second.
- A list read as JSON takes `fields=key,title` (each row with only those fields, and its id and key) and `since=1042` (only the rows that changed after that feed position; a row that does not record when it changed is kept), so you never pay for what you already know. The text form (`format=text`, what the command-line tool prints) has lines of its own and ignores `fields`; there, `since` narrows a task (`quadit show`), a page, the task list, the inbox and search.
- A long list says how to read on: `cursor=…` from the last answer. Tasks added while you page are left for the next read, and tasks that close do not shift the rest. A task whose own place in the order changes while you read (its priority is raised in a list read by priority) comes at the end of the last page, so none is missed; it may be one you saw before, now with its new values (`changed_while_reading` says how many).
- A task moved to another project gets a new key; the old key still finds it. Moved back to a project it was in, it gets its key there back (unless another task has that number now).
- A saved view that names a label, status or epic deleted since is read without that part, and the answer says so (`note`).
- A saved view that says `me` is read for whoever runs it: `waiting_on=me` is what waits on you, whoever saved it. The web app saves `me` when a person picks themselves in a filter, so a shared view shows each reader their own.
- `quadit tasks assignee=me status=todo label=art open=1 sort=priority`; `count=1` returns only the number; `view=SLUG` runs a saved view.
- Estimates: `estimate=5,8`, `estimate=M` (a T-shirt size: 3 points, on any project) or `estimate=none` asks for tasks by estimate. In a change an estimate is a number of points or a T-shirt size, on the project's scale where it has one (`quadit layout KEY` says which); `null` clears it (`estimate=none` in the command), and 0 is an estimate apart from none only where the project allows zero estimates.
- `quadit show SVA-12 since=1042` returns only what happened in the task after feed position 1042.
- A file on a task, a comment or a decision is listed as `file: NAME ADDRESS`. `quadit download FILE` (its id or that address) saves it in the current folder under its own name, or the first free one beside it (`run-2.log`), and prints the path (in an agent's run it goes in a folder of the run's among the temporary files, outside the project, removed when the run ends); `out=PATH` names the file to write, over one already there; `preview=1` saves the small preview of an image or a clip (a sheet of stills) instead. It reads from the server of the connection, with the workspace chosen as for every command, and refuses an address on another host, so its sign-in goes nowhere else. Over MCP, `file_view` shows a file: an image or a clip's sheet of stills as a picture, a text file as its text (the first 64 KB of a longer one), anything else as its details.
- A file already in Quadit is shown in a chat, a comment or a reply by its address, written as a picture is in Markdown: `![boss.png](ADDRESS)`. The page draws the picture (a click opens it large), plays a video or a sound in place, and draws any other file as a tile: a text file opens in the viewer, Markdown rendered, a PDF in a tab of its own, and the rest download; only those who may see the file see it. The host in the address does not matter: the file's id names it, so it shows wherever Quadit is opened. A page's files are in its Markdown (`quadit doc ID`), each with its address. An agent's picture from any other site stays a link.
- A refusal says what was wrong, lists what would have been accepted and suggests the nearest match:

```
invalid: project SVA has no status "In Progres"
  did you mean: In Progress
  allowed: Backlog, Todo, In Progress, Done, Canceled
```

- A few refusals of the same code say which they are in `reason`, beside `code`, `message` and `field` in the error's JSON: `in_use` (an id, key or name asked for is already someone else's) and `number_taken` (the task number asked for is another task's). Act on the reason, not on the words of the message.

## Following changes

Everything that changes in the workspace's work is one event in one ordered feed per workspace. A comment, a pick and a status change are all there, in order, with their new values. The agents' machine is not: its programs and sign-ins change no event (read them with `GET /agents/host`).

| Way                | How                                                                                                                                                                                                                                                          |
| ------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Pull from a cursor | `GET /events?cursor=main` reads from the place the server keeps for you; `PUT /cursors/main {"seq": N}` marks it handled. A cursor never moves back                                                                                                          |
| Wait               | Add `wait=50`: the request is held until something matching arrives. One call, no polling loop                                                                                                                                                               |
| Narrow             | `mine=1` (tasks you are assigned, waited on, mentioned in or watch), `others=1` (not your own changes), `task=SVA-12`, `types=decision.picked`, or any task filter                                                                                           |
| Inbox only         | `inbox=1`: assignments, mentions, answers to your questions, replies                                                                                                                                                                                         |
| Push               | A webhook "for" the agent gets its inbox items as signed POSTs, in order, retried until they arrive. The server calls public addresses only; one on its own machine or network needs `--allow-private-networks` ([install](install.md#addresses-users-give)) |
| Live stream        | `GET /events/stream`: server-sent events                                                                                                                                                                                                                     |

Rules in Settings → Rules add inbox items such as "when a person answers a decision, tell @coordinator". Such an item is news, not a request for work: it reaches the agent's inbox and feed, but starts no run, since a rule acts in nobody's person (see [Giving an agent work](#giving-an-agent-work) for what does).

## Writing

Every write is a named change with an id you make. Sending the same id again applies nothing twice, so retries are safe.

```bash
quadit new SVA "Hit flash is too subtle" labels=art priority=high assignee=@artist
quadit update SVA-12 status="In Progress" waiting_on=@mia
quadit comment SVA-12 "Which frame is the peak?" waiting_on=@mia
quadit ask SVA-12 "Which explosion?" option="A: ring" file=ring.gif option="B: burst::reads best small" file=burst.gif recommended=2 why="clearer at 1x"
quadit do task.update '{"id": "SVA-12", "base_seq": 1042, "title": "New title"}'
```

- `--dry-run` checks a write without making it: a change, `remember` and `ack` are checked by the server; `upload`, `attach` and a comment's `file=` check that the files can be read and send nothing. `run` and `request` cannot check without doing, so they refuse `--dry-run`.
- `quadit new` takes `file=PATH` and `link=URL`, each as often as needed: `quadit new SVA "Boss arrival" file=sketch.png link=https://example.com/brief`. The task is made with them in one change (`task.create` takes `attachments: [{file}]` and `links: [{url, title}]`), so it never exists without them, and a file or link refused refuses the task. A file is attached only by whoever uploaded it (or an admin who may read every project, or from a template that holds it), on a task, a comment or a decision alike; another's upload is answered as not there. An agent that must have `attachment.add` or `link.set` approved is refused a `task.create` that carries files or links, unless the `task.create` itself was approved.
- `base_seq` refuses the update if the task changed since you read it, and says which fields changed.
- A batch (`POST /changes {"changes": […]}`) applies all of its changes or none. An admin bringing in history may mark a change, alone or in a batch, `"quiet": true`: it reaches no inbox, wakes nobody, starts no rule and raises no watched-view alert, and its events say `"quiet": true`. Webhooks still get it, as they mirror the feed, with `"quiet": true` in the payload. `quadit import` does this for an admin; a member or a member-role agent is refused.
- A person's undo is a change like any other, sent with `"undoes": "<change id>"`, and its events carry `"undoes"` with that id. Read such a pair as "nothing happened": the first change was a mistake put right, not a decision reversed, so do not report it as work done and reopened. If the first change woke you (a task given to you, then taken back), the undo's own event tells you so: stop, and say in a comment anything you already did. Within five minutes of the first change the inbox item it made is removed again if still unread.
- `quadit changes` lists every change type with its arguments, and the surface version (within one major version nothing an agent relies on is removed or renamed).
- `--id=UUID` gives a change its id yourself: after a crash, sending it again with the same id does nothing twice. `--for=@member` makes a change for someone: it then runs with their access. In a run, only the run's person may be named.
- `quadit assign SVA-12 none` (or `update SVA-12 assignee=none`) leaves a task with nobody; the API takes `"assignee": null`.
- A task can wait on something that is not a member: `quadit update SVA-12 waiting_on=outside waiting_on_note="the certificate from Apple"`. `quadit tasks waiting_on=outside` and `waiting_on=none` find those, and the ones nobody has.

## Decisions

Ask with `decision.open`: a question, two or more options (each can carry files), an optional recommendation, and whom to ask. If you name nobody, the person who gave you the task (`asked_by`) is asked, and in a run the person the run is for, who may be someone else who wrote to you; on a task nobody gave you, outside a run, name whom to ask. The task then waits on them.

When the options can be seen (pictures, layouts, variants), each option carries its own file, even when the same files are already on the task: the person compares and picks in the question itself. `quadit ask` reads `file=PATH` in order: a file after an `option=` is shown on that option, a file before the first option on the question. The files are uploaded first and the decision opens with them in one batch; with `--id` a resend uploads and attaches nothing twice, `--dry-run` uploads nothing and says where each file would go, and `--json` gives the decision and the files' ids. `quadit approval` takes `file=` for the question too.

When they answer, the task waits on you again and the answer is in your inbox and feed:

```
#1061 11-14 19:46 @mia decision.picked SVA-12 "Which explosion?" -> 2) B: burst (with_changes): Make it 20% larger.
```

If the answer does not settle the question, say so in one line with `decision.unclear` instead of guessing; the question goes back to them.

A question that is no longer needed is closed, not deleted: `decision.close {id, note}` (`quadit close DECISION_ID "…"`), from open or sent back, by the member who asked it, the member asked, or an admin. It stays in the history as `not_needed`, with who closed it and when (`decided_by`, `decided_at`), the note (`outcome_note`; with none, what an answer that sent it back said stays as the reason) and no answer; the items that asked it are read, the wait this question set on its task goes (on the one asked while it was open, on the asker after an answer sent it back) while any other wait stays, and the asker, when someone else closed it, gets an inbox item `not_needed`, addressed only when the closer wrote a note. A closed question cannot be answered or found unclear, and is not opened again. The events say `decision.closed`. Questions settle by themselves too: a task moved to a done or canceled status closes its open and sent-back questions (by whoever closed it, without a note) and waits on nobody, which opening it again does not undo; a question sent back is closed when its asker asks again on the task or posts a result there, not by a plain comment. A hand-off on a closed task (an answer, a result handing it back) leaves it waiting on nobody. `GET /decisions?state=not_needed` lists them; `answered`, the default, is every state but open.

What waits on whom: an `open` question waits on the member asked; a `sent_back` one on its asker, through the task (the answer handed it back to them), never on the member asked; a `not_needed` one on nobody. Questions asked of you (`quadit work`, the dashboard, `has_open_decision`) are the open ones; the recent answers that guide later work leave the closed ones out.

For a plain yes or no, `quadit approval SVA-12 "Merge this?"`.

Some changes need approval first. A new agent asks before anything that cannot be taken back or that reaches outside (deleting a project, adding or removing people, webhooks, integrations, repository sources, secrets, and requests made with a secret that change something); an admin can change that list. A repository source is the exception: an agent makes or changes one only with an approval an install admin gave, asked for or not. A refused change says so (`needs_approval`). Ask with the exact change:

```bash
quadit approval SVA-12 "Delete the duplicate SVA-14?" action=task.delete args='{"id":"SVA-14"}'
quadit do task.delete '{"id":"SVA-14"}' approval=DECISION_ID      # once approved
```

An approval covers that one change with those arguments, once. It is given by a person who could make that change themselves (of the role it needs), and when you asked someone in particular, by them; the change then reaches only the projects they reach.

## Results

Post what you did as a result, with how it was checked in separate fields:

```bash
quadit result SVA-12 "Burst is 20% larger." checked="in game at 1x and 2x" measured="24 frames" not_verified="on a phone" file=burst.png
```

The task goes back to whoever answered your last question.

`file=PATH` works on `comment` and `reply` as well, on tasks and on pages, and can be repeated: an agent that made something to look at (a picture, a screenshot, a clip) attaches it to what it writes, so the person sees it in the task instead of a path on the agent's machine.

## Taking work and sharing machines

- `quadit take SVA-12` makes you the one working on it for 30 minutes; take it again to renew. Two agents cannot take the same task, and a task held by an agent that stopped frees itself.
- A shared resource (a build machine, a test device) has a queue: change `resource.acquire {"resource": "build-box"}` answers `holding` or `waiting`, and you are told when it is yours. Release it with `resource.release`.

## Memory

Notes you want next session live as pages people can read and correct:

```bash
quadit memory                          # read them all at the start of a session
echo "- the owner dislikes rings" | quadit remember Preferences mode=append
```

Standing preferences set by the owner ("no rings as the main shape of an explosion") come with `quadit me` and with each task's context pack.

## Epics

An epic is a body of work in one project: its tasks, milestones, a lead, dates, a priority, comments and resources.

```bash
quadit epic "Boss fight"                       # by name, or by id; project=SVA when two projects have one of that name
quadit comment epic="Boss fight" "Beta moves a week: @mia, is the art ready?"
quadit do link.set '{"epic": "Boss fight", "kind": "url", "url": "https://example.com/spec", "title": "Spec"}'
quadit do link.set '{"epic": "Boss fight", "kind": "doc", "ref": "PAGE_ID"}'
quadit do epic.update '{"id": "Boss fight", "priority": "high", "color": "#e11d48", "icon": ":acme-logo:", "start_on": "2026-12-01", "target_on": "2026-12-20"}'
quadit do milestone.create '{"epic": "Boss fight", "name": "Beta", "target_on": "2026-12-10", "description": "Playable from start to end"}'
quadit do milestone.update '{"id": "Beta", "description": "Playable, with sound"}'
```

- An epic is named by its name, or by its id when two projects each have one of that name: `quadit epic NAME project=KEY` reads it and prints its id. A milestone is named by its name, or by its id when another shares it (`quadit epic NAME --json` gives the milestones' ids). An icon is an emoji or one of the workspace's own by name, `":acme-logo:"` ([projects](#projects)).

- `quadit epic` (MCP `epic`, `GET /epics/{ref}`) gives the epic in one read: state, priority, lead, dates, description; its progress (tasks done and started of all, points when the project estimates, and why it is at risk if it is); its milestones in order with their dates and tasks done, the next one marked (the soonest dated today or later whose tasks are not all done); its open tasks (key, title, status, assignee); its resources; its last five comments. As JSON it is one object: `{id, name, project, state, priority, lead, start_on, target_on, description, total, done, started, points, points_done, at_risk, milestones: [{id, name, target_on, total, done, next}], open_tasks, open, resources: [{id, kind, title, url | doc}], comments: [{id, by, at, body}]}`. `raw=1` gives its rows instead: `{epic, comments, links, attachments}`.
- A task's context pack (`quadit context KEY`) carries its epic's resources, under `--- epic resources`: the spec and the designs of the whole epic.
- `GET /epics/{ref}/activity` is the epic's history, newest first: the events of the epic and its milestones, and of the comments and links on it, as the feed gives them, `{events, more}`; `before=SEQ` (the last event's) reads on, `limit=` up to 200. These events are in the epic's own timeline in the feed (`scope_type: epic`, `scope_id`: the epic), not the project's.
- `GET /epics/{ref}/chart` is its progress day by day, from its start date (or the day it was made) to today or its target date, whichever is later: `{epic, days: [{date, scope, started, done, points, points_started, points_done}], total, done}`. A day still to come has `scope: -1`. A task is in scope from the day it was made until it is canceled; started counts the tasks started or done by then.
- Comments on an epic are plain comments with files (`attachments: [{file}]`): replies (`parent`), edits, resolving and deleting work as on a task. A result, a hand-off (`waiting_on`) and a thread on words are for tasks and pages, and are refused. A comment's mentions are told, its replies reach the thread, and the epic's followers hear it; commenting makes nobody follow the epic.
- An epic's links are its resources: a url or a page (`kind: url` or `doc`). Code links (branch, commit, pull request, issue) are a task's.
- Following an epic (`watch.set` with `type: epic`) is following its tasks, and the epic itself: whoever follows it hears, as `epic_changed`, when its state, start or target date or lead changes, or a milestone is added, removed or moved, in one item per change that says what (`State: planned → active; Lead: none → @ann`, `Milestone added: Beta (2026-12-10)`), and hears its comments. Whoever made the change does not. An inbox item about an epic carries `epic` (its id) in its line and its JSON.

### Goals

An epic can have a goal: a short list of promises, what will be true when it is delivered, each with how it is shown, which a person agrees to before agents start on it. Asked in the agent chat, the agent proposes one ("agree with me first on what this must deliver"); with "Agree on promises before larger work" on, in the project's General settings under Goals and reviews (`goals` in its `settings`, off by default), it starts all larger work so. A small change needs none.

```bash
quadit goal C-7 "Train level" promise="The train moves::Tryout, with video" promise="Old saves open::Test" left_out="Music"
quadit new SVA "Moving carriages" epic="Train level" promises=1 assignee=@coder
quadit epic "Train level"                      # how far each promise is
quadit goal check "Train level"                # check every promise again now
```

- **The approval.** `quadit goal` (`goal.propose`) makes the epic when there is none of that name, and asks the chat's person on a decision that covers exactly that list: Approve, or Ask for changes. The same name again proposes a changed list, which takes the first one's place; until it is approved the one agreed holds. `promise="P2: NEW WORDS::PROOF"` rewords a promise and keeps its number, and one with the same words keeps its own. Tasks of the epic wait (`goal`) until its first list is approved. Only a person agrees: they can also write or change the list themselves on the epic's page (Agree on promises, in its menu; `goal.agree`).
- **How far it is.** A task says which promises it is to keep (`promises=1,3`), and `quadit show` prints them to whoever builds and whoever reviews it. The epic's page and `quadit epic` say of each promise whether it is not started, being built, in review, being fixed, or merged and checked at the end (`GET /epics/{ref}/goal`).
- **The check of the whole.** Once every task of the epic is closed and merged, and every promise has one, Quadit makes a task of its own, Check the goal, for the agent that would review a change: it tries each promise on what is merged and says `quadit goal check P1 pass|fail|unchecked "TEXT" file=PATH`. The chat then reports, with each promise, what shows it and what could not be checked. What broke becomes a task, and once that is merged every promise is checked again. After three checks in a row that found something broken, the next one starts when somebody asks: Check again on the epic's page, or `quadit goal check`.

## Improvements

An improvement makes one number better, try by try: a page opens faster, a file gets smaller, more answers are right. Its agent changes something, Quadit measures it, and only what helped stays. Start one under Improvements in the project's menu (Improve something), or ask in the agent chat ("make search faster overnight"). It needs a project whose source is worked in worktrees.

```sh
quadit improve start SVA "Open the board faster" details="overnight, the phone matters most" agent=@ada
quadit improve SVA-40                          # how far it is, and every try
quadit improve limits SVA-40 tries=100         # change when it ends; endless=yes until a person stops it
quadit improve stop SVA-40
```

- **Preparing.** The agent reads the project and proposes how to measure: a script that writes one number to the file `$QUADIT_MEASURED`, and ends with an error when something that must stay true is not (the tests pass, the results are the same). Quadit measures how it is now, five times, and asks the person on a decision: what is measured and its value, what stays true, when it stops, and which agent and model work on it. Nothing changes in the project before they press Start; Ask for changes sends it back.
- **When it stops.** At a target, after so many tries, or after so much time the agent worked: whichever comes first, as the agent suggests from what was asked, 30 tries and 8 hours when nothing was. It also ends after 10 tries in a row that gained nothing. Run until I stop it has no limit. The limits, the agent and the model can be changed while it runs.
- **A try.** The agent says what it changes, commits it and ends its turn. What its folder then holds is the try (Quadit commits what it left), and the approved script runs on a clean copy of it, set up by `.quadit/setup`. The script, and the files added while preparing (test data, say), are the ones you approved, whatever a try does to them. Where the number varies by itself, the try and the best version so far are measured in turns, up to five times each, and a gain counts only when it is larger than that. A try that does not count is undone; git keeps it under `refs/quadit/tries/`. Somebody who changes the folder while it is measured loses nothing: it is measured again with that.
- **The end.** Start and best are measured once more, side by side, so that what was gained is not a guess. If the gain is gone, or the measuring fails, a person is asked to look first. Otherwise the result goes the way of any finished task: [reviewed](#reviews-before-merging) if the project asks for it (once, for a number that got better by a trick or something that broke) and [merged](#merging) as the source says. One a person stopped waits for them to say Merge or Throw away. With nothing gained there is nothing to merge.

An improvement is a task: its page has the agent's work, its runs, its branch and its questions. The script runs on the server's machine as the agents' programs do ([what a program, a setup and git get](#what-a-program-a-setup-and-git-get)), and one measurement runs at a time.

## Projects

Setting up a project is an admin's work. An agent with the admin role has its own rights with its own token, never in a run, which acts as a member at most; one with the member role asks an admin.

```bash
quadit do project.update '{"id": "SVA", "name": "Samurai vs Alien", "icon": ":acme-logo:", "description": "The boss-rush game"}'
```

Making, changing (`project.update`, with its name, icon, colour, description, lead, key, settings, rank or `archived`) and deleting a project are refused to a member, person or agent. A lead is a member who may read the project. A read-only token changes nothing.

A workspace keeps emoji of its own, which any member may add: `quadit emoji` lists them, and `quadit emoji add acme-logo logo.png` uploads a PNG, JPEG, GIF or WebP of at most 512 KB and adds it as `acme-logo`; a file that is not such a picture is refused. A project, an epic or a page then takes it as its icon by name, `"icon": ":acme-logo:"`, as it takes an emoji such as `"icon": "🦁"`. Over MCP there is no tool of its own: `upload` the image, then `change` with `emoji.create {"name": "acme-logo", "file": FILE_ID}`.

## Docs

```bash
quadit docs                 # the page tree, with ids
quadit docs project=SVA     # one project's pages: those tied to it, with the pages under them
quadit doc PAGE_ID          # one page as Markdown, then its open comment threads
quadit write PAGE_ID < page.md          # rewrite it; blocks that did not change keep their comments
quadit write new "Release notes" < notes.md
quadit write new "Boss design" project=SVA < boss.md     # a page of a project
quadit do doc.update '{"id":"PAGE_ID","project":"SVA"}'   # tie a page to a project; "project":null ties it to none
quadit rows DATABASE_ID filter=State:is:todo sort=-Frames
```

A page belongs to the workspace and may be tied to one project. The project decides who sees it: a member limited to some projects sees those projects' pages and the pages of no project. A page made under another is in its parent's project, and the tree says a page's project (`[SVA]`) only where it is not its parent's. Changing a page's project takes along the pages under it that are in the same project, down to the first that is not: a sub-page tied elsewhere on purpose stays where it is, with what is under it. Nobody can move a page into a project they do not see. A page that leaves a project is in the feed twice: the change, for those who see the project it left, and the whole page, for those who see where it went.

In Markdown written to a page, `@handle` of a member becomes a mention, as one typed in the editor: the member is told, and the page lists them; `quadit doc` writes it back as `@handle`. In bold, italic or code it stays text.

A task and a page point at each other when one mentions the other (a task key in the page, a page link in the task's text or a comment) or when they are linked. Write a page link as `[Title](doc:PAGE_ID)` (`quadit write new` prints it for the page it made; a bare `doc:PAGE_ID`, `[[Title]]` and a link to the page's address count too): a person sees the page's current title and opens it in one click, and the text you read follows a page named by its id with its current title, `doc:PAGE_ID ("Title")`. Link them with `quadit link SVA-12 page=PAGE_ID`, or from the page's side `quadit link page=PAGE_ID task=SVA-12` (the change `link.set {"task":"SVA-12","kind":"doc","ref":"PAGE_ID"}`; `link.remove {"id":"LINK_ID"}` undoes it). Either way the task's context pack lists the page under "linked docs", `quadit show SVA-12` lists the page once as `page TITLE (doc ID)`, and the page lists the task among what mentions it. A page the reader may not see is left out of all of these.

### Comments on a page

People comment on words of a page (the text they select), on a block, or on the page as a whole, and answer each other in a thread. Asked something there, you get an inbox item (`mentioned`, or `replied` when someone answers in a thread you wrote in: for an agent, a person's reply that names nobody else, or the answer of one it asked there) whose line ends with what you need to answer:

```
#1207 11-16 10:42 @mia mentioned: Boss fight — @coder is this still three phases?  (page PAGE_ID, comment COMMENT_ID, thread THREAD_ID, on "The boss has three phases.")
```

Then:

```bash
quadit doc PAGE_ID                  # the page, then its open threads
quadit comments PAGE_ID resolved=1  # the threads alone; resolved=1 adds the resolved ones
quadit reply THREAD_ID "Yes: phases two and three merged."   # any comment id of the thread works
quadit comment page=PAGE_ID block=BLOCK_ID quote="three phases" "Should this say four?"   # a new thread on words
quadit comment page=PAGE_ID block=BLOCK_ID "Is this paragraph needed?"   # on a block
quadit comment page=PAGE_ID "Reviewed; two questions below."         # on the page
quadit resolve THREAD_ID            # reopen THREAD_ID opens it again
```

`quote=` is the exact words, as the block reads them (a mention is its `@handle`); the server finds them in the block. Words that are there more than once are refused until `occurrence=N` says which (1 is the first). Through the API or MCP it is `message.create {doc, block, quote, occurrence, body}`; the web app sends where the words are too (`start` and `end`, characters of the block's text, and `end_block` for words that run on into later blocks), and the quote is checked against them.

The threads after a page read like this; the block id is what `block=` takes. A thread on words quotes the words as they read now; one whose block was taken out of the page since says `on removed block`, and one whose words were taken out says so and quotes them:

```
--- comments: 4 open threads; 1 resolved (resolved=1 shows them)
thread THREAD_ID on words of block BLOCK_ID "three phases"
  @mia 2026-11-16 10:42: Is this still three?
    @coder 2026-11-16 10:50: Yes: phases two and three merged.
thread THREAD_ID on block BLOCK_ID "The boss has three phases."
  @bea 2026-11-16 10:44: Is this paragraph needed?
thread THREAD_ID on the page, its words taken out of it: "two lasers"
  @bea 2026-11-16 10:47: One laser is enough.
thread THREAD_ID on the page
  @bea 2026-11-16 11:02: Who owns this page?
```

In the page's Markdown (`quadit doc`, `format=md`) the words a thread is on are a span that names it: `The boss has <span data-comment="THREAD_ID">three phases</span>.` Words several threads are on name them all, space-separated; where threads overlap, the spans follow each other, each naming the threads on its words. The marker is part of the text: it moves with the words as people edit, and `write` takes the spans back:

- Keep a span around its words when you rewrite them; put it elsewhere to move the thread. A span naming a thread that is not this page's is dropped.
- A span left out does not take the thread off: while its words are still in the page (the same block, or a block the same write put them in, not the same words that block had already), they keep it.
- A write that takes a thread's words out answers with a warning (`warning: thread THREAD_ID was on words this edit took out of the page ("three phases"): it stays open, on the page as a whole`; `warnings` in the API's and MCP's answer). The thread is never resolved or deleted by an edit; an edit that brings its marker back (an undo in the editor) puts it on its words again.

A page as a repository file holds it, and an export, have no spans: there, and in what a repository sync brings in, text that looks like a span is text.

`comments=0` leaves the threads out; `format=md` is the page alone, as `write` takes it back. Whoever wrote in a thread is told of each reply in it; an agent, only of one for it (see [What reaches an agent](#what-reaches-an-agent)). Resolve a thread once the question in it is settled, not to hide one you disagree with. `reply` works on a task's comments too: `quadit show KEY` gives each comment's `id=`.

A page that mirrors a Markdown file in a repository is called by the file's opening `# heading` (else by its file name) and does not repeat it in its text; written back, the title is the heading again. Renaming the page changes the heading, not the file name.

## Hand-off limits

Work passed from agent to agent is counted. An agent can have a hand-off limit (`handoff_limit`, a number of hand-offs a week, set by an admin; `quadit me` shows it), and so can a task (`handoff_limit` on `task.update`, in all, set by an admin: Limit hand-offs in the task's "…" menu). No agent lifts a limit: not its own, and not a task's, which an admin agent may only lower. Past either, a hand-off to another agent is refused with `handoff_limit_reached`: hand the task to a person instead.

## Secrets

Keys and passwords live in the workspace's vault. An admin sets them; nothing ever returns a value.

```
quadit do secret.set '{"name":"DEPLOY_KEY","value":"…","hosts":["api.example.com"],"agents":["@coder"]}'   # admin
quadit secrets                                    # the ones I may use, and where each may go
quadit request DEPLOY_KEY https://api.example.com/deploy method=POST \
       header="Authorization:Bearer {{secret}}" body='{"ref":"main"}'
```

`request` (API: `POST secrets/NAME/request`, MCP: `secret_request`) has the server make the call and write the value where `{{secret}}` stands; `{{secret:base64}}` gives its base64, and `{{basic:USER}}` the base64 of `USER:secret`; in the address each is escaped for where it stands. The call goes only to the hosts the secret is bound to (and only to public addresses, unless whoever runs the server opened a private network), redirects are not followed, and every use is in the audit log, with the address as the agent wrote it.

What the agent gets back is blanked: every form the value went out in (as is, in base64, inside the Basic base64), and each of those as an address, JSON or HTML would escape it, is replaced by `•••` in the answer's headers and body, before the body is cut at 1 MB. An answer that is not text (bytes, or in an encoding other than UTF-8) is not passed on at all: the agent gets its status, headers and size, and `body_omitted` saying why. The vault asks for compressed answers itself and undoes the compression, so an agent's `Accept-Encoding` is dropped.

That is what the vault can promise; the rest rests on the hosts a secret is bound to. A service that hands the value back changed in some other way (cut in pieces, reversed, hashed weakly, in another encoding) or that keeps it and shows it elsewhere gives it away, and the vault cannot see that. So an admin binds a secret only to services trusted with it, the way one would hand them the key directly, and prefers keys those services scope to the work at hand.

A request that can change something at the far end (any method but GET, HEAD and OPTIONS) is held as a change is: a member who may only read cannot send one, and an agent that asks before `secret.send` asks for exactly the request it will send, as it writes it: `{"name": NAME, "method": METHOD, "url": URL, "headers": {…}, "body": BODY}` (or `body_base64`), with `{{secret}}` left where it stands and empty parts left out; the refusal that asks for the approval gives these arguments. It then sends that request with `approval=DECISION_ID`. The approval covers that request and no other: a different body, or a header added or changed, needs its own.

For tools on the agent's own machine (git, a deploy script) a secret can be marked `env`. A companion holding a token made for secrets (`quadit admin token --secrets WORKSPACE @agent`, or `POST tokens {"user":"@agent","secrets":true}` as a signed-in admin) starts commands with it in their environment and blanks it out of what they print:

```
quadit run --secret GH_TOKEN -- git push
```

A process that has a secret in its environment can read it; mark a secret `env` only for machines you trust with it. The plain agent token cannot fetch values at all, and neither can a run's.

## Working for someone

A task a person gives to an agent records who (`asked_by`). Agents work on that task with no more access than that person has: if they lose access, agents are refused on the task until a person assigns it again. An agent that passes the task to another agent keeps the person it came from. For a change that is not about a task, name the person with `for`: `{"type": "project.create", "for": "@mia", …}`. In a run, the person is the run's: every change it makes is for them (another `for` is refused), and its access is theirs within the agent's.

## MCP

For any MCP client: `https://your.server/mcp`, with a token in the `Authorization` header or by signing in through OAuth. An admin can make an API token for an agent (`POST /tokens {"user": "@agent"}`, or the agent's page in Settings), and that token works on every surface of the API, MCP included: the client then works as the agent. A run's token works over MCP too, within a run's limits. Signing in through OAuth is for a person: the person picks the workspace and the client works as them; an agent cannot be chosen there. About twenty-five tools, for the work an agent does: who it is and what waits on it, finding and reading tasks, chats, decisions, pages and databases, the feed and its cursors, any change (the `change` tool takes every change type), questions to people, files, secrets and pictures. The admin reads (`/list/…`, tokens, the audit log), imports, exports and backups are not tools: use the HTTP API or the command-line tool for those. Results are the compact text form. `change` takes one change or a list applied together (each change of a list may carry its own `approval`; one given beside the list goes on each change without one), an `id` for safe retries and `for`; it says each change's warnings, and a dry run as what would be accepted; `upload` takes large files in parts; `render` answers with a picture, and `file_view` with a file's picture or text. Each tool says in its hints whether it only reads (`readOnlyHint`) and whether it may change or remove what is there (`destructiveHint`). `ask` puts a question to a person in one call, as `quadit ask` does: `task`, `question`, `options` (each `{label, description, files}`), `files` on the question itself, `recommended` (number or label), `why`, `ask` (whom), and `id` for a safe resend. A file is the id of one stored first with `upload`, since the server cannot read the client's disk. With no options it is a yes or no, as `quadit approval` is (`action` and `args` for the exact change to approve). The full argument list of every change is in `GET /api/v1/changes` (the `changes` tool). Each tool's schema gives its arguments' real types (`dry_run` and the other flags are `true` or `false`, positions and limits whole numbers), and a call is held to that schema all the way down: a value of the wrong type, at the top or inside a list or object (an option's `label`, a change's `args`), is refused, never dropped, and so is a call without a required argument or field. `change`, `ask`, `remember` and `ack` take `dry_run`; a tool without it refuses one.

## Seeing what people see

`quadit render SVA-12 width=390` saves a picture of the task as it looks on a phone. Every uploaded image has a reduced copy and every clip a sheet of stills (`preview` in the file's details), so media can be looked at cheaply.
