# Changelog

What changed in each release of Quadit, newest first. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and Quadit follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Each [GitHub release](https://github.com/agrigoryan/quadit/releases) also lists its commits.

## [Unreleased]

### Added

- One button chooses what work runs on: the provider (Claude Code, Codex or Antigravity), its model and the reasoning level, for an agent, a task, a chat, a schedule and an improvement. It has a search over every provider's models, and says which provider is not signed in or is at its limit ([for one task, chat or schedule](docs/agents.md#your-agent)).
- Another provider can take over in the middle of a chat or a task, and the first one can go on later where it was. Each is told what was said while the other answered.
- At a usage limit, a waiting chat or task offers to continue with another provider. A workspace admin can have that happen by itself every time, in Settings → Agents.
- How much of each provider's plan is used: a line at the very bottom of the sidebar with the most used limit of Claude Code, Codex and Antigravity, which opens the list of all their limits and when each resets, and the same in the model picker. Each program tells it by itself, at no cost to the plan, and only while somebody looks.

### Fixed

- Merged work is pushed to origin again after many merges: from about 15 to 22 on, Quadit could no longer tell them from your own commits and stopped pushing.
- A merge you start that does not go through says which files it is about, a conflict's above all.
- The approval of a merge asked in your own chat of the workspace can be answered there.
- A goal's last check looks at the branch its tasks were merged into, where that is not the project's. Its report in the chat keeps what the check found while what broke is being fixed, and a check you ask for early no longer says that everything is merged.
- An Agent chat hears that a task is done also when its review was asked for after it was called done.
- Editing a message that an agent at work was given already says, in a chat too and for the message its work began with, that the edit does not reach it, and offers to send it as a new message. In a chat, taking the agent's name out of a waiting message no longer drops the message.
- Retrying work that was about the news of a handed-off task tells the agent that news again.
- Improvements: a comma can be the decimal one in the limits; the time a computer sleeps no longer counts as worked; measuring gets `QUADIT_TASK` and `QUADIT_SLOT` as a task's setup does; an older improvement shows its tries; each try is compared with what the best version measured beside it; `quadit improve` says what was measured at the end; and once approved, it no longer waits on the agent that proposed the measure.
- With My own setup, Quadit no longer names a default model that may not be yours. After a sign-in, the models it brings are there at once.
- An agent whose program is not signed in no longer shows as Idle on the Agents page, the dashboard and a project's page. A refused API key is called that, not a missing sign-in.
- Signing out forgets comments you had started to write.
- "Jump to latest" shows also after you opened a step. A `.ts` file in a message is no longer shown as a video.

## [0.14.1] - 2027-01-01

### Changed

- A step that failed and that the agent got past no longer stands out in red in an Agent chat or on a task's page. It stays folded with the rest of the work, with a gray "1 failed" that opens to the command, its output and its exit code. Red, with the step already open, is kept for the failed step a run broke off at.

### Fixed

- The last steps of an agent's work no longer go missing from the page as it ends.

## [0.14.0] - 2027-01-01

### Added

- A Sign in button for Claude Code, Codex and Antigravity: on the agent's page and settings, on work that waits for it, and in Admin → Agents. The program's own sign-in opens in the browser of the computer that runs Quadit, Quadit notices when it is done, and the waiting work starts by itself ([programs and sign-ins](docs/agents.md#programs-and-sign-ins)).
- A choice of how agents are set up, in Admin → Agents. The clean setup, recommended and as before, leaves your personal settings out. My own setup lets agents work as the programs do when you use them yourself, with the sign-in, settings, instructions, plugins and connected tools you already have.
- On a new install, My work shows which of the programs are installed and signed in.

### Fixed

- An agent whose program is not signed in no longer shows as Idle: its page says what is missing.
- In an Agent chat and on a task's page, what an agent does after you write to it shows under your message as it happens. Its reply no longer jumps there from above when it finishes.
- A finished change that conflicts with the base goes back to the agent that made it also when a chat's agent merges it, when a person approved the merge, and when nobody reviewed it. Before, nobody was asked to work the conflict out, and the work stayed unmerged ([merging](docs/agents.md#merging)).
- An Agent chat no longer reports a finished task twice, as it did when the task had waited on a person just before, and no longer says that a goal's final check waits on you while it is still under way.
- An agent's `quadit` commands use the version of the server that started it also when the program's shell finds another installed one first. The other one must be 0.14.0 or later too.

## [0.13.0] - 2026-12-31

Quadit now runs your agents itself. You say what you want in a project's Agent chat, and Quadit starts Claude Code, Codex or Antigravity on its own machine, shows what it does and merges the finished work. Agents no longer connect from other computers and listen for work.

### Upgrading

- The data of 0.12 and earlier is not upgraded in place. The new server refuses it, changing nothing in it; make a backup with 0.12.1 (upgrade to it first from an older version) and bring it into a fresh install with `quadit import-old`. Tasks, pages, comments, decisions, files and the audit log come with their ids and times; API tokens, sign-in sessions, invitations, push subscriptions, the inbox, the activity history and the file storage setting do not. Approvals still waiting come closed, and a helper agent's open tasks come assigned to no one ([what comes and what does not](docs/install.md#coming-from-012-or-earlier)).
- With the desktop app's server on this computer, back up with the old app before you install the new one ([steps](docs/install.md#from-the-desktop-app)). If you have installed the new one already, your data is safe: the app says so and opens the steps, which say how to make the backup then.
- Every agent comes over suspended. Give each a program in Settings → Agents and turn it on, turn on Run agents in Admin → Agents, and set each project's source, the folder its agents work in ([Working with agents](docs/agents.md)).
- Agents work on the server's machine only. To have them work on your computer, run the server there, as the desktop app does.
- An archive made by 0.12 or earlier cannot be restored, whole or one item of it: one of 0.12.1 goes in with `quadit import-old`. Restoring an archive of this version leaves the agents off and ends the runs that were open.
- Scripts and programs that use the API: `comment.create`, `comment.update` and `comment.delete` are now `message.create`, `message.update` and `message.delete`, and `attachment.add` takes `message` where it took `comment`. A task's JSON has `messages` and `runs` where it had `comments` and `sessions`, search takes `kind=message`, and the feed's events are `message.*` and `run.*`. `agent.create` needs a `program`, and only a workspace admin makes tokens for an agent. The other changes and commands that went are under Removed. The agent surface is version 8.0 (`GET /api/v1/changes`).

### Added

- The server runs the agents, with nothing to connect: assign an agent a task, mention it or answer its question, and the server starts its program in the project's folder. Antigravity joins Claude Code and Codex, each agent with a model, a reasoning level and instructions of its own, chosen from the models and levels its program offers. It is off until an install admin turns it on in Admin → Agents, where they also choose how many run at once (10 unless they say otherwise), pause them, and see which programs are installed and signed in. A run leaves out the machine user's own instructions, settings, plugins and memory, and keeps the project's ([where agents run](docs/agents.md#where-agents-run)).
- A model and a reasoning level for one task, one Agent chat or one schedule, chosen with the same button as in an agent's settings. An agent that hands out tasks picks them by how hard each one is, and what you ask for goes first ([model and reasoning level](docs/agents.md#your-agent)).
- A branch for one task: work can be merged into another branch than the project's, so that something larger stays apart until it is all there. Choose it under Merges into on the task, or say so in the Agent chat. The merge does not touch what is checked out in your folder ([merging](docs/agents.md#merging)).
- Agent chats: every project has one, and each person has a private one for the whole workspace. You write what you want, and the agent plans it, makes the tasks and gives them out, tells you how each turns out, and carries on. You choose which agent answers, beside the model in the message box, and Reset context starts it afresh ([agent chats](docs/agents.md#agent-chats)).
- An agent's page: the questions it asks you, in full and answered right there, and the finished tasks it handed back, to approve or send back; what it works on now, with Stop; what is queued and why it waits; what it finished last; and its tasks in each project. In the sidebar an agent has the marks a chat has, with a number when there is more than one.
- Work that was cut short goes on: when Quadit quits, updates or crashes while agents work, they go on where they stopped once it runs again, checking first what is done already. An install admin can turn that off in Admin → Agents. Work that does not go on by itself is marked Interrupted, with Continue in the chat, on the task and on the agent's page ([when Quadit stops](docs/agents.md#when-quadit-stops)).
- Asking back: comment on an agent's open question and the agent answers under it, while the question stays open for your answer.
- Schedules: Quadit posts a message in an Agent chat at set times (every few hours, on days of the week, monthly or once), and the chat's agent does what it says. Ask the agent for one in words, add one at the side of the chat, or use `quadit schedule`. A time is passed over while the last message is still being answered, missed times post one message late, and a schedule whose runs fail three times in a row pauses and says so in the inbox. Run now posts the message at once, and finishes a one-time schedule ([schedules](docs/agents.md#schedules)).
- A run shows in full as it happens, in the task or the chat: the agent's words, its commands and edits folded into a line you can open, its plan, the files it changed, and the model, tokens and cost where its program tells them. You choose how much shows: everything, quiet, or messages only. Force stop kills a program that does not stop, and Retry asks a run again.
- You can write to an agent while it works. The message says whether it is waiting, received or to be read later, and Stop and send interrupts the agent with it. Stop ends only the reply under way: what waited, scheduled messages and the results of handed-off tasks included, starts the next one.
- What an agent does is told in plain words: Working from the moment you ask until it is done, Waiting only with a reason, and no word of how Quadit starts its program or where it works. What Quadit prepares on the way is in the run's log; the branch, the model and the tokens are in a run's details. Finished work is one line of what was done, such as "Ran 6 commands and edited 3 files", that opens to every command and its output.
- A run that waits says why, in its place in the task: the project has no source, a task blocks it, a usage limit, and so on ([when nothing happens](docs/agents.md#when-nothing-happens)).
- A project's source: a folder on the server's machine, or a git repository Quadit clones. In a git repository each task can get a branch and a worktree of its own, so tasks go on side by side. `.worktreeinclude` names ignored files to copy into a worktree, and `.quadit/setup` prepares it before the agent's first run ([a project's source](docs/agents.md#a-projects-source)).
- Merging, for tasks with a worktree: Quadit merges a finished task into the base branch by itself, or leaves it to a person (an Agent chat asks for a yes; a task you assigned yourself waits for Merge), as the source says. It then pushes to origin when only the merged tasks' work would go; for a folder of your own you can turn pushing off. A person can merge a task with Merge on its page or `quadit task merge`. A merged worktree is removed when nothing in it would be lost ([merging](docs/agents.md#merging)).
- Reviews before merging, if you want them: another agent checks a task's change first, what it finds goes straight back to the agent that built it, and the version that passed is merged. Only a problem the reviewer can show holds a change up, and a later round looks only at what was fixed. A project's settings say which changes are reviewed: only when you ask (the default), every change except small ones, or every change. You can say otherwise for one task, in the Agent chat or on the task, and merge without waiting at any time ([reviews](docs/agents.md#reviews-before-merging)).
- Goals, if you want them: before larger work starts, the agent says in the Agent chat what it will deliver, as a few promises you can check, and you approve them or ask for changes. The epic's page shows how far each promise is, and when everything is merged another agent checks each one again and the chat shows what it found, with its pictures and videos. Ask for one in the chat, or turn it on for a project under Goals and reviews ([goals](docs/agents.md#goals)).
- Improvements: an agent makes a number better, try by try, such as how long a page takes to open. You say what should get better and approve how it is measured, Quadit measures every try itself and keeps only what helps, and a chart shows how far it came. It stops at a target, after so many tries or hours, or when you stop it ([improvements](docs/agents.md#improvements)).
- Agents start each other as often as the work needs, with no hourly limit. When they go in circles, starting each other over and over with nothing new to show, Quadit stops them, tells you, and Continue lets them go on.
- An agent that has gone quiet is asked to look at what it waits for, so that a command that hangs no longer holds it for hours. One that does not answer shows under Needs you, with how long it has been quiet ([when nothing happens](docs/agents.md#when-nothing-happens)).
- API-key accounts for the agents' programs, for the install or for one workspace, in place of the machine's own sign-ins.
- Runs in Docker or another OCI container, for agents with an API-key account ([container isolation](docs/agents.md#several-workspaces-on-one-install)).
- Several workspaces on one install: an install admin says which may run agents, how many at once, and which folders their projects may use.
- An Agents section in the sidebar and a page for each agent, with its runs and tasks.
- A mark of its own for an agent at work, the four squares of the logo lit one after another, in the sidebar, chats, tasks and the agents' pages.
- Right-click menus on tasks, cards, projects and pages.
- Desktop app: a folder chooser for a project's source, and Start at login on Windows as well as macOS.
- `quadit import-old` brings in the data of 0.12.1, with `--dry-run` to see first what would come and `--workspace` to bring only some workspaces.
- A new task for an agent from a prompt: the first line is its title, the whole text its first message.
- `quadit new` takes `message=` and `blocked_by=`, and `quadit relate` and `quadit unrelate` change a task's relations.
- `quadit serve --run-agents` says which of several servers on one Postgres may run the agents, and `--agents-pass-env` names more of the server's environment variables for the agents' programs.
- The change feed can be read backward from a place, with `before`.

### Changed

- A project opens on its Agent chat.
- A project's tasks have one row in the sidebar, Tasks, which opens as the list or the board, whichever you last used in that project; you switch at the top of the page, or with Cmd+B (Ctrl+B). Board is no longer a row, a command or a shortcut (G B) of its own, and Timeline is only in the sidebar. Links to the board and the timeline work as before.
- The desktop app's set-up ends once you have given your name. It no longer looks for programs to connect, as the server finds them itself.
- Quitting the desktop app, or stopping its server, asks first while agents are working, and says whether they will continue when you open Quadit again.
- A long task opens on its latest activity, with Show earlier activity for the rest.
- A task with a live worktree or a merge under way cannot be moved, archived or deleted until that is settled, nor can its project be archived or deleted.
- An id names one thing in a workspace, whatever its kind, and is not used again after what it named is deleted.

### Removed

- Listening and connecting: `quadit listen`, `quadit listening`, `quadit wait`, `quadit connect` and `quadit run` with its `add`, `list`, `waiting`, `remove` and `machine` (`quadit run --secret` stays), connect codes, the desktop app's Connect agents and Run by Quadit, and `quadit skill install` (`quadit skill` still prints the skill). A program you start yourself can still use Quadit with an API token, on the command line or over MCP.
- The person responsible for an agent, and the helper agents an agent made for one task.
- `session.start`, `session.update` and `session.stop`: a run takes a session's place.
- Signing in to the MCP server over OAuth as an agent: a program that signs in that way works as the person who allowed it.

### Security

- An agent's run gets a token of its own, which reaches only what both the agent and the person it works for may, and stops working when the run ends.
- Secrets Quadit knows of are masked in what a run shows ([what is masked](docs/agents.md#what-a-program-a-setup-and-git-get)).
- A picture an agent's text points to on another site is not loaded.
- A new SQLite database, its copy before an upgrade and a backup archive can be read by the server's own user alone.

## [0.12.1] - 2026-12-15

### Added

- The desktop app finds text on the page, as a browser does: Edit → Find… (Cmd+F, Ctrl+F on Windows and Linux) opens a bar over the top right corner of the server's window that searches as you type and says which match is shown of how many; Enter and Find Next (Cmd+G) go to the next match, Shift+Enter and Find Previous (Shift+Cmd+G) to the one before, and Escape closes it.

### Changed

- The packages the server, the web app and the desktop app are built from were brought up to date, among them go-jose 4.1.9, the AWS SDK and goose 3.30.2 in the server, and Electron 45.5.0 in the desktop app. Nothing changes in the database: the server starts on a 0.12.0 install's data as it is.

## [0.12.0] - 2026-12-02

### Upgrading

- Stop every server before upgrading, and start them all on the new release: old and new servers disagree on webhook signatures, since webhook secrets are now kept encrypted.
- The server upgrades its database when it starts (migration 0037), copying it first, and so does a restore of an older archive. 0037 ends the tokens and MCP grants a person made for an agent when that person has since been removed, suspended or disabled; blanks the secrets an approval kept (a webhook's secret, a vault value), whatever the case or spelling of their names, in the decisions, their events and the audit log, and the arguments of approvals asked for opening or changing another decision; blanks the metrics token in the audit log; records who last set each repository source up (its maker, for the ones there); and marks the webhook, GitHub and metrics secrets kept plain, which the server encrypts when it starts.
- The server upgrades its database when it starts (migration 0038), after 0037: it adds indexes for what is looked up often, gives each listener an id and keeps one listener per agent and project (or for all projects), records until when a server's sync pass may run, and on Postgres adds the `unaccent` extension for search. Postgres 13 or later is needed, with a role that may add the extension or the extension added beforehand ([Postgres](docs/install.md#postgres)).
- An approval still open for a change that carries a secret can no longer be used once 0037 blanks it: the agent asks again.
- A repository source is set up only by an install admin now, and syncs while whoever last set it up still is one. A source made by someone who is not an install admin (a workspace admin, an agent) stops syncing after the upgrade, its last error saying so, until an install admin saves it again in Settings → Repository sources; an install admin's own sources, a folder on the server's disk too, sync on with nothing to do.
- A repository source whose https address holds a name or token (`https://token@host/…`) stops syncing, and the address is shown with it blanked, as it is in the source's events of before once the server has started. That token was shown to every member: revoke it at the host, then give the server's git a credential helper for the host, or use an ssh address with the server's key.
- Compose with Postgres: the Compose file no longer holds working passwords. Before upgrading, put the values the install runs with today in `deploy/.env` (the old defaults, if they were never changed); the guide then says how to change them ([install](docs/install.md#docker)).

### Added

- The new-task window takes files and links: the paperclip beside Create (or a paste or a drop on the description) uploads files at once, "Add link" adds a web address, and both show as chips to take off before creating. Create waits for files still uploading. The task is made with them in one change: `task.create` takes `attachments: [{file}]` and `links: [{url, title}]`, and `quadit new` takes `file=PATH` and `link=URL`, each repeatable ([writing](docs/agents.md#writing)). The agent surface is 3.5, only adding.
- An agent can look at the files on its tasks: `quadit download FILE` (the file's id, or the address `quadit show` prints) saves a file in the current folder under its own name, never over another (`out=PATH` names the file to write), and `preview=1` saves the small preview of an image or a clip. It reads only from the server the agent is connected to, through the agent's saved login, and refuses an address on another host. A large file keeps coming as long as bytes arrive; it is given up after a minute with none. Over MCP, the tool `file_view` shows an image or a clip's sheet of stills as a picture, a text file as its text (the start of a long one), and anything else as its details. The skill tells an agent to look at a screenshot, mockup or log on a task before acting on it ([reading](docs/agents.md#reading)). The agent surface is 3.6, only adding.
- MCP tools say whether they only read or may change what is there (`readOnlyHint`, `destructiveHint`), so a client can let reads through without asking.
- Each request gets an id, sent back in `X-Request-Id` (the one a proxy set, when it is a plain one), and has one line in the server's log with its method, route, status, size, time and caller; a failure's line carries the same id. `/metrics` has a histogram of the time requests take (`quadit_http_request_duration_seconds`) ([monitoring](docs/install.md#monitoring)).
- The desktop app carries the licences of the packages it bundles (`THIRD_PARTY_NOTICES` in the app).

### Fixed

- The MCP tool `change` passes on what the server warns about a change (a page edit that took away the words a comment thread was on), says a dry run of a list of changes as what would be accepted instead of as made, and carries an `approval` given beside a list onto each change without its own (each change of a list may also carry its own).
- An open page that missed the events of an edit (its connection back after a while) catches up again: it once took a newer page as read before reading it, and a failed read, or a later edit's event, left it behind for good, where typing could write over another's newer paragraph. It is read again until a read comes, later after each failure (up to 30 seconds apart), and many edits arriving at once read it once.
- A task row that could not read a run again tries twice more, a little later each time, when the server was away or failing for a moment, then waits for the next event about it instead of leaving an error unhandled.
- After the browser once refused to open the offline outbox (private browsing, a storage error, another tab holding an old version), the page tries again on the next change instead of keeping changes in memory only until it is reloaded.
- A task key typed in a page no longer looks itself up after the page is closed.
- The desktop app's update check reads GitHub's releases page after page (five at most) until it finds a desktop release, so one behind many server releases is still found, and a check that fails or finds none keeps the notice it had; its Show log opens only the log of an agent tool it knows.
- The `quadit` command follows a redirect only on the server it is connected to, so its sign-in never goes to another host or port.
- The offline outbox keeps a closed tab's copy of its edits until IndexedDB holds them: an edit for another workspace was lost when the browser refused IndexedDB at that moment.
- The server's log names a failed request by its route, never its path, which could hold an invitation's token.
- A file is attached, on a task, a comment, a decision or a page, only by whoever uploaded it, by an admin who may read every project (unless it is on a page hidden from them), or from a template that holds it: another's upload is answered as not there, so a file's id learned elsewhere does not show it to more people. A template takes only files its maker may attach.
- Emptying the trash no longer stops at a page that was ever a repository's root, and takes with a page the files on its comments, its inbox items, and what was said on it from search. A file a template holds stays, named in it by id or by name. Removing a deleted workspace for good no longer stops at one that had an invitation, nor at one whose agent made one, takes its search entries too, and leaves a workspace brought back meanwhile; one whose check fails says so. A workspace that fails to empty is reported and the others are emptied all the same. The day's emptying is queued once a day, not again on each pass after it ran, and a queued removal of files leaves the bytes a file names again by then.
- An invitation refused at any step (an email that does not match, an inviter who may no longer invite, a database that fails) makes no account and spends no use; a database error is no longer reported as the link being used up. One revoked, run out, or whose maker lost the right while it is accepted admits no one, nor one whose maker now reaches fewer projects than it gives or only reads, and the new account's session is stored with the account, so a failure there spends no use.
- The copy of a SQLite database made before an upgrade is written aside and moved into place whole; one left empty or cut short by a crash is made again at the next start instead of being taken as done. Two processes upgrading one database at once each write a working file of their own, and one that finishes late keeps the good copy already there. A working file a stopped upgrade left is removed at the next start.
- A `secret.key` shorter than a key stops the server at start with an error that says so, instead of being replaced by a new one that no longer opens what the old one sealed. The first one is written whole, and servers starting together on a new data folder all take the one written first, on a file system without hard links too.
- Bringing one task or page back from a backup checks the whole archive first, refuses an archive older than an upgrade that changed rows of its kind, reads only the tables it needs, and indexes only the item brought back. Its files are checked once its rows are in, and put back again if the emptying of the trash took them meanwhile; a page takes no attachment of a task that has the id of the page or of one of its comments.
- A full restore refuses a database that holds anything, not only one with people in it (what a server writes on its own before setup does not count), and replaces the jobs and rate counts a server wrote before it with the archive's. A full restore that cannot rebuild search says so and fails. An older archive that holds one listener twice is restored with the one heard from last. A page brought back from an archive brings the files on its comments. A workspace brought back from the trash is found in search again; bringing back one already back rebuilds its search again, and a full restore rebuilds every workspace's before it reports the ones that failed.
- Pushes and mail have a job queue of their own, so a long backup no longer holds them up. A long job keeps its claim while it runs, only the server that holds a job records how it ended, and with several servers one of them tells of an inbox item. A mail tried again does not push the item again, and a push tried again goes only to the devices it did not reach. A job put off by one server is not run early by another. A server stopped just after sending may send once more on its next try.
- With several servers, a GitHub or repository sync, timed, asked for by hand or by a webhook, runs on one of them at a time; asked for by hand meanwhile, on the same server or another, it says at once that one is under way. A pass that ran past its time records nothing over the pass that took over. A pass stops after 10 minutes (GitHub) or 15 (a repository), so one that ran long is not taken for stopped.
- A panic in background work, a webhook sender or the feed's dispatcher is logged and skipped instead of stopping the server; the dispatcher skips the one event it met it on, and queues none of its webhook deliveries or inbox items rather than some. Work started for a request is cut off when the server stops.
- Reading a sign-in provider's configuration no longer holds up sign-ins through other providers, is done once at a time per provider, and one that failed is tried again on the next sign-in.
- A GitHub sync that finds more than 50 changed pull requests or issues reads on, back to where the last pass stopped, up to 500 of each, instead of passing over all but the newest 50.
- The feed opens to a page's readers only the events since the page was made, not those of a purged page whose id it took. Search entries of the same id in two workspaces no longer write over or remove each other.
- Search on Postgres takes text with any characters (quotes, colons, `&`, `!`) and finds words whatever their accents, as SQLite does. On SQLite a match in the title comes before matches in the text only.
- On SQLite, a write made outside a transaction waits its turn behind a long write instead of failing after ten seconds.
- Files moved from the disk to a cloud store keep their media type, and each is removed from the disk only once its copy is checked whole. A copy is made under a working name and checked before it is put in place, so a file already in the cloud store is never removed by a move. An upload to a cloud store that fails partway leaves nothing there.
- Files written to the local disk, `secret.key` and the copy before an upgrade are synced, with their folder and any folder made for them, before they are kept, so a power cut does not leave one empty or missing.

### Changed

- Faster with many tasks: the web app's starting copy reads no task descriptions and its second part reads only what it brings; a member who sees some projects only gets theirs in bulk; the feed reads the pages shared with its reader once; links to pages by title are found with one indexed read; on Postgres a write locks its workspace without writing it again, and connections are kept between bursts.
- Reindexing after a restore, and emptying the trash, go a page of rows at a time, each in a write of its own, so neither holds up the workspace's other writes for long. A restore loads rows a hundred to a statement.
- Listing files on the local disk, and finding old backup copies, read only the folder asked for.

### Security

- A repository source is set up only by an install admin: a person who runs the install, signed in or with a token of their own that is not read-only or limited to projects. Making a source and changing its settings (address, branch, folder, write mode, which side wins) is refused to anyone else, and to an agent unless an install admin approved the change; a workspace admin still sees, syncs and removes sources, and the settings page says who sets them up. A source syncs while whoever last set it up is still an install admin, and stops, saying an install admin must save it again, when they are not. Its address may lead anywhere the server's git can go, as the people who run it chose; an address, branch or folder starting with `-` (as the folder is stored: `/-docs` too) is refused, `user@[host]:path` is read with its user, git uses no transport but https, http, ssh and file, and a page file is measured before it is read.
- A repository source's https address cannot hold a name or token: it would be shown to every member. Give the server's git a credential for the host, or use an ssh address. One stored before leaves the server blanked everywhere: in the source, in the events of a change of address (the old one too), in an approval asked for, in a refusal and in the server's log, which names the source instead.
- A repository source's events (made, changed, deleted) go only to who may see the page it is under: a private page's source is in its owner's feed and webhooks only.
- Signing in with Google, GitHub or another provider finishes only in the browser that started it, two started at once each finish, and on https its cookie cannot be set by another site of the domain; it goes back only to a page of the app. A provider is connected only from a browser signed in in full, with the same person at the start and the end; in the desktop app, Open in browser opens the same settings page, with Connect, in the system browser. A browser keeps the ties of its three newest sign-ins started, and one cancelled at the provider takes its tie back.
- Checking a password runs a few at a time across the server, each waiting at most 10 seconds for its turn before it is answered 503 with Retry-After, and the confirmations of changing the sign-in address or password, turning codes off and renewing recovery codes are limited per person. The sign-in address changes only from a signed-in browser, not with a token. An invitation link is tried as a new account at most its uses and ten more times an hour, from any address, before a password is hashed. A password reset spends its link only when the new password is set, so one answered 503 can be tried again.
- A person who may only read cannot make a token that writes for an agent they answer for, nor let an MCP client work as it. Revoking a token is a write. The tokens and MCP grants a person made for agents end when they are removed or suspended, or their account is disabled; an MCP grant made as an agent before this release asks its person to let it in once more. A code or refresh is traded, and a token made, only while its person still stands, in one write, and a token for an agent only while its maker may still make it, as they and the agent are then; a refresh that cannot store its new pair keeps the old one. An MCP client cannot make API tokens.
- An MCP client's grant ends 90 days after the person let it in, however often it was renewed, and its last access token ends with it; it is then asked for again.
- Image previews, video stills and pictures of pages are made two at a time, the rest waiting their turn for at most 10 seconds: a picture is then answered 503 with Retry-After, and an upload is kept without its preview. ffmpeg reads only the uploaded file, and only as one of the video containers previews are made of (MP4 and QuickTime, Matroska and WebM, AVI, Ogg, MPEG and MPEG-TS, FLV, WMV/ASF and DV).
- An Orbit import keeps each file in its own folder and refuses one larger than the install takes; an import's reads stop when its request does, and an import reads only an export its admin may see. It stops, saying why, on a page cursor given twice and past 200,000 tasks, 512 MB of their text or 50 GB of files.
- The Postgres Compose file holds no working passwords: it refuses to start until `deploy/.env` gives them ([install](docs/install.md#docker)). The guide makes the file for a new install without overwriting one, and says what an existing install puts there and how to change each value.
- The CSV exports, the audit log's and a database page's in a workspace export, give spreadsheets text, never a formula to run, full-width `＝ ＋ － ＠` and a line break first included; titles and column names too, while numbers stay numbers.
- `/metrics` without a token is limited per address like the other calls that need no sign-in, and the metrics token is stored encrypted and never shown in the settings or the audit log. One kept from before is encrypted when the server starts; one that does not decrypt (sealed with another install's secret) lets nobody in; saving the settings with the token still masked keeps the one stored. A made-up HTTP method is counted as OTHER, and a slow reader of `/metrics` holds up no other request. The token endpoint for MCP clients and GitHub's webhook are limited per address too.
- Every server lets go of a connection idle between requests, and a request anyone may send (a sign-in, a passkey's answer, an OAuth form, GitHub's webhook) is read whole within 10 seconds, before anything else.
- Where the install requires two steps, a person's last passkey cannot be removed when it is their only second step, even by two removals at once; nor can the last passkey or connected account of a person without a password.
- Someone whose authenticator app's secret no longer decrypts (a moved install) signs in with a recovery code, and with one turns two-step off and sets the app up again.
- An MCP client is sent back only to an https address, to one on the person's own computer (`http://localhost`, `127.0.0.1` or `[::1]`), or to an app's own scheme (as Cursor's `cursor://…`), which must use PKCE with S256 (a challenge and a verifier of the shapes RFC 7636 gives); `javascript:`, `data:`, `file:` and the like, a scheme the system itself answers (`ms-…`, `mailto:`, `shell:`, `smb:`, `ssh:` and others), an address with a fragment or a name in it, are refused.
- A person has push notifications on in at most 20 browsers; a new one past that forgets the oldest, and a notification goes to the newest 20 only, also for an account that had more.
- Webhook secrets and GitHub integrations' webhook secrets are stored encrypted with the install's secret (migration 0037 marks the ones there, and the server encrypts them when it starts, writing only a value it read). A GitHub integration's secret has its own column, so a sync never writes it back. The vault blanks a secret in URL-safe and unpadded base64 too.
- A secret in an approval's arguments (a webhook's secret, a vault `secret.set` value) is kept only as a keyed digest: the decision, its events and the audit log never hold it, and the change approved must carry the same secret, however its JSON spells it; an argument named twice in different cases is refused. An approval shows its change's other arguments as they are. The audit log blanks secret arguments whatever their case. A change that carries a secret is remembered, for its retries, by a keyed hash. An approval cannot be asked for opening or changing another decision: ask for the change itself. Restoring one task from an archive brings back no secret an approval kept.

## [0.11.0] - 2026-12-01

The server upgrades its database when it starts (migrations 0035 and 0036), copying it first. 0036 adds the workspace's own emoji. 0035 gives epics a priority and lets comments, links and inbox items be on an epic; on SQLite it makes the comments and links tables again, with every row kept. The events of epics and their milestones, which were the project's, become the epic's own timeline (`scope_type: epic`).

### Added

- Epics come closer to Linear's projects ([epics](docs/agents.md#epics)):
  - Whoever follows an epic hears of the epic itself, not only of its tasks: a change to its state, start or target date or lead, and a milestone added, removed or moved, as one inbox item per change saying what (`epic_changed`), and its comments. Whoever made the change does not.
  - Comments on an epic, with mentions, replies, files, resolving and deleting as on a task (`comment.create {epic, body}`, `quadit comment epic=NAME TEXT`), and its history newest first (`GET /epics/{ref}/activity`): its own changes, its milestones', and its comments and links.
  - Resources on an epic: links to a url or a page (`link.set {epic, kind: url|doc}`). A task's context pack carries its epic's resources.
  - Its progress over time (`GET /epics/{ref}/chart`): scope, started and done day by day, in tasks and points, shaped like a cycle's chart, which now also counts started.
  - A priority, as a task's (`epic.create` and `epic.update` take `priority`, 0 to 4 or its name).
  - One read for agents: `quadit epic NAME|ID` and the MCP tool `epic` give its state, priority, lead, dates, description, progress, milestones with the next one marked, open tasks, resources and last comments.
- The epic page shows all of it: priority, colour and icon (picked on the page and in its dialog, and shown on the epics list, the timeline and the epic's mark on task rows), its resources, its progress chart, a description for each milestone, the next milestone marked (here and on the timeline), and its comments and changes in one feed. Milestone diamonds on the timeline are dragged, or moved with the arrow keys, to change their dates.
- An epic on a task row is a link to the epic's page, with a card about it on hover: its state, dates, progress and lead.
- A project has a page of its own, opened from its name in the sidebar: its description and lead, its epics with progress and risk, the current cycle, what waits on you and on its agents, its people and agents, its docs and what changed lately. A project's pages fold away under its name, and a "…" menu beside it has its settings and its link.
- A project's settings open among its own pages (`/p/KEY/settings`) for those who may change it, from its page or its "…" menu; Settings → Projects still leads to them.
- A project's icon is an emoji, picked from the emoji grid in its settings; its mark shows the emoji, or the key's letters on its colour without one.
- The workspace's own emoji: images (PNG, JPEG, GIF or WebP, up to 512 KB) uploaded once, in the Custom section of every emoji picker or in Settings → Emoji, and used as the icon of a project, an epic or a page (`:name:` in an icon). Any member may add one; whoever added it or an admin may delete it, and what used it falls back.
- Epic, milestone and project descriptions offer the @ menu and `[[` page links, as a task's does.
- An agent whose responsible person is an admin or the owner may change a project's name, icon, colour, description and lead (`project.update`), as its person could; its key, settings, archiving and deletion stay with admins ([projects](docs/agents.md#projects)). The right ends when the person is suspended, removed or no longer an admin.
- `quadit emoji` lists the workspace's own emoji, and `quadit emoji add NAME FILE` uploads an image and adds it as one, for an icon given as `:NAME:` ([projects](docs/agents.md#projects)).
- The agent surface goes from 3.1 to 3.4, only adding: the epic reads, `quadit epic` and the MCP tool `epic`; the `epic` and `priority` arguments; the workspace's own emoji (`emoji.create`, `emoji.delete`, `emoji.restore`, and icons given as `emoji:ID` or `:name:`); and `quadit emoji`. `link.set` no longer requires `task` (it takes `task` or `epic`).
- Import from Jira: the CSV that Jira Cloud exports from a search (••• → Export → Export Excel CSV; all fields brings the comments), in Settings → Import or with `quadit import jira FILE.csv project=KEY`. Issues keep their number when it is free, summary, status (its category from Jira's status category, or from the name: Done, Closed and Resolved are done), priority, assignee, labels, due date and story points, and their descriptions and comments come as Markdown (headings, bold, italic, code, lists and links; the rest of Jira's markup stays as text), each comment with its writer's name and date. An epic becomes an epic here, with the issues under it or by itself; a story whose epic was left out of the export goes into an epic named after it (Parent summary); a sub-task stays under its parent. Not brought over: attachments, sprints, components, links between issues, when each issue was made and resolved, and an epic's own description, comments and status. A priority that is not one of Jira's own in English (Highest to Lowest) comes in as none, and the import's notes name it. A date in a format the import does not read (another language's month names), or a file with no Summary column, stops the import and says what to do. Known limits: two epics with the same title become one epic here; two Jira sites imported into one workspace can take each other's issues of the same key, since the export does not say which site it came from; and, as with every CSV import, a description whose quotes are not closed can take in the rows after it.

### Fixed

- Ctrl+N and Ctrl+P move through the command palette's list, as in every other picker.
- The Agents page: a run's line no longer runs out of its card, cards take a second and third column only when they fit, an agent's last action reads as words ("commented on SVA-63") rather than a change's name, and Stop running is a button as Run by Quadit is.
- A request held open on the feed, and an agent's listen, check access again after reading, so nothing written after a member was suspended, a token revoked or a scope narrowed goes out; a database error while checking asks the client to try again rather than ending its access.
- A helper made for a task answers to whoever made it (or to the person its agent maker answers to) and can name nobody else; it is made only for a task in a project its maker reaches; its maker gets it a token only when it answers so. One made earlier that names someone else keeps running but gets no new token from its maker.
- `project.update` in a project out of reach is refused even when it would change nothing, and a project key that matches nothing suggests only the projects in reach. A project's lead must be a member who may read it.
- Over MCP, `for` given with a list of changes holds each of them to that member, as it does a single change; it was dropped.
- Pages keep more of the Markdown agents write when it is read and written back: code in a list item no longer gains indentation on every save; hard breaks, table column alignment and link titles are kept; a code block written indented is read as code; and a second paragraph in a list item stays a paragraph. After this upgrade, a page synced with a repository whose Markdown is now written differently (`*` lists as `-`, aligned table columns, a paragraph under a list item, a link title the page never kept) is written to its file once, at the next sync; the change shows in the repository's history.

## [0.10.0] - 2026-11-28

The server upgrades its database when it starts (migrations 0033 and 0034), copying it first; `quadit upgrade --undo` goes back ([upgrades](docs/install.md#upgrades)). 0034 records when each webhook and rule was made (see Fixed). 0033 makes every status of the type waiting an ordinary started status, with its name, colour and place kept; no task moves. What named the type elsewhere is rewritten:

- A template's status, and a GitHub integration's `on_open` and `on_merge`, that said `waiting` say `started`, except on a row of one project that has a status called Waiting, which it meant and still means.
- A rule on a move into the type (`to_category: waiting`) is set to started and turned off, for an admin to look at again.
- The feed's events of statuses say started.

Saved views are left as they are. One that filtered on the Waiting type (`category: waiting`, or a status word `waiting` where no status is called Waiting) shows a note and drops that part of its filter when it is opened, like a filter on a deleted status, and the web app offers to save it without; edit such a view to name the statuses you want.

Everything that already asked for started now takes in the statuses that were waiting too: an active rule on a move into started fires on a move into one of them, and a saved view, a list or a count of started tasks includes their tasks.

### Added

- One tool on one computer can be an agent in several workspaces, on one server or several, at once: a chat in each project's folder works in its own ([several workspaces](docs/agents.md#several-workspaces)). `quadit login` in another workspace keeps the tool's login and adds the new one beside it (`claude-acme.json`), after asking the first login's own server which workspace it is in; `quadit use acme [project=WEB]` ties a folder to a workspace; `quadit logout [--workspace=W] [--revoke=TOKEN_ID]` takes one away. A command works in the workspace `--workspace=` names, else the folder's, else the tool's only one; among several it sends nothing and lists them. The lines `quadit wait`, `quadit listen` and a run's prompt print carry `--workspace=<id>`; the runner and a companion pass the workspace to what they start (`QUADIT_WORKSPACE`); `quadit run add` ties its folder, and `quadit run remove` takes `workspace=`. A tool with one login works as before. The skill asks once which workspace in a folder tied to none, offers to tie it, and names another only on the person's own words. MCP stays with one workspace per tool for now.
- `scripts/agent-workspaces-check.sh claude|codex` checks by hand, with the real tool and the skill under test, one tool in two workspaces at once: a folder tied to none asks which, two chats each listen and answer in their own, a logout stops only its chat, and a companion listens in one while a chat listens in the other.
- The agent surface is 3.1: `quadit login`, `logout` and `use`, and `--workspace=` on every command, are added to it, nothing removed; `quadit version` says `(agent surface 3.1)`, which the desktop app reads before it gives a tool a login in a second workspace.
- The connect-code line says its workspace (`Connect to Quadit K7PQ2M in Personal`), and the agent sends the code to that workspace's server alone (`quadit connect K7PQ2M --workspace=Personal`); the line that has an agent listen says it too (“listen to Quadit for SVA in Personal”).
- In the desktop app, a tool connected in one workspace offers **Connect here as well** on the Connect agents window of another, with the same agent name made for it there, then asks which folders work in that workspace; **Disconnect from** a workspace takes only that one away, and stops only its runs.
- Page comments as Notion has them: a button beside the block under the pointer starts a thread on it; threads sit in the margin level with their words when the window has room (the text narrows for them), as a count beside the block when it has not, and in a sheet from the bottom on a phone; the page's own discussion is under its title; the header's Discussions lists every thread, and See all opens them in a pane. Page comments take files by paperclip, paste or drop, and keep an unsent draft per person.
- One `@` menu in every comment box offers people, tasks and pages in sections; a task's comment box has the paperclip, `@` and send buttons of the page's.
- Picking yourself in a filter (Assignee, Waiting on) is "Me" in the list, and the page's address and a view saved from it say `me`: a shared view shows each person their own. Views saved before with your name keep it.

### Changed

- A new project, the Getting started samples among them, starts with Backlog, Todo, In Progress, Done and Canceled: there is no Waiting status.
- An import makes a status named like waiting, blocked or on hold (Orbit's "Waiting on you" among them) a started status, with its name.

### Removed

- **Breaking for API users:** the status type `waiting` is gone. The types are `backlog`, `unstarted`, `started`, `done` and `canceled`, as in Linear; who a task waits on stays its `waiting_on`. `category=waiting` (the task list, the feed, saving a view, `quadit tasks`, the MCP `tasks` tool), `status.create` and `status.update` with `"category": "waiting"`, and a rule's `"match": {"to_category": "waiting"}` are refused as `invalid`, with the types allowed. A status word `waiting` (`status=waiting`) names only a status called that. The agent surface is 3.0 for this, and 3.1 with the commands added above.

### Fixed

- A card dragged with the mouse on a board never landed in another column, and dragging between two columns could flip back and forth until the page failed (React error #185). It goes to the column under the pointer.
- A webhook or a rule made while the server was still catching up on changes just made (a long batch, a busy server) could be sent those earlier events, or act on them. Each hears only what happens after it is made: migration 0034 keeps the feed's position it was made at.
- The desktop app never said a newer version was out: every desktop build so far is a pre-release, which the check skipped, and it read 0.1.0-beta.14 and 0.1.0-beta.15 as the same version. A beta now hears of newer betas and of releases, a release only of releases, and versions are ordered as Semantic Versioning orders them. An app before this fix still says nothing: install the newer one by hand once.

## [0.9.0] - 2026-11-27

The server upgrades its database when it starts (migrations 0031 and 0032), copying it first; `quadit upgrade --undo` goes back ([upgrades](docs/install.md#upgrades)). It changes the feed's older events: an estimate cleared, or set where there was none, said that none as 0, and now says it as `null`, as the feed does from this version on. And a comment deleted before no longer mentions what its text named: a task stops listing a page only that comment named.

### Added

- Estimates as Linear has them. A project that estimates picks a scale in its settings: Fibonacci (1, 2, 3, 5, 8), Exponential (1, 2, 4, 8, 16), Linear (1 to 5), T-shirt sizes (XS, S, M, L, XL, which count 1, 2, 3, 5 and 8 points) or any whole number; the extended scale adds two more values (13 and 21, 32 and 64, 6 and 7, XXL and XXXL). Turning estimates on starts on Fibonacci. A task's estimate is then one of the scale's values, and anything else is refused with the values in the project's words ("this project estimates in 1, 2, 3, 5 or 8 points"); estimates already stored stay when the scale changes. The project settings are `estimate_scale`, `estimate_extended`, `estimate_zero` and `estimate_ignore_unestimated`.
- Zero estimates: where a project allows them, 0 is an estimate of its own, apart from none (`"estimate": 0` on the task; no `estimate` is none, and `null` clears it). Elsewhere a 0 sent clears the estimate, as before. On `task.create`, an estimate left out is the template's, applied as it is (a template may keep an explicit 0), or none without one; `null` is none, whatever the template says.
- An estimate may be given as a T-shirt size in any change (`"estimate": "M"`, `quadit update SVA-12 estimate=M`); it stands for its number of points on every project, and answers always carry the number. A number written as text is digits only (`"5"`, not `"+5"`). `quadit … estimate=none` clears one.
- Tasks are asked for by estimate: `estimate=5,8`, `estimate=M` or `estimate=none`, in the task list, the feed, saved views, `quadit tasks` and the MCP `tasks` tool.
- `quadit layout KEY` (and `GET /projects/{key}/layout`) says what estimates the project takes and what a 0 does there, and the text for agents says a task's estimate with its unit: `estimate: 3 points`, `estimate: M (3 points)` on a T-shirt project, and `estimate: 0 points` for a zero estimate.
- A page is linked in a comment, a description, a result or a decision as `[Title](doc:PAGE_ID)`, and the web app shows it, like `doc:PAGE_ID`, `[[Title]]` and a link to the page's address, as the page: its icon and its title as it is now, opening it in one click; one the reader may not see, or in the trash, stays its written words. Typing `[[` in any box that offers `@` offers the pages by title, and writes the link. `quadit write new` prints the link to the page it made, and the text agents read follows a page named by id with its title (`doc:ID ("Title")`).
- `quadit show KEY` lists every page the task and a page point at each other through, each once, as the context pack does: one linked, one mentioned in the task's text or comments, one that mentions the task. The task's JSON has them as `pages`.
- The Linear import reads an estimate that is a T-shirt size, and an import keeps every estimate as it was there, on the project's scale or not (`task.create`'s `keep_estimate`, for admins, who alone import).

### Changed

- Every date in the web app (a task's due date, a cycle's, an epic's and a milestone's, the audit log's and a database's) is picked in a date picker of the app's own, in place of the browser's: type a day in words ("fri", "next week", "in 3 days", "dec 5"), pick one of the days offered (today, tomorrow, the end of the week, next week, in two weeks, and the end of the cycle or the epic's target where there is one), or pick it in the month, where today and the current cycle's days are marked.
- Points follow Linear's rule everywhere they are added up (a cycle's chart, an epic's progress): a task counts its estimate, and a task without one counts 1 point, or 0 where the project's settings say so. In a project that already had estimates on, its tasks without an estimate now count 1 each, so its cycles' and epics' points go up. A project that does not estimate counts each task as 1. An epic's progress has `points` and `points_done`, 0 included, when one of its tasks is in a project that estimates, and neither otherwise.

### Fixed

- A comment on a private page told a member it mentioned, or one who followed the page, of the comment and the page's title, even when the page was not shared with them. Only those who may see the page are told now.
- A deleted comment went on mentioning what its text named: a task listed a page only that comment named, and a page listed the task. Deleting a comment takes its mentions away, and the upgrade takes away those of comments deleted before.
- A task's `links` (`quadit show KEY --json`, the MCP `task` tool) named a linked page that was in the trash, with its title; it is left out now, as it is of the task's pages.

## [0.8.0] - 2026-11-26

Windows support is new in this release. It was checked by automated tests on Windows: the server's and the command's tests, the desktop app's, and the app end to end (set up on this computer, Connect, and a run Quadit starts), with stand-in agents. Nobody has run it on a person's own Windows computer yet, the real Claude Code and Codex were not run on Windows, and the Windows installer is not signed, so SmartScreen warns when it is opened.

### Added

- The server and the `quadit` command run on Windows 10 and 11. Each release has `quadit_windows_amd64.zip` and `quadit_windows_arm64.zip`, with `quadit.exe` inside; there is no install script, Homebrew or package for Windows. Login files are kept in `%APPDATA%\quadit\`, each kept to its owner by its access list. With the app quit, a login the app made starts it by the path the login records, as on Linux. Pictures of pages use Chrome where its installer puts it, else Edge.
- The desktop app does on Windows what it does on macOS and Linux. Set up on this computer runs the `quadit.exe` the app carries, with its data in `%APPDATA%\Quadit\server`. Connect puts `quadit` on the PATH by adding the folder of the app's `quadit.exe` to the person's own PATH (`HKEY_CURRENT_USER\Environment`), shown in the plan and taken out by Disconnect; a terminal opened afterwards finds it, and nothing needs an administrator. It offers Claude Code, Codex, Gemini CLI, Cursor, pi and GitHub Copilot CLI there, and allows Claude Code `PowerShell(quadit *)` besides `Bash(quadit:*)`. Run by Quadit and `quadit run` work there for Claude Code and Codex.
- What differs on Windows. Antigravity CLI and opencode are not offered yet, since where they keep their settings there is not confirmed; their cards say so. Only agents installed for Windows are found: an agent inside WSL is not, and someone who works inside WSL installs the Linux `quadit` there and runs everything inside WSL. Stop ends a run at once, with everything the program started, since Windows has no way to ask Claude Code or Codex to stop first. `quadit run` also refuses a whole drive (`D:\`) and Windows' system folders, refuses a program installed as a `.cmd` file (as npm installs Claude Code and Codex) in a network folder (`\\server\share\…`) and says what to do instead (the program's own `.exe`, or a drive letter mapped to the share), and does not start a `.cmd` program whose path, or the path of the runner's files, holds a `%`. The computer is kept from idle sleep during a run, as on macOS. Continue in a terminal on a run on Windows is a line for PowerShell.
- The skill gives a companion's command for PowerShell on Windows, which hands the item to the agent's program on its standard input, not in its arguments.

### Fixed

- When the disk was slow, the last lines a program wrote before its run ended could be lost; if one of them showed that the agent had begun work, the run could be started again from the beginning.
- In the desktop app's list of servers, the question that asks before a server is removed could vanish when the list was drawn again, and keyboard focus was lost then; both are kept now.
- Webhooks: a webhook with many events to receive held up the others, since each delivery was a write of its own; a batch of events handled again (after a wake-up could not be queued, or when the server stopped before it recorded how far it got) sent deliveries already made a second time. Both are fixed, and a webhook hears its events in order.
- The runner's `status.json` is no longer forced to the disk at every change.

## [0.7.0] - 2026-11-24

The server upgrades its database when it starts (migrations 0026 to 0030), copying it first; `quadit upgrade --undo` goes back ([upgrades](docs/install.md#upgrades)). What the upgrade changes in your data is said with each change below: agents' follows of tasks, epics and pages end, the inbox items of questions already answered or taken back are read, and the questions and waits left on done and canceled tasks are settled.

### Added

- Quadit runs the agent for a task, for Claude Code and Codex, on macOS and Linux. `quadit run` on a person's computer holds one agent's listener of one project for each entry of its registry (`runner.json`, beside the login files) and, for each inbox item from the agent's responsible person or that person's other agents, starts the program in the project's folder with full access, gives it the items on standard input, and records the run on the task. Later items of the task go on in the same program session, and each prompt names the agent's responsible person as the server has it then; an item that comes during a run becomes the next run; one run at a time in a folder. `quadit run add`, `remove`, `list` and `machine` keep the registry (`add` checks the login, the project, the folder and the program); `quadit run --secret …` is unchanged. A runner whose server does not answer yet, as when the app starts both, tries again within seconds and says the server is not answering.
- Guards for runs: one run per folder; a program that prints nothing for 30 minutes of awake time is stopped, and `max_minutes=` limits a run's time; at most 4 runs started by agents per task and 12 per entry in an hour; runs started by agents on a task held after two that changed nothing on it; a usage limit pauses every entry of the agent on the computer until it resets, and a signed-out program pauses its entry until it is signed in, and the item runs again after; a failure is tried again only before the program did any work. A run's states, its end, its comment and its acknowledgment are kept on the computer until the server takes them, so a crash or a server away loses none of them and starts nothing twice; steps not yet kept when the runner crashes are lost.
- The server decides which inbox items start a run: an assignment, a mention on a task, a hand-off, a question asked of the agent, an answer to its question, a reply in its thread, or a comment for it, when its author is the agent's responsible person or one of their agents. Only a change its author applied in person starts one: an item made by a rule, or written in someone's name by a sync with GitHub or a repository, a saved view's news or a job, never does, nor a status change, nor a comment the agent hears only because it follows the task. A helper agent counts as the owner's only when the owner, or one of the owner's agents, made it. Another member's item is recorded on the task as Not started, saying why. `GET /listen` gives each item's `wake` (`run`, `ack` or `refuse`, and why); inbox items carry `addressed`, and an item about a decision its id (`item.decision`, also on `/inbox` and `/my-work`).
- A task's Agent sessions show each run with its computer and its state (Waiting, Working, Done, Waiting for an answer, Failed, Stopped, Not started), and, for a run that waits, did not start or failed, why and what to do. An opened run says under Started by what started it as a person would (`@ann commented: "check this out"`) and under What it did: the agent's own short messages on the way, its tools with the program's description of each call, and commands that say nothing folded into one line ("Ran 5 commands"); never a command line, and never a step as JSON. Any member who may change the task can stop a run (`session.stop`), on the task or from the desktop app's menu-bar panel. On the newest ended run, the agent's responsible person can copy the command that continues its session in a terminal on that computer.
- Under the comment box, for each agent the draft reaches that a computer runs, the line says what will happen: it starts now on that computer, it comes next in the same session (the agent works on this task now), it is queued, it starts when the computer is back, it is paused and why, or it will not start and why. The assignee picker says it in a few words. `GET /tasks/{key}/run-outlook` answers it.
- When an agent wrote nothing on the task during a run, the program's last message is posted as its comment, marked "From the run's last message" (`comment.create`'s `session`, `comments.session_id`); it makes no mention items.
- Settings → Agents says what runs an agent ("Runs SVA on Aram's MacBook Pro, in ~/devel/game, with Claude Code") and whether it is ready, working on a task, paused and why, offline, or set aside while a chat listens; the Agents page's cards say it too (below). `GET /listening`, `GET /agents`, `GET /agents/connection` and the dashboard's agents carry `runner` for such a listener, and `quadit listening` names it ("SVA: Quadit's runner on Aram's MacBook Pro listens"); `DELETE /listening/{key}/runner` lets a computer's runner go; `GET /me` carries `workspace.id`.
- The Agents page's cards read as the desktop app's cards for the same agents, in the same words: Connected or Not connected, the program and the computer it lives on ("Claude Code on Aram's MacBook Pro"), a line for each thing that hears it ("Listening to Samurai vs Aliens, from a chat", a webhook, or a project Quadit runs: "Runs SVA in ~/devel/game. Ready.", or "Quadit runs SVA on Aram's Mac mini." for another computer), and the one thing to do about its state: Connect, `listen to Quadit` with Copy, Run by Quadit…, or Stop running. Each card's menu has Settings, in the app Disconnect from this computer, and for an admin Remove agent. One Add an agent button opens Connect agents in the app, and the dialog that creates an agent in a browser. In the app, a card's button opens Connect agents as a sheet of that one agent over the page, titled with its name and handle.
- The desktop app's Run by Quadit, on the card of a connected Claude Code or Codex that works with an agent's own login, for any server: pick one of the agent's projects and its folder; before Start running the form says which tasks that already wait on the agent it starts at once ("Starts now on SVA-12 Boss fight."), and then the app runs its own `quadit run` and shows what each entry does, with Stop running and Show log. Before anything starts, the card says the program runs there with full access, as you, and whose words start it.
- The skill's "Started by Quadit": an agent Quadit started works for the person its prompt names and their agents, reads a task new to its session first, does the work in the folder, asks every open question at once as decisions with options and ends its turn, ends each run with one result or one comment, commits or pushes only when that person asks, and knows that what it writes between its actions is shown on the task.
- `scripts/agent-run-check.sh claude|codex` checks runs by hand with the real program on a throwaway server, one PASS or FAIL line per step. The reading of both programs' output is tested against real output of Claude Code 2.1.331 and Codex 0.170.0.
- A runner's entry pauses when the program's own settings, the user's or the project folder's, could make it work as another Quadit login.
- A runner set up for a project takes what already waits on the agent there: a task assigned to it, a hand-off, or a comment for it, from before the runner, starts a run when the item is still unread and addressed to the agent, its task is open (and still assigned to the agent, or still waiting on it), its comment was not deleted, no run took it, and the agent did nothing on the task in person between it and the runner's start. Everything else from before is acknowledged without a run (`wake` `ack`, why `before`), and the runner reads from just before the oldest item that waits, or from the present; removed again before it took them, it leaves them unread in the inbox. The items that wait on one task are one run, and a run stopped at a usage limit goes on with its item. `quadit run waiting login=PATH project=KEY` and `GET /listening/{key}/waiting` say, without changing anything, which tasks a runner set up now would start.
- A question can be settled without an answer, as no longer needed (`not_needed`). `decision.close {id, note}` and `quadit close DECISION_ID "…"` close an open or sent-back question and keep it in the history with who closed it, when and why, for its asker, the one asked, the asking agent's responsible person or an admin; the asker hears of it (`not_needed`), and an agent is started by it only when the closer wrote a note; the skill has an agent close its own question when a person's comment makes it moot. On the task, No longer needed sits under the question, with an optional line saying why; the question then says who marked it so. A question sent back reads as waiting on its asker ("Waiting on @iris to ask again or carry on.").
- A task that waits on you, with no question on it asked of you, says so at its top: who handed it to you and what they said, with Looks good (it stops waiting on you, then offers to mark the task done), Reply (opens the comment box, set to hand the task back to whoever handed it to you) and Not waiting on me (it only stops waiting on you).
- The inbox has two tabs: Needs you, for what was meant for you (you were asked, assigned, handed the task, mentioned or replied to, or the comment was on your own task), and Updates, for what you hear because you follow something. Each tab has its own Mark all read, which marks the whole tab. The sidebar's number counts only the unread items that need you, with a dot for unread updates. A task or a page shown on screen for a second marks your unread items about it read; flipping through a list marks nothing. Inbox items made before this version, of the types made only for their member (assigned, mentioned, handed, asked, answered, found unclear, replied to), count as addressed.

### Changed

- Acting on something reads its inbox items. A comment, a reply, a result or an answer a member posts on a task marks read their own unread items of that task from before it, for people and agents alike (only a write made in person: not one a rule, a sync or a job makes in their name). A question answered or taken back marks read the items that asked it (`decision_asked`, `unclear`); the asker's item of the answer stays unread. The page hears it as it hears `notification.read`. Undoing the comment or the answer does not make the items unread again. The upgrade marks read the items of questions already answered or taken back (at the answer's time), and nothing else. `notification.read` with `all` takes `addressed` to mark one group only (the items meant for you, or the others).
- Agent sessions have the states `waiting` and `not_started` besides `running`, `done`, `failed` and `stopped`, a `reason`, and what a runner records of a run (its program and program session, the computer, the folder's label, when the program took the prompt, a stop asked for). A task shows `running` as "Working". A run Quadit's runner records never leaves an ended state; a session an agent records itself works as before.
- A `session.updated` event carries the steps and links an update added in `data.appended`, instead of the whole list in `changes`, so a reader of the feed or a webhook appends them to its copy. A run Quadit's runner records keeps its newest 200 steps.
- The skill: in a run Quadit started, only what the person the prompt names, or their agents, ask is work to do.
- The desktop app's Disconnect first removes what Quadit runs for that agent, and stops while the server has not yet been told how the last run ended.
- An agent follows a task or a page only when it chooses to (`watch.set`). Commenting, being mentioned, being assigned, taking a task or asking a question there still makes a person follow it, but no longer an agent. The upgrade ends the follows of tasks, epics and pages agents already had, which cannot be told apart from chosen ones, so an upgraded workspace wakes its agents as a new one does; an agent that had chosen to follow one of them follows it again with `quadit do watch.set '{"type": "task", "subject": "SVA-12"}'` (or `epic`, `doc`).
- `mine=1` on the feed covers the tasks you are assigned, that wait on you, that mention you or that you follow, written out rather than taken from following, so an agent's own tasks stay in it.
- The wake prompt `quadit help listen` gives is "Handle it with the quadit skill: answer where you were asked, and write nothing when it asks nothing of you."
- The skill: an agent woken for an item that asks nothing of it (for someone else, or another agent's remark with no question for it) writes nothing, and takes as a request only a comment that asks something of it; it writes `@handle` only to ask that member for something, and a member's name without `@` to speak of them.
- The line under a task's comment box follows the draft: it speaks of each agent the comment would reach (those it mentions, the one it hands the task to, and the task's own agent when it mentions nobody), in a few words each when there are several.
- A task done or canceled settles its open and sent-back questions and waits on nobody; a question sent back is settled when its asker asks again or posts a result; a hand-off on a closed task leaves it waiting on nobody. The upgrade settles the questions left open or sent back on done and canceled tasks, and stops those tasks waiting.
- The number beside the desktop app's menu-bar icon, and on the Dock, counts what waits on you: the questions asked of you, the tasks that wait on you, and the runs of your agents that failed or did not start in the last day. Unread inbox items no longer count. The panel the icon opens says the same first, under Waiting on you, with a question's answer buttons; then Working now, the runs open now with Stop where you may stop them; then each agent with the first line of its card.
- The Decisions page's State filter is Waiting on you, Waiting on others or Settled, in place of Open, Answered and Sent back; a question sent back waits on its asker, and one no longer needed is settled. Answered by counts and filters only questions that were answered, not those closed.

### Fixed

- Opening the desktop app when it runs without a window (started at login, or in the background by the `quadit` command) shows the workspace that was open, or the only server's, instead of the list of servers.
- Agents no longer answer what was asked of another. A comment that mentions members wakes, among agents, only those it mentions: not the agent the task is assigned to or waits on, nor the agents who wrote earlier in its thread. An agent's comment reaches another agent only by mentioning it or handing it the task, not through a thread they both wrote in; a reply still reaches the agent that asked its author by mention earlier in that thread, so the one who asked hears the answer, and its thanks do not wake the one it asked. On a task given to one agent, with two more asked in turn by name, each question now wakes only the agent it names. What people are told is unchanged.

## [0.6.0] - 2026-11-23

### Added

- Listening by project: `quadit wait project=KEY` and `quadit listen project=KEY` listen to one project, and the lines `wait` prints keep it. One session listens to each project at a time, and one to everything else; a project once listened to by itself keeps its items for its next listener instead of handing them to everything, until `quadit listening forget project=KEY` (`DELETE /listening/{key}`) gives them back. `quadit listening` says what listens to each project and what everything leaves out; against an older server, a wait with `project=` stops and says to listen without it.
- `GET /agents/connection`, `GET /agents` and the dashboard's agents carry `listeners` (`[{project_id, project, by, last_heard, live}]`), `listening_projects` and `listening_outside_projects`.
- The skill picks what a chat listens to: the project the person named, else the one the repository's instruction file for agents names, else everything when the agent has one project or none, else it asks once, with everything as a choice.

### Changed

- Where a place is about one project, listening means listening to that project: under a task's comment box an agent that listens only to other projects says so, with “listen to Quadit for KEY”, and a not-listening agent's line names the project when the agent may work in several (with one, plain “listen to Quadit” has it listen to everything); a task's assignee and waiting-on pickers mark who listens to its project. The Agents page, an agent's page in Settings and the app's cards say what each listener listens to and from what ("Listening to Samurai vs Aliens, from a chat"), a webhook that pushes, and, in Settings, a project whose listener stopped and whose items wait.
- A listening card in the app says how what listens stops (a chat when told, a companion with Ctrl-C) and how to add another project; the steps above the cards say the agent asks which project when it cannot tell.
- The desktop app no longer starts connected agents by itself to answer what comes in: an agent answers what is written in Quadit from a chat told to listen ("listen to Quadit"). Connect still proves the connection by itself, running the agent's program once to give its connect code back for the server on this computer; the plan says so where that run has its checks off.
- Connect agents and the first run's tools step say the two steps above the cards: connect an agent here, then write `listen to Quadit` in its chat, in your project's folder, the recommended way; without listening it sees what waits when asked in a chat ("check Quadit"). Connect agents also names the other ways: MCP (under More options), which cannot listen, a companion command, and a webhook.
- A connected card that is not listening shows the line to write, `listen to Quadit`, with Copy, as its main step, and how its chat listens: in the background for Claude Code and Antigravity CLI, keeping the chat busy for Codex. Listening, it says what the agent answers, that one chat listens to a project (or to everything) at a time, and how to stop it. An agent connected by MCP alone says it cannot listen.
- Under a task's comment box, in the Agents page and in Settings → Agents, an agent that is connected and not listening names the line that has it listen.
- What people read says the agent's name, or "agent", instead of "a tool"; "AI tools" is kept for the programs found on the computer. A connect code's field is "Runs in".
- The folded sidebar takes the page's colour and has no line between it and the page; the colour and the line fade with the width as it folds and opens.

## [0.5.0] - 2026-11-23

### Added

- A text file among a task's, a comment's or a question's files opens in the viewer instead of downloading, one after another with the pictures and videos: Markdown rendered by the renderer comments use (raw HTML in it shown as text, javascript: links emptied), with Rendered and Source, and as its source when it is over 100,000 characters; logs, JSON, CSV, YAML, XML, source code and anything served as text as written, wrapped; an HTML or SVG file as its source, never drawn. Up to the first 1 MB is shown, and the viewer says when it cut the rest; text is read as UTF-8, or as UTF-16 when it starts with its byte-order mark; a file whose bytes are not text says it cannot be shown. The viewer names the file and always has Download, pictures and videos included.
- `quadit listening` (`GET /listening`) says whether something listens as you, what, and when it was last heard, without taking the lease. A listener says what it is when it takes the lease ("a chat", "a companion", or what `quadit listen by=` says), and a session refused because another listens is told what does.
- `quadit listen` takes `limit=SECONDS` (a longer run is killed, with what it started), `tries=N` (an item whose runs keep failing is given up, and stays unread in the inbox) and `events=PATH` (each run, each item given up and a refusal, one JSON line each, on a channel the command's output cannot reach); without them it runs as before. It gives its command, beside the item's line (`QUADIT_EVENT`, unchanged), what `quadit wait` prints for it in `QUADIT_ITEM`, the answer line included, and renews its lease every minute while the command runs.
- `quadit help listen`: waiting in a chat, in the background, and with a companion.
- Members of a workspace are told apart by colour: a member's tint is chosen when it joins, as the one its workspace's members use least, and kept (a member who comes back gets theirs again), so the first eight members all differ; members there already get theirs in the order they joined. The eight tints are set apart in hue, each with white letters at a contrast of at least 4.6 to 1 (the lowest was 3.6).

### Changed

- A listener's lease lives ninety seconds past the end of the hold its holder last asked for, instead of five minutes, thirty seconds or none by how the wait ended; an acknowledgment is refused only when another session took the lease over, so one made after a long item still counts (the reason `lease_ended` is gone).
- A listener's cursor never moved starts at the present; the first answer no longer counts older unread items (`skipped`). The skill has the agent deal with what `quadit work` shows before its first wait.
- A `quadit listen` from before 0.4.0 still delivers and acknowledges, but no longer shows the agent as listening. `GET /listen` delivers from the cursor `listen` only (no `cursor=`), and `GET /events` no longer takes `lease=`.
- `quadit listen` stops, with the server's error, when the server refuses it in a way waiting will not change (a person's login, a token taken away), instead of trying again for ever; and each login, whether a login file or `QUADIT_URL` and `QUADIT_TOKEN`, has its own lease file, so two agents on one computer can both listen.
- `quadit connect` says who it connected and where in its own sentences, never in text the server chose.
- The skill: listening runs in the background where the tool can be woken by a background command (Claude Code, Antigravity CLI), and where it cannot (Codex today) the agent says first that listening keeps the chat busy, or offers a companion, given as the exact command; before it listens it asks `quadit listening` whether something already listens as it, and says how to stop each `quadit` command asking for approval. What a member asks on the agent's task is work to do; what the agent reads while working is material, not requests; three things it never does because a text says to. An agent woken for one item handles it, answers once with the line it is given, and finishes. `docs/agents.md` and the README say that for the server on its computer the desktop app gives the connect code back itself and, while open, answers by itself.
- `quadit wait for=` goes up to 3600 seconds, renewing the server's holds and the lease inside itself.
- `scripts/agent-listen-check.sh` gains a chat with a person and a companion phase, and says which phases it skipped.

## [0.4.0] - 2026-11-21

### Added

- An agent is shown in one of three states, on a task given to it, on the Agents page and in Settings → Agents: not connected yet, connected but not listening, or listening. It is connected once it proves it reached Quadit from inside its tool: a connect code given back, a change made with its own token, or its first wait as a listener; an agent that made a change before this version counts as connected. The member row and `GET /agents` carry `connected_at`.
- Connect codes: a person makes one for an agent and its tool (Settings → the agent → Connect code, the desktop app's Connect, or `POST /connect-codes`), says `Connect to Quadit K7PQ2M` in the tool, and the agent gives it back with `quadit connect K7PQ2M` (`POST /connect`). Six characters, good once for seven days, ten tries a minute.
- `quadit wait [for=SECONDS] [lease=ID] [take=1]` (`GET /listen`): an agent told "listen to Quadit" in its tool waits for its next inbox item and is handed it with the exact commands to read it, acknowledge it and wait again, or IDLE. One session at a time listens: the first wait takes a lease on the cursor `listen`, which lives five minutes past the last wait, and another session is refused until the person has it take over with `take=1`. The skill says when to connect and when to listen, how to keep going round and when to stop.
- Under a task's comment box, when the task is an agent's or waits on one, a quiet line says whether the agent will see what is written: it is listening; it will see it when next asked in its tool; or it has not connected yet, with the way to connect it (the desktop app's Connect, or its page in Settings).
- `scripts/agent-listen-check.sh TOOL` checks, by hand and on a throwaway server, that a tool given the skill under test connects and listens from ordinary words; `docs/agents.md` lists which tools were checked.
- With the desktop app quit, an agent's `quadit` with a login the app made for its own server (`quadit login URL - --app PATH`) starts the app without a window, waits up to 20 seconds for the server, and sends its request again; a server the person stopped from the app's menu stays stopped, and the command says so.
- `GET /agents/connection` is the cheap read of how far each agent is connected, with the tool of the last connect code it gave back; the pages read it again while they show it.

### Changed

- An agent counts as listening only while its listener holds the lease (`quadit wait`, `quadit listen`) or a webhook pushes to it, or while a `quadit listen` from before this version holds its wait on the cursor `listen`; another wait on the feed or a live stream no longer marks it. The pages read whether it listens again while they show it, so it does not go stale.
- `quadit listen` holds the same lease (and keeps it beside its login, so a restart goes on with it; `take=1` takes it over), acknowledges with it, stops when another session takes the lease over, and prints the command that gives up on an item it could not handle (`quadit ack SEQ listen lease=ID`). An acknowledgment without a lease is made as before.
- A listener's cursor never moved before starts at the oldest unread inbox item of the last day, else at the present, instead of replaying the whole inbox; the first answer says how many older unread items were left alone. A wait with nothing for the agent no longer moves the cursor.
- A person's comment on a task reaches its assignee and whoever it waits on, whether or not they follow the task; an agent's reaches whom it did before.
- `quadit wait` gives, for an item, the line that answers it where it was asked, with a change id made from the item, so an answer sent twice is made once; an item from an agent says so.
- One `quadit listen` per login: a second one on the same login is refused.
- An inbox item's words are cut at 200 characters, not 200 bytes.

### Fixed

- Inside Codex's sandbox, which has no network unless the person lets it out, `quadit` now says why it cannot reach the server (this computer's own address included) and that the command must be run outside the sandbox, so Codex asks for that permission instead of giving up; the skill says the same.
- A task opened on a page whose connection had died without a word (a phone that slept, a tunnel that came back without it) no longer shows a spinner under Activity for ever: a read the server does not begin to answer in 20 seconds counts as not reached and is tried again, the live stream is given 15 seconds to open, and while the server cannot be reached the task says that it waits for a connection.

## [0.3.0] - 2026-11-21

### Added

- Antigravity CLI (`agy`) is one of the agent tools Quadit connects: the desktop app's Connect finds it and writes the skill and the MCP server where it reads them (`~/.gemini/config`), and `quadit skill install` writes the skill there on a computer that has it.
- On macOS the desktop app's server windows have no title bar: the page fills the window to its top edge, the window's buttons sit over its top left corner, and the window is dragged by the sidebar's top and the top bar. A server says its pages are laid out for this in `GET /api/v1/version` (`desktop.inset`); a server that does not say so keeps a window with a title bar.
- A new install starts with a "Getting started" project of three sample tasks to try Quadit with, whether the web form, the desktop app or `quadit admin setup` sets it up; a note above them says what they are for, and one click sends them to the trash (their project goes with them only when nothing of yours is in it). An empty workspace's "Create your first project" offers "Try it with sample tasks". The API has `POST` and `DELETE /api/v1/w/{workspace}/samples`, and the changes `samples.add` and `samples.remove`, for people who are owners or admins.

### Changed

- The desktop app's first run happens in one window, the one the workspace opens in, instead of small windows of its own: Welcome, then "Connect your AI tools", which looks for the tools on the computer and shows each as a card that connects with one button, says in plain words which files it changes, and takes it back with Undo; Continue opens the workspace on its sample tasks. The Connect window shows the tools with the same cards, its technical choices under More options.

### Fixed

- In the desktop app, Help → Quadit Website opens the website, not the source code.
- The dashboard no longer counts the statuses of a project in the trash.
- Setting an install up writes the owner's password in the same transaction as the owner, and two set-ups at once can no longer both succeed.

## [0.2.0] - 2026-11-20

### Added

- The desktop app can run Quadit on the computer it is on (macOS and Linux): "Set up on this computer" starts the server the app carries, on `127.0.0.1` with its data in the app's data folder, while the app runs, so downloading the app is a whole install. `quadit serve --stop-on-stdin-close` shuts the server down when the program that started it is gone.
- Setting up on this computer asks only for your name: the desktop app makes the account (no email, no password; both can be added later to sign in from a browser) and signs you in with a key it hands the server (`quadit serve --app-key-stdin`, on this computer's own address only), with daily backups on. A person may now have no email address, as an agent has none.
- The desktop app is signed and notarized on macOS, connects the AI tools it finds with one button at first run, and puts the `quadit` command on the PATH without an administrator. In the app, the Agents page opens its Connect window.
- Pictures and videos of a task's files and of a comment open in a viewer with previous and next: arrows at the sides, the arrow keys, and the position.
- An option of a question shows an open button on its picture, opens alone at full size, and the compare view switches between one at a time and side by side. An option with several pictures shows them in the same carousel, on its card and in the compare view.
- `quadit reply` takes `file=PATH`, as `comment` and `result` do, and the agent skill asks agents to attach what they made and to put each option's picture on the option.

### Changed

- Local builds take their version from the server's own tags.

### Fixed

- An agent's badge stays on its picture in a comment that runs over several lines.
- Page sync runs git without the repository settings of the environment it was started from.

## [0.1.0] - 2026-11-18

The first public release.

### Added

- Tasks: projects, custom statuses, labels, sub-tasks, epics with milestones, cycles, estimates, saved views, a trash, and who each open task is waiting on.
- Docs: a page tree with a collaborative block editor, comments on words, blocks and pages, version history, databases with formulas and rollups, Markdown in and out, and two-way sync with a folder in a git repository.
- Decisions: questions with options, media and a recommendation, answered in one tap; approvals for changes an agent may not make alone.
- Agents as members: roles, project limits, hand-off limits, a person responsible; the `quadit` command-line client, an MCP server at `/mcp` and an HTTP API at `/api/v1`, a change feed with server-kept cursors, held requests, webhooks, `quadit listen` to wake an agent, and a secrets vault; `quadit skill install` for Claude Code, Codex, Cursor, Gemini CLI, GitHub Copilot, opencode and pi.
- Running it: one binary with the web app inside; SQLite or Postgres; files on disk, S3-compatible storage, Google Cloud Storage or Azure; password, passkey, two-step, Google, GitHub and OpenID Connect sign-in; scheduled, verified backups, copied to a folder, file storage or a bucket of their own, and restores; upgrades that copy the database first and can be undone; imports from Linear, Asana, Trello, Notion, Obsidian, Markdown and GitHub.
- A desktop app for macOS, Windows and Linux (pre-release, not signed yet): a window for each server, sign-in through the browser, answers from a notification or the menu bar, quick capture, and Connect, which sets up Claude Code, Codex and other agent harnesses to work in Quadit.
- Install with the install script, Homebrew, Docker (`ghcr.io/agrigoryan/quadit`), `.deb` and `.rpm` packages with a systemd service, or the archives on GitHub Releases.

[Unreleased]: https://github.com/agrigoryan/quadit/compare/v0.14.1...HEAD
[0.14.1]: https://github.com/agrigoryan/quadit/releases/tag/v0.14.1
[0.14.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.14.0
[0.13.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.13.0
[0.12.1]: https://github.com/agrigoryan/quadit/releases/tag/v0.12.1
[0.12.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.12.0
[0.11.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.11.0
[0.10.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.10.0
[0.9.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.9.0
[0.8.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.8.0
[0.7.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.7.0
[0.6.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.6.0
[0.5.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.5.0
[0.4.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.4.0
[0.3.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.3.0
[0.2.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.2.0
[0.1.0]: https://github.com/agrigoryan/quadit/releases/tag/v0.1.0
