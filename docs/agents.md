# Working with agents

An agent is a member of the workspace that a program does the work of: Claude Code or Codex. You assign it tasks and write to it like anyone else. When you do, a computer of yours starts the program in the project's folder; the program works there and answers on the task. The first part of this page is for the people who set agents up and work with them. From [A session in five calls](#a-session-in-five-calls) on, it is the command set the program uses.

## Your agent

An admin creates the agent in Settings → Agents: its name and handle, its role (member or admin), the program it runs as, with a model, an effort and instructions of its own, and optionally which projects it may touch, which changes it must ask a person before making, and how many times a week it may hand work on to another agent. Suspending it there turns it off: nothing starts it until it is resumed, and a run already waiting for it ends without starting once a computer asks for work or the server's clock next looks (every 15 seconds); suspended and resumed before then, the run still starts.

## Set up a computer

An agent works on the computer of the person it works for: a run for you starts only on a computer of yours. On each computer you want agents to work on:

1. Install Quadit's `quadit` command, and install and sign in to Claude Code or Codex the usual way.
2. Log in as yourself: `quadit login URL TOKEN`, with a token from Settings → API tokens (`-` for the token reads it from standard input).
3. Tie a folder to each project you give agents work in. The first `add` also adds this computer to your workspace:

```bash
quadit runner add SVA ~/devel/game     # the folder an agent works in for SVA's tasks
quadit runner serve                    # take runs until stopped (Ctrl-C)
```

`quadit runner serve` takes the runs of agents you gave work, starts the program for each in its project's folder, and reports back. Leave it running while you want agents to work here. Stopping it ends the runs working as interrupted; their ends go to the server then, or at the next start. `--name NAME` names the computer; Settings → Computers renames it later.

The other commands, as `quadit help runner` lists them:

| Command | What it does |
| --- | --- |
| `quadit runner add PROJECT FOLDER` | the folder an agent works in for PROJECT's tasks; the first add (or serve) adds this computer to your workspace, with your login. Once the computer is set up (by `join` too), it sets the folder with the computer's own token, no login needed |
| `quadit runner add PROJECT FOLDER --mode worktree\|in_place --base BRANCH` | how the folder is worked in. In a git repository with a commit the default is `worktree`: each task works in a worktree of its own (in the runner's folder, `work/WORKTREE-ID`, by an id of the worktree's own, today the task's, so a key changed later moves nothing), on a branch `quadit/KEY-title` made from BRANCH (default: origin's default branch; with no remote, the branch your checkout is on). With a remote, BRANCH is read from your local branch of that name when it holds origin's (the same commit or ahead of it), else from `origin/BRANCH`: work merged into your local branch counts as merged, and new worktrees start from it, before it is pushed. Before a worktree is made, and every 10 minutes, the runner fetches that one branch of origin into its `origin/BRANCH` and nothing else: no other branch, tag or prune, whatever your fetch settings say, so tasks of one project run side by side and your own checkout is never touched. FOLDER may be a subfolder: the agent starts in the same subfolder of its worktree. A subfolder not in the repository's commit (git ignores it, or it is not committed yet) is in no worktree, so it works in place, and `--mode worktree` is refused for it; a run whose worktree lacks it (its base no longer has it) fails at once, naming the folder and the base. A new worktree gets the git-ignored files its repository's `.worktreeinclude` names, copied from your checkout, (at most 10,000 files and 1 GiB; a file git would see in the worktree is not copied), then runs the worktree's own `.quadit/setup` when it has one, a file not a symlink, executable on macOS and Linux (with `QUADIT_TASK`, `QUADIT_SLOT`, `QUADIT_WORKTREE` and `QUADIT_MAIN_CHECKOUT`; at most 8 minutes); a setup that fails fails the run and is tried again by the next. The setup is whatever the task's branch holds: an agent, or whoever pushes to the base branch, can change what runs on your computer, as they can change any script you run. On Windows the setup is run by the `sh` of the Git for Windows whose `git` the runner runs (its `bin\sh.exe`), whatever its `#!` line says: a git without it (MinGit) fails the run; keep the setup's line endings LF there (`.quadit/setup text eol=lf` in `.gitattributes`), as Git for Windows checks files out with CRLF. On Windows the runner's git takes paths past 260 characters (`core.longpaths`), as a worktree's files lie deeper than a checkout's. A chat's agent on such a folder works in the main checkout itself (at the folder's subfolder), one chat at a time beside the tasks' worktrees: no worktree, fetch, setup or include, and its prompt tells it to plan there, change no file and commit nothing, and never merge or push by hand: a done task's work goes into the base through `quadit runner merge KEY` (below). A task's agent commits to its branch; the runner merges and pushes only through that command, run by a chat's agent. `in_place` (and any folder outside a repository) works in the folder itself, one run at a time. A folder that is, holds or lies inside another project's folder is refused, and so is one repository for two projects in worktrees. Needs git 2.29 or later |
| `quadit runner remove PROJECT` | no folder for PROJECT here any more (the folder itself is left) |
| `quadit runner add PROJECT FOLDER --merge auto\|ask` | worktree mode only: whether a chat's agent asks you before `quadit runner merge` merges a task's work into the base in your checkout. `auto` (the default): it merges once it has read the task's result and the task is done. `ask`: only once you approve that merge (`quadit runner merge KEY --ask` asks it) |
| `quadit runner add PROJECT FOLDER --push after_merge\|never` | worktree mode only: `after_merge` (the default): after a merge, `quadit runner merge` pushes the base to origin when every commit the push would publish is the merged tasks' own (see below); `never`: it never pushes; you do. A repository with no remote is never pushed. Both settings are written here first, then told to the server with the folder (`merge`, `push`), listed by `quadit runner status`, and changed by adding the folder again; a folder in place takes neither. A value in `runner.json` other than these is refused, naming the folder, and never read as the default: only a missing one is |
| `quadit runner merge KEY [--ask]` | run by a chat's agent in the main checkout, or by a chat's of no project (below), inside its run only (it refuses anywhere else). A chat of no project merges in this computer's folder of the task's project (the one its worktree was made in), with that folder's `--merge` and `--push` exactly as from the project's own chat; with no folder of that project here it refuses, saying `quadit runner add PROJECT FOLDER` adds one, and a folder in place is refused as for any chat. It guards against mistakes (an agent that means well, git's settings, you working in the same checkout at the same time), not against the agent, whose program runs as you and could run git itself. It takes the repository's lock (the one the runner takes to make and remove worktrees) and, under it, reads the folder's settings, the task's worktree and the approval as they are now. It refuses, saying why and changing nothing, unless: the run is a chat's under way in the main checkout of a folder of worktrees here; KEY is a task the server says that chat handed off (`from_chats` of `GET /tasks/KEY`), the same task its worktree was made for, and done, not open or cancelled; no run of KEY is working on this computer; its worktree is here and its branch stands at the commit its last run ended at; the checkout is on the base with no change to a tracked file and no merge, rebase, cherry-pick, revert or bisect under way; the merges written down can be read; with `--merge ask`, you approved THIS merge (`--ask` asks it on the chat in fixed words: the task, its branch and commit, the base, and "and push to origin" when the folder pushes; a later `merge KEY` goes on only on that approval, still of those words, of that chat, task, branch, commit and base). Then it merges that commit with your own hooks (`git merge --commit --no-squash --no-autostash --no-edit --no-overwrite-ignore`, a fast-forward allowed) and checks what that made: the task's commit (a fast-forward) or a merge commit whose parents are exactly the base before and the task's commit, the checkout still on the base with nothing under way; anything else is said, nothing is written down or pushed, and nothing undone. A merge that fails is aborted only when it is the command's own (`MERGE_HEAD` the task's commit), and the checkout checked after: when it is not as it was, it says so and what you run (`git merge --abort`). The merge is written down (task, the commit its worktree was made from, the commit merged, the base before and after) in the runner's `work/merges.json` until pushed. With `--push after_merge` (and, with `--merge ask`, an approval that said "and push") it pushes (`git push --no-follow-tags origin RESULT:refs/heads/BASE`, never forced, with your hooks: a pre-push check or Git LFS's upload runs, for up to 10 minutes) only when origin has one push URL, its fetch URL, and no push setting of its own, the base follows origin's or nothing, a fetch of the base succeeded, and every commit of `origin/BASE..RESULT` is a merged task's: for a merge written down whose result is in RESULT's history, in the task's commits (from the commit its worktree was made from to the commit merged) AND added to the base by that merge, or that merge's own merge commit; else it names the commits that are not, and you push. It says how many commits a push carried, and names them. A push git or a hook refuses is said and left. Run again on a task already in the base, it tries the push again with `--merge auto`; with `ask` it pushes nothing (the approval was spent). Then the folder's worktrees are told to the server at once, so tasks that wait on this one start. Exit 0 when merged (or asked), saying whether it pushed and why not; 1 when refused or when the merge did not end as asked |
| a chat of no project | its agent works in a folder of the chat's own, `chats/THREAD-ID`, by the id of the chat's thread in the runner's folder: plain (no repository), made on its first run and kept for the next (the program's session hangs on it; nothing removes it yet, `quadit runner forget` included, as with worktrees). Every project folder this computer has (the main checkout of each, whatever its mode) is open to the agent to read and change: Claude Code is given each with `--add-dir`; Codex, whose sandbox the runner turns off already, needs none. The run takes no folder's turn (it starts beside runs in those folders; two runs of one chat never overlap), and its prompt names each folder by its project's key, says other runs may be working there (`git status` before changing anything; small direct changes, larger work as a task) and that a task it makes names its project. What it changed is told per project folder (each file with its project's key); its own folder's files are not |
| `quadit runner add` again, same project and path | changes only what it is given: `--mode`, `--base`, `--merge` and `--push` left out keep the folder's values (so a flag left out never turns pushing on again), and `add` says what it kept. Back to the defaults: `--merge auto --push after_merge`; `--base=` for origin's default branch. A new folder, or the project's folder at another path, takes the defaults |
| `quadit runner worktrees` | the tasks' worktrees on this computer: branch, what is not committed or not pushed (pushed as last fetched), size, and how many files git ignores there. The runner removes one by itself once its task is closed and it holds nothing found nowhere else (no file not committed; its commits in its base, or on a branch origin has when asked right then), and says what it keeps. A branch merged into your local base alone, ahead of origin's, stays when its worktree goes, until origin holds it (or `--discard`): the runner fetches its base as it does a worktree's, and deletes it then, only while it still stands at the commit it was kept at (one moved since is yours, and stays). One git does not have as it was made (switched off its branch, a rebase or merge in progress, another worktree at its path) is kept until you put it back. **What git ignores in a worktree (`.env`, `node_modules`, build output) is deleted with it**: commit, or keep elsewhere, anything of that you want; the listing and both removals say how many such files go |
| `quadit runner worktree remove TASK [--discard]` | remove a task's worktree and its branch. TASK is the task's key, or its id (matched with the id the worktree was made for, whatever its project's key is now). Refused while a run works in it, and for one git does not have as it was made, even with `--discard`; one that holds what exists nowhere else only with `--discard`, which says first all it removes: files not committed, files git ignores, and what its branch holds. Exit code 3 when refused for holding what exists nowhere else (the refusal that names `--discard`), 1 for any other failure |
| `quadit runner join SERVER --workspace SLUG` | set this computer up as a computer already made for it in that workspace (the desktop app makes one), with no login here: it reads `{"computer": ID, "name": NAME, "token": TOKEN}` on standard input, never the token as an argument. SERVER is `http(s)://host[:port]` and nothing more (plain http is taken, as `quadit login` takes it). It never replaces a setup of another server, workspace or computer (`quadit runner forget` first); the same computer again is set up again, its folders kept, and a join whose answer was lost is finished by the same join again. Refused while a runner serves this computer (exit 3) |
| `quadit runner serve [--name NAME] [--stop-on-stdin-close]` | serve until stopped. `--stop-on-stdin-close` stops it, as Ctrl-C does, once its standard input ends or cannot be read (how the desktop app stops it): keep a writer open while serve should go on, since `/dev/null`, a closed input or `nohup` stop it at once. Without it standard input is never read. Exit code 0 when stopped as asked, 3 when another runner serves this computer already, 4 when the computer is no longer set up on the server (removed, or its token replaced: `quadit runner forget`, no login needed, then set it up again), 1 for anything else, a stop that could not write a run's end or a folder's mark among them |
| `quadit runner status [--json [--probe]]` | this computer: its folders (each with its `mode`, and in worktree mode its `merge` and `push`), the programs found and whether they are signed in (with a subscription, an API key, or `unknown` when that cannot be told), the runs open now, and, with your login for its server, whether it is online and paused. `--json` says only what is on this computer, with no server asked and no login needed: `serving` is whether a runner serves it here, not whether the server has it online, and the programs are as last probed (`probed_at`, `null` with none listed before any probe), none started unless `--probe` |
| `quadit runner pause` / `resume` | take no new runs (those running go on), and take them again: with your own login, for this computer's server and workspace |
| `quadit runner clear RUN [CLAIM]` | drop the files of a run left closed (status shows it), once you looked at it: of its one claim here, or of CLAIM when it has several. An end it had not sent goes with them, unsent; a claim whose program still runs is never cleared. Its folder opens, unless another run or something else still keeps it closed |
| `quadit runner forget [--force] [--local]` | remove this computer from Quadit, with its own token (no login needed), and from here; refused while a runner serves it (exit 3) and while runs are open, unless `--force`. Removed already is no error (exit 0). A server not reached, or an answer not read, forgets nothing (exit 5): `--local` then forgets it here alone, and it stays on the server until removed in Settings → Computers. A setup that is not whole is forgotten with `--local` alone |
| `quadit runner --computer ID COMMAND` | every command but `join` acts only if this computer is set up as computer ID, and never sets it up: otherwise `serve` exits 4 and the others 1, with nothing done (the desktop app passes it) |

Every runner command exits 2 on a usage error (an argument it does not take). One ended by a signal it does not handle, or killed, ends by that signal, with no exit code of its own.

**From the desktop app.** In the [desktop app](install.md#agents-on-this-computer), Settings → Computers has a card, Agents on this computer, that sets up the computer the app runs on with no terminal: Set up (join), Choose folder for each project (add), its Remove (remove), Pause and Resume, Turn on and Turn off (serve), and Remove this computer (forget). Clearing a closed run's files is done with `quadit runner clear` in a terminal. Inside the app, the Agents page's "Set up this computer" leads there when you have no computer set up. The app runs the runner while it is open, and it uses the same settings as the `quadit` command in a terminal with no `QUADIT_CONFIG` set, so the two never serve the computer at once; a terminal with `QUADIT_CONFIG` set keeps a setup of its own.

A folder takes one run at a time. Settings → Computers and the Agents page show the workspace's computers, and Settings → Computers pauses, renames or removes your own (an admin, any).

Every member sees each computer's name, whose it is, whether it is online or when it was last seen, and whether it is paused; why a run waits may name the same to anyone who can read its task. A computer's folders and programs, and whether each program is signed in, are shown by the server only to its owner and to admins. Inside the desktop app, the card for the computer the app runs on shows them, as that computer says them, to whoever is signed in to the app there, each folder by the label the server keeps for it (`~/game`).

**An agent runs as you.** The program works in its folder with your own rights on the computer, and there is no sandbox: it can read and change what you can. Tie only folders you trust it with. A process that detaches itself from the program can outlive a stop, and a program that closes the files it was given can release its folder early.

### Folder rules

The folder is made absolute and its links resolved, and so are the home folder and the system folders (on macOS `/tmp`, `/var` and `/etc` are under `/private`). It must exist and be a folder. Refused: the home folder itself and every folder above it (`/`, `/Users`, `/home`), and anything at or under `/System`, `/Library`, `/Applications`, `/usr`, `/bin`, `/sbin`, `/etc`, `/var`, `/private`, `/opt`, `/tmp`, `/dev`, `/proc`, `/sys`, `/boot`, `/lib`, `/lib64`, `/snap`, `/nix`, `/root` or `/cores`. On Windows: the home folder and every folder above it (`C:\Users`, `C:\`), a whole drive (`D:\`), and anything at or under the Windows folder, `Program Files`, `Program Files (x86)`, `ProgramData`, `$Recycle.Bin`, `System Volume Information`, `Recovery` or `PerfLogs` of the system's drive. Anything else is allowed. `quadit runner add` and `quadit use` both hold to these rules.

## Giving an agent work

Assign a task to an agent, mention it in a comment, answer its question, or reply in a thread it wrote in. Each of these asks the agent for work on that task, for you. With no run of the agent open on the task, it asks for a run: one turn of the agent on that task. With one open, what you wrote waits for the agent, who reads it in that run or the next; the next run is for whoever asked first among those still waiting.

- **At once**, a new run shows as a block in the task's timeline, right after what asked for it (after its whole thread, for a reply in a thread); a run that goes on from another, with nothing new asking it, shows where it was made. While you write, the comment box (and a reply's box in a thread) says what sending would do: which computer the agent can start on, whether it reads it in a run already open, waits and why, or starts nothing and why.
- **Queued**: no computer has taken it yet. The block says why it waits (see [When nothing happens](#when-nothing-happens)).
- **Starting**, then **Working**: a computer took it and started the program; the block names the computer. As the agent works, its words show in the block as it says them, and its work (commands, edits, reads, searches) is folded into one line per stretch, such as "Ran 6 commands and edited 3 files", that opens to each call, a command's output and an edit's changes. What failed shows without a click, and a call that fails while you watch opens by itself; a failure inside a subagent shows on the subagent's row, which opens to it. What still runs shows too, except with messages only. A long run shows its newest part, the earlier ones when you ask. How much shows is yours to choose, kept with your account, in the timeline's menu or Account settings: everything, quiet (the lines are counts that do not open, with what failed or runs) or the agent's messages and failures only. With Claude Code, a message shows as the agent writes it, and the agent's to-do list, when it keeps one, shows as its plan in every setting: each entry to do, in progress or done, and how many are done, the list going on from run to run of one conversation, and while the run works its line names the entry in progress, when the list the runner sends holds it (a long list is cut to its first entries and "… and N more", and an entry in progress past the cut is not named). While the agent only thinks, its line says Thinking, and the thinking row how long so far; Codex shows a message once it is whole, and no plan.
- **Done**: the program's last message is posted on the task as the agent's reply to you, unless it is empty or you may no longer comment on the task (the run's summary keeps its start then); it shows as the last message in the run's block. An ended run shows its line and reply, and "Show what it did" opens the rest when there is something to open; one you watched as it ended stays open. A run with no reply shows its last words, or its summary. A run that failed, was stopped or did not start says why in words, and, where there is something to do, what. Details on the block's line say the model, how full its context is, the tokens and the cost, each where its program tells it; the files that changed in its folder since it began show under it, by git's counts of lines (none when the folder is not a git repository, or git takes too long). They are the folder's changes, not the agent's alone: edits someone else made there meanwhile are counted too, and where a file was already changed before the run, its counts are from the last commit and an edit that leaves them the same is not shown. At most 200 files are named, the rest counted.

What a run shows comes from what its program printed, and a program's tool can print a secret (`env`, a failing script's dump). Before anything is cut, sent or written to the computer's log, the computer masks the secrets it knows of: the run's token, the computer's own token, and the value of every variable of the program's environment whose name holds KEY, TOKEN, SECRET, PASSWORD, PASSWD or CREDENTIAL (any case) and that is at least 12 characters long, a provider's key or a sign-in token among them; each is shown as `[secret]` (the run's token as `[run token]`), and a text that would still give one away once its escapes are read is left out whole. What it cannot know is not masked: a secret a tool reads from a file and prints, a shorter value, one under another name, and one printed split across lines or cut by the program itself. A message shown as it is written holds back what could begin a secret until the rest says whether it is one, but a secret written with escapes (`\u0071d_…`) may show its first letters before the whole of it is withheld.

Write to the agent while it works and it reads your comment in that run when it can, or else in the next one. A person who may change the task stops a run with Stop on its block (or its line on the Agents page); the computer stops the program, and the block says who stopped it. While it stops, Force stop (asked to confirm) asks the computer to kill the program at once, which may leave a change it was making half made; it is sent once, at once, and when the server cannot be reached the confirm says it was not sent. If the computer does not answer (within 2 minutes of a stop, 30 seconds of a force stop), the server ends the run itself, and the block says so first: the program may still be running there. Only people stop runs.

The Agents page shows each agent with its open runs (the task, for whom, since when, on which computer, and why a queued one waits) and its last few runs, how each ended, in words; and the computers you may see, each online or when it was last seen, paused or not, and its programs signed in or not.

**Usage limits.** When the program hits its usage limit, the run ends saying so, and when the limit resets if the program said. That program's account on that computer is then held (until the reset the program said, or a time the server guesses when it said none): new runs for it wait, saying until when, and the run goes on by itself once the hold ends.

**Missing sign-in.** A program that is not signed in ends its run saying so. Sign in to it on that computer and the run goes on by itself.

**Going on.** When an agent asks you something and ends its turn, your answer starts it again, in the same session of its program when that computer, folder and program can go on in it, else in a fresh one, told what came before. A run stopped at a usage limit or a sign-in goes on the same way, by itself, if its program had taken the prompt, nobody asked it to stop, and the agent, you and the task still stand (you may still give it work there); else it goes on only when asked again. A session that is lost (the computer is gone, or its program no longer has it) is started fresh.

**Limits on agents waking agents.** Runs that agents ask for (an agent's words, or a run's) are counted while open or once a computer claimed them: at most 4 of one agent on one task, and 12 of one agent in all, in the last hour. Past that, the run does not start, and its block says when the hourly limit lifts, when that is known (another limit may still hold then). When the last two runs of the agent on the task that ended in the last hour were both asked for by agents and changed nothing, the next one an agent asks for does not start either. Writing to the agent yourself starts it in either case.

### What reaches an agent

A person's comment on a task that mentions nobody reaches the inbox of the task's assignee and of whoever the task waits on, whether or not they follow it; a reply also reaches whoever wrote earlier in its thread. A comment that mentions someone other than its author is for them: it reaches no other agent through the task or the thread, except an agent that asked its author by mention earlier in the thread (below), and people still hear it as before. Mentioning only yourself counts as mentioning nobody. Whom a comment hands the task to is told either way. An agent's comment reaches another agent only by mentioning it or handing it the task, or, as a reply, when that agent asked its author by mention earlier in the thread: the one who asked hears the answer without being mentioned, and its own reply after that does not wake the one it asked unless it mentions it again. So agents answer only what is asked of them, and not each other.

An inbox item is read once its member acts on it. A comment, a reply or a result a member posts on a task, or an answer they give there (`decision.pick`, `decision.unclear`), marks read their own unread items of that task from before it, a person's and an agent's alike; items of other tasks, and those that come after, stay as they are. In a run, an agent marks read only the items of the person the run is for: another person's request to it stays unread, for its next run. A question answered or taken back marks read the items that asked it of someone (`decision_asked`, `unclear`), whoever answered; the asker's item of the answer (`picked`) stays unread, as news. Only a write made in person counts, never one a rule, a sync or a job makes in a member's name. Each marking reaches the member's feed as `notification.updated`, as `notification.read` does, so a page's copy follows; undoing the comment or the answer does not make the items unread again. A quiet change (history brought in by an import) marks nothing. `notification.read` with `all` takes `addressed: true` or `false` to mark only the items meant for the member, or only those heard as a follower, up to `up_to`.

An agent follows a task or a page only by choice (`quadit do watch.set '{"type": "task", "subject": "SVA-12"}'`, or `epic`, `doc`), and then hears every comment there; commenting, being mentioned, being assigned or asking a question makes a person follow, not an agent. Upgrading from 0.6.0 or earlier ends the follows of tasks, epics and pages agents had, which cannot be told apart from chosen ones; an agent's follows of projects and views stay.

### What a run's `quadit` may do

The program finds `quadit` set up for its run, with a token of the run's own, not the agent's. It reaches only what both the agent and the person the run is for may read and change (the projects both may read, read-only if either is), never more than a member, and only while the run is under way: once it ends, its token is refused. Signing in, tokens, computers and administration are closed to it, and so are changes to members and agents, `--for` someone other than the run's person, pictures (`render`) and secrets handed out for a computer's environment; requests made with a secret are open. It refuses the install's commands (`serve`, `admin`, `backup`, `restore` from a file, `upgrade`) and the person's own setup (`login`, `logout`, `use`, `runner`, but `runner merge`, made for a chat's run: it finds the runner's folder in `QUADIT_RUNNER_DIR`). That guards against accidents, not against the program, which runs as you. `quadit help agent` prints the rules an agent follows in a run; `quadit skill` prints the skill that teaches a program the `quadit` command.

What the runner starts gets of its environment only what is named for it, never the rest; three lists, one for each. Git, which the runner runs itself to make, fetch and remove worktrees, gets the least: the system's (`PATH`, `HOME`, `USER`, the temporary folder, `LANG` and `LC_*`, `XDG_CONFIG_HOME`, `XDG_RUNTIME_DIR`, `SSH_AUTH_SOCK`, the keyring's `DBUS_SESSION_BUS_ADDRESS`, and on Windows what its programs need to start, `SystemRoot`, `APPDATA`, `USERPROFILE` and the like), proxies and the certificates trusted (`HTTPS_PROXY`, `NO_PROXY`, `SSL_CERT_FILE`…), and git's settings (`GIT_*`, but those that point git at another repository). A worktree's `.quadit/setup`, and your hooks when `quadit runner merge` runs them, get that and what your commands build with: `SHELL`, `TZ`, the rest of `XDG_*`, `NODE_EXTRA_CA_CERTS`, and where toolchains are (`*_HOME`, `GOPATH` and Go's others, `NVM_DIR`, `VIRTUAL_ENV`, `PKG_CONFIG_PATH`…); never a program's sign-in or provider settings. The program gets all of that and its own: `TERM`, the programs' sign-in and provider settings (`ANTHROPIC_*`, `CLAUDE_*` but another Claude Code session's `CLAUDE_CODE_*`, `AWS_*`, `AZURE_*`, `GOOGLE_APPLICATION_CREDENTIALS`, `GOOGLE_CLOUD_PROJECT`, `GOOGLE_CLOUD_LOCATION`, `CLOUD_ML_REGION`, `VERTEX_REGION_*`, `CODEX_*`, `OPENAI_*`, `RUST_LOG`). Another token in the runner's environment (`GITHUB_TOKEN`, `NPM_TOKEN`, a database's address) reaches none of them. `QUADIT_RUNNER_PASS_ENV`, set where the runner starts, passes more to the program and the setup (never to git): names between commas, `NAME*` for every one starting so (`QUADIT_RUNNER_PASS_ENV=MY_PROVIDER_KEY,ACME_*`), for example the variable a Codex provider of your own reads its key from (its `env_key`).

### When nothing happens

`quadit runner status` on the computer says its folders, the programs it found and whether each is signed in (with a subscription, an API key, or `unknown`), the runs open there, and, with your login for its server, whether it is online or paused. On the task, a queued run's block says why it waits, closest to starting last:

- the agent is suspended or no longer in the workspace, has no program chosen, or nothing asks it for the run any more, or the person it is for may no longer give it work there (it then ends without starting, when a computer asks for work or the server's clock passes);
- you have no computer set up, or none of yours has a folder for the project: tie one with `quadit runner add PROJECT FOLDER`;
- the agent's program is not installed, or not signed in, on the computer that has the folder;
- the computer is paused;
- the program's account there is held after a usage limit, until a given time;
- the computer is running as many runs as it takes at once, or another run works in the folder;
- every computer that could take it is offline: each is named, with when it was last seen.

An agent has at most one open run on a task, and a folder on a computer takes one run at a time; two different agents can work on one task at once. A claim holds 45 seconds unless its computer renews it (it does every 15 seconds). A run whose program is working is kept ten minutes past its claim before it ends interrupted, while the computer stops a program whose run got no renewal for five minutes, so that the program has stopped before the run is given up: as far as the computer can (one asleep, a program that cannot be stopped or a process detached from it can outlast that). A run claimed whose program has not taken its prompt goes back to the queue when its claim lapses, or ten minutes after the claim however renewed, and fails to start after its third claim; a run that ends before its program took its prompt gives back what it was handed, which waits for the agent's next run. A run whose computer went silent after its program had already made changes in Quadit (with the run's own token) ends failed, interrupted, and is not started again by itself: a new start would not know what the first one did and could do it a second time, so look at what it did, then ask again.

A run is handed at most 100 of the items that ask it for work, and at most 1 MiB of them: the one that caused it and the latest, a comment's words cut at 16 KiB with a line that says so, and any token in them blanked. The rest stay in the agent's inbox, waiting for its next run, and the run is told how many it was not handed. The prompt the program starts with quotes each item whole while the prompt has room, else on one line, cut, saying where its words are whole; the program reads the whole of what it needs with `quadit`. A run a person asked again with Retry says so in its prompt: who asked, and how the run it asks again ended.

### What is gone

Agents no longer listen for work or connect with a code: `quadit listen`, connect codes and the desktop app's agent connections are gone. A program works in Quadit only in a run a computer started, or with a login of its own as below.

## Chats

A chat is your conversation with an agent about one project, above its tasks: you say what you want, the agent plans it, makes the tasks and gives them out, and tells you how they turn out. `chat.create {project, agent, message, title?, files?}` makes one, with your message as its first; the agent (one with a program, that may read the project) starts at once, for you. Its title is the message's first line, cut to 80 letters, and can be changed. A chat has a key of its own, counted across the workspace (`C-1`, `C-7`; any case), and takes no task number, and it is no task: it is in no list, board, search, count, dashboard or webhook, and a rule never sees it. On a chat only its title, archiving, the trash, comments, decisions, files, reactions and links change; everything else is refused, and so is relating it, moving it or making it a parent. Agents make no chats, and rename, archive, delete or restore none. An archived chat starts nothing: its open runs stop when it is archived. In a chat every person's message goes to the chat's agent, whatever it mentions; a mention of another agent there starts nothing and puts nothing in its inbox (people mentioned are told as ever). Whoever reads the project reads its chats; whoever may comment there may write in them.

**Where it works.** A chat's run works in the project's folder itself: in a folder of worktrees, in your own checkout (`place.mode` `main`), where its agent reads and plans, changes no file and never merges or pushes by hand: a done task it handed off goes into the base through `quadit runner merge KEY`, which merges and pushes as the folder's `merge` and `push` say (by default without asking, then pushing) and refuses, saying why, otherwise; it holds the folder as a run in place does, so one chat works there at a time while tasks go on in their worktrees beside it (a second waits, `folder_busy`). In a folder worked in place it works in place, as every run there does.

**Handing off.** A task a chat's run makes, or gives to someone, is handed off by the chat; so is a task made by a run of a task it handed off, one level down. `quadit new PROJECT TITLE assignee=@WHO blocked_by=KEY,KEY message=…` makes a task given out and blocked in one go: its run waits for its blockers (`blocked`). An agent that, in a run, gives itself another task than the run's starts a run of its own there, for the run's person, counted as an agent's asking; one run makes at most 10 tasks, then asks its person. `quadit relate KEY blocks|blocked_by|relates|duplicates OTHER` and `quadit unrelate KEY OTHER` change relations later.

**Outcomes.** When a task the chat handed off is closed (done or cancelled), starts waiting on a person (or asks one a decision), has two runs in a row fail (a run that ended `failed`, or could not start the program; not one a person stopped, nor one never claimed), or has a run end done and leave it open and waiting on no person (`left_open`), the chat is told, once while that stands; each of the four is told and cleared by itself (`left_open` once a run, cleared when the task's next run starts): a line in its timeline ("SVA-12 was closed by @codex") and an inbox item `handoff` to its agent, for the chat's person, which starts its run as an agent's asking. A task reopened and closed again is told again; a change made by a run of the chat itself is not told (a worker of the same agent is); an archived chat is told nothing, and a chat hears of a task only while both its person and its agent may read the task's project: when it is told, and again when its run is claimed. Outcomes start at most 12 runs of a chat an hour, within its agent's 12 an hour in all; past that, and while the chat's person is not a member, they wait, never dropped, and the server's clock starts them once that no longer holds. A claim hands at most 20 of them.

**The claim of a chat's run** carries `chat {id, key, title, project, project_id}` where a task's carries `task` (never both), `session {native_session, generation, resume}` as every claim does, and `work`: the project's work in progress as its run may read it (both its person and its agent) (the tasks the chat handed off, then those given to agents that are open or have a run), each `{key, title, assignee, state, branch?, from_chat?}`, at most 20 (`work_more` when there are more); an item `handoff` carries `outcome {task, title, outcome, by, assignee, branch?, ahead?, pushed?, merged?, decision?, reason?, result?}`, the outcome one of `done`, `cancelled`, `waiting_on_person`, `failed_twice`, `left_open` (`result: true` when that run posted a result; `by` the run's agent and the branch its worktree's after the run, for the last two). A claim that starts a fresh session of a chat (a new session, or one that cannot be resumed) carries `history`: the chat's last 40 messages, oldest first, none that is also an item, and `history_more` when there are older ones.

**Reads.** `GET /chats` lists the chats you may read, the latest active first, each with its agent, its person, what its run is doing (`working`, `queued`) and its last message (`mine=1` your own; `archived=1` with the archived ones; `trash=1` only those in the trash; `raw=1` the rows as stored; `limit`, `offset`). `GET /chats/C-7` is one chat: what is said in it, its decisions, its agent's runs and the tasks it handed off (`since=SEQ`, `raw=1`, `format=text` as on a task; a run's token reads its own chat alone), with `GET /chats/C-7/runs?ids=` and `GET /chats/C-7/run-outlook` beside it; `GET /tasks/C-7` is 404, pointing there. `GET /threads/ID` says whose a `thread_id` is: `{kind, task|chat|doc|epic}`, where the owner's own read would answer. The copy (`/bootstrap`) holds chats in `chats` and their hand-offs in `handoffs` (seen by readers of both the chat's and the task's projects); the feed carries `chat.created`, `chat.updated`, `chat.deleted`, `chat.restored`, `handoff.created` and `handoff.updated` (`events?chat=C-7` follows one chat). Exports carry both.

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

## A session in five calls

An agent needs no memory of its own between sessions.

| Step | Command | API |
| --- | --- | --- |
| 1. Who am I | `quadit me` | `GET /me` |
| 2. My work | `quadit work` | `GET /my-work` |
| 3. What changed while I was away | `quadit events cursor=main mine=1 others=1` | `GET /events?cursor=main&mine=1&others=1` |
| 4. Everything about the task I pick, and take it | `quadit context SVA-12`, `quadit take SVA-12` | `GET /tasks/SVA-12/context`, change `task.take` |
| 5. Post the result, mark the feed handled | `quadit result SVA-12 "…" checked="…"`, `quadit ack SEQ` | change `message.create`, `PUT /cursors/main` |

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
- A file on a task, a comment or a decision is listed as `file: NAME ADDRESS`. `quadit download FILE` (its id or that address) saves it in the current folder under its own name, or the first free one beside it (`run-2.log`), and prints the path; `out=PATH` names the file to write, over one already there; `preview=1` saves the small preview of an image or a clip (a sheet of stills) instead. It reads from the server of the connection, with the workspace chosen as for every command, and refuses an address on another host, so its sign-in goes nowhere else. Over MCP, `file_view` shows a file: an image or a clip's sheet of stills as a picture, a text file as its text (the first 64 KB of a longer one), anything else as its details.
- A refusal says what was wrong, lists what would have been accepted and suggests the nearest match:

```
invalid: project SVA has no status "In Progres"
  did you mean: In Progress
  allowed: Backlog, Todo, In Progress, Done, Canceled
```

- A few refusals of the same code say which they are in `reason`, beside `code`, `message` and `field` in the error's JSON: `in_use` (an id, key or name asked for is already someone else's) and `number_taken` (the task number asked for is another task's). Act on the reason, not on the words of the message.

## Following changes

Everything that changes in the workspace's work is one event in one ordered feed per workspace. A comment, a pick and a status change are all there, in order, with their new values. Computers are not: one coming online or going offline, its folders and its programs change no event (read them with `GET /runners`).

| Way | How |
| --- | --- |
| Pull from a cursor | `GET /events?cursor=main` reads from the place the server keeps for you; `PUT /cursors/main {"seq": N}` marks it handled. A cursor never moves back |
| Wait | Add `wait=50`: the request is held until something matching arrives. One call, no polling loop |
| Narrow | `mine=1` (tasks you are assigned, waited on, mentioned in or watch), `others=1` (not your own changes), `task=SVA-12`, `types=decision.picked`, or any task filter |
| Inbox only | `inbox=1`: assignments, mentions, answers to your questions, replies |
| Push | A webhook "for" the agent gets its inbox items as signed POSTs, in order, retried until they arrive. The server calls public addresses only; one on its own machine or network needs `--allow-private-networks` ([install](install.md#addresses-users-give)) |
| Live stream | `GET /events/stream`: server-sent events |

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

Work passed from agent to agent is counted. An agent can have a hand-off limit (`handoff_limit`, a number of hand-offs a week, set by an admin; `quadit me` shows it), and so can a task (`handoff_limit` on `task.update`, in all, set by an admin). No agent lifts a limit: not its own, and not a task's, which an admin agent may only lower. Past either, a hand-off to another agent is refused with `handoff_limit_reached`: hand the task to a person instead.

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
