// Strings for the install admin's Agents page (admin/agents.tsx): whether
// agents run, how many at once, which machine runs them and moving them
// here, the programs and sign-ins found there, what is held, leftover
// folders, and the requests to that machine with their answers.

export const adminAgentsStrings = {
  "admin.nav.agents": "Agents",
  "admin.agents.title": "Agents",
  "admin.agents.lead":
    "Quadit runs every workspace's agents itself, on one machine: the programs they run, and the projects' folders, are on that machine.",

  "admin.agents.settings": "Running agents",
  "admin.agents.enabled": "Run agents",
  "admin.agents.enabledHint":
    "Off, no run starts in any workspace. Runs under way go on to their end; their agents can still be written to and wait.",
  "admin.agents.paused": "Paused",
  "admin.agents.pausedHint": "Nothing new starts until you resume. Runs under way go on to their end.",
  "admin.agents.parallel": "Runs at once",
  "admin.agents.parallelHint": "From {min} to {max}, across every workspace. More wait their turn.",
  "admin.agents.parallelBad": "From {min} to {max}",
  "admin.agents.isolation": "Run isolation",
  "admin.agents.isolation.host": "Host process",
  "admin.agents.isolation.hostHint": "Agents run directly as the server user on this machine.",
  "admin.agents.isolation.container": "Container (Docker / OCI)",
  "admin.agents.isolation.containerHint":
    "Each run starts inside an isolated container with only API-key accounts, using a --shared clone and host-side merges.",
  "admin.agents.containerImage": "Default container image",
  "admin.agents.containerImageHint":
    "OCI image containing git, the quadit CLI, and the agent CLI (claude, codex or agy). Individual API-key accounts can override this image.",
  "agents.accounts.containerImage": "Container image override",
  "agents.accounts.containerImageHint":
    "Optional OCI image used when container isolation is on; leave empty to use the install's default image.",
  "admin.agents.open": "Under way now: {runs}, {operations}.",
  "admin.agents.openRuns": "{n} run | {n} runs",
  "admin.agents.openOperations": "{n} merge or removal | {n} merges or removals",

  "admin.agents.continues": "Continue work after a restart",
  "admin.agents.continuesHint":
    "When Quadit quits, updates or crashes while agents work, they go on where they stopped once it runs again. Off, their work waits until someone presses Continue.",

  "admin.agents.newWorkspaces": "New workspaces may run agents",
  "admin.agents.newWorkspacesHint":
    "Off, a workspace made from now on runs no agents until you allow it below. Turn it off when the workspaces on this install belong to different people.",

  "admin.agents.ws": "Workspaces",
  "admin.agents.wsLead":
    "Which workspaces may run this install's agents, how many runs at once each may have, and the folders their admins may point projects into. Every allowed workspace uses the sign-ins above.",
  "admin.agents.ws.none": "No workspaces yet.",
  "admin.agents.ws.runs": "{n} run under way | {n} runs under way",
  "admin.agents.ws.offByItsAdmins": "Turned off by its admins",
  "admin.agents.ws.allowed": "{name} may run agents",
  "admin.agents.ws.allowedHint": "Off, no new run starts there. Runs under way go on to their end.",
  "admin.agents.ws.ceiling": "Most runs at once in {name}",
  "admin.agents.ws.ceilingHint": "Empty: the install's own limit.",
  "admin.agents.ws.ceilingNone": "Install's",
  "admin.agents.ws.ceilingBad": "At least 1, or empty for the install's own limit",
  "admin.agents.ws.roots": "Folders its admins may point projects into",
  "admin.agents.ws.rootsNone": "None: only an install admin can set its projects' folders.",
  "admin.agents.ws.rootsOf": "Folders of {name}",
  "admin.agents.ws.rootRemove": "Remove {path}",
  "admin.agents.ws.rootAdd": "Add a folder to {name}",
  "admin.agents.ws.rootAddButton": "Add",
  "admin.agents.ws.rootBad": "A full path, starting at the top of the disk",
  "admin.agents.ws.outside":
    "{n} project's folder lies outside these folders. It stays as it is. | {n} projects' folders lie outside these folders. They stay as they are.",

  "admin.agents.host": "Where agents run",
  "admin.agents.host.none":
    "No machine runs agents yet. The first Quadit server that may run them takes them when it starts.",
  "admin.agents.host.here": "This server runs the agents, on this machine, since {time}.",
  "admin.agents.host.hereIdle":
    "Agents run from this machine's data folder, but this server is not the one holding them right now.",
  "admin.agents.host.elsewhere":
    "Another machine runs the agents, since {time}. This server only serves people: what needs that machine goes to it as a request.",
  "admin.agents.host.id": "Machine {id}",
  "admin.agents.host.ids": "Running them: machine {there}. This one: machine {here}.",
  "admin.agents.host.quiet": "The agents just moved: nothing starts until {time}.",
  "admin.agents.host.cannotHold":
    "This server was not started to run agents, so it cannot take them. To move them here, start Quadit on this machine as a server that runs agents.",
  "admin.agents.here": "Run agents here",
  "admin.agents.here.title": "Run agents on this machine?",
  "admin.agents.here.lead": "The machine that runs them now stops running them. What that means:",
  "admin.agents.here.stops":
    "Runs under way there end, interrupted. Continue starts each again here, in a new session.",
  "admin.agents.here.trees":
    "Worktrees there stay there, of an earlier machine: they can be abandoned, never removed from here. Merges or removals open there can only be closed.",
  "admin.agents.here.folders":
    "Each project's folder is checked again here: it must be at the same path on this machine, with the same repository.",
  "admin.agents.here.programs": "The programs must be installed and signed in on this machine.",
  "admin.agents.here.quiet": "Nothing starts for 30 seconds after the move.",
  "admin.agents.here.confirm": "Run agents here",
  "admin.agents.here.holder_alive":
    "Quadit on the other machine still holds the agents. Stop Quadit there, or wait until its connection to the database is gone, then try again.",
  "admin.agents.here.hold_changed":
    "The agents moved since this page read them. Look at where they run now, then try again.",

  "admin.agents.setup": "How agents are set up",
  "admin.agents.setupLead":
    "Agents work through Claude Code, Codex and Antigravity, the programs on the computer that runs Quadit. If you also use these programs yourself, choose whether agents get your settings too.",
  "admin.agents.setup.recommended": "Recommended",
  "admin.agents.setup.clean": "Clean setup",
  "admin.agents.setup.cleanWhat":
    "Agents know only what you tell them in Quadit and what is in the project. Your personal instructions, plugins and connected tools stay out of their work, so nothing unexpected gets in. A program may ask you to sign in once more, just for Quadit.",
  "admin.agents.setup.personal": "My own setup",
  "admin.agents.setup.personalWhat":
    "Agents work just as these programs do when you use them yourself: with the sign-in you already have, your settings, your instructions, your plugins and your connected tools. All of these can change what an agent does.",
  "admin.agents.setup.switching":
    "You can switch at any time. An agent at work finishes the way it started. After a switch, some agents start their next conversation fresh.",

  "admin.agents.programs": "Programs and sign-ins",
  "admin.agents.programsLead": "As last found on the machine that runs the agents.",
  "admin.agents.passEnv": "Also given to the programs:",
  "admin.agents.passEnvNone": "nothing from the server's own environment.",
  "admin.agents.passEnvHint":
    "Variables of the server's environment the agents' programs get beyond their own, by name; their values are never shown. Set them with the server's --agents-pass-env flag (QUADIT_AGENTS_PASS_ENV).",
  "admin.agents.check": "Check again",
  "admin.agents.checking": "Checking…",
  "admin.agents.program.found": "Found",
  "admin.agents.program.version": "Version {version}",
  "admin.agents.program.missing": "Not installed",
  "admin.agents.program.notChecked": "Not checked yet",
  "admin.agents.program.checked": "Checked {time}",
  "admin.agents.login.signedIn": "Signed in",
  "admin.agents.login.signedOut": "Not signed in",
  "admin.agents.login.held": "Held until {time}, after a usage limit",
  "admin.agents.login.streak": "{n} usage limit in a row | {n} usage limits in a row",
  "admin.agents.login.how":
    "{program} is not signed in. To sign it in, run this in a terminal on the computer that runs Quadit, as the same user, then check again. With Quadit open on that computer, there is a Sign in button here instead.",
  "admin.agents.login.command": "Sign in to {program}",

  "admin.agents.accounts": "API-key accounts",
  "admin.agents.accountsLead":
    "Install-wide API keys any allowed workspace's agents can use. Each runs in its own isolated home directory.",
  "admin.agents.accountsNone": "No install-wide API-key accounts yet.",

  "admin.agents.quarantine": "Held",
  "admin.agents.quarantineLead":
    "What Quadit started and could not prove ended. It stays held, and counts against runs at once, until it is.",
  "admin.agents.quarantine.none": "Nothing is held.",
  "admin.agents.quarantine.everything": "Everything in the agents' data folder",
  "admin.agents.quarantine.since": "Held since {time}",
  "admin.agents.quarantine.clear": "Clear",
  "admin.agents.quarantine.clearLabel": "Clear: {words}",
  "admin.agents.quarantine.clearing": "Clearing…",
  "admin.agents.quarantine.stillHeld":
    "Still held: something it started is still running there, or still holds its lock. End it on that machine, then clear again.",

  "admin.agents.leftovers": "Leftover folders",
  "admin.agents.leftoversLead":
    "Folders in the agents' data folder that Quadit has no record of, from runs or agent chats it could not clean up. Quadit never deletes them: look inside, and delete them by hand on that machine.",
  "admin.agents.quarantine.heldBy": "Held by {what}.",
  "admin.agents.quarantine.foreign": "Of an earlier machine",
  "admin.agents.quarantine.unreadable": "Files it could not read: {files}.",
  "admin.agents.quarantine.process": "{command} (process {pid})",
  "admin.agents.leftovers.list": "List them",
  "admin.agents.leftovers.listing": "Listing…",
  "admin.agents.leftovers.none": "None.",
  "admin.agents.leftovers.asOf": "As listed {time}.",
  "admin.agents.leftovers.modified": "Changed {time}",
  "admin.agents.leftovers.path": "Path of {path}",

  "admin.agents.requests": "Requests",
  "admin.agents.requestsLead": "What people asked of the machine that runs the agents, newest first.",
  "admin.agents.requests.none": "None yet.",
  "admin.agents.request.kind.source_set": "Set a project's folder",
  "admin.agents.request.kind.source_clear": "Remove a project's folder",
  "admin.agents.request.kind.source_repin": "Take a project's folder as it is now",
  "admin.agents.request.kind.probe": "Check the programs",
  "admin.agents.request.kind.sign_in": "Sign in to a program",
  "admin.agents.request.kind.quarantine_clear": "Clear what is held",
  "admin.agents.request.kind.leftovers": "List leftover folders",
  "admin.agents.request.kind.tree_inspect": "Look at a task's branch again",
  "admin.agents.request.kind.op_close": "Close a merge",
  "admin.agents.request.kind.chat_folder_remove": "Remove a deleted agent chat's folder",
  "admin.agents.request.open": "Waiting",
  "admin.agents.request.done": "Done",
  "admin.agents.request.refused": "Refused",
  "admin.agents.request.asked": "Asked {time}",
  "admin.agents.request.answered": "answered {time}",

  // Why the machine that runs the agents refused a request: said wherever a request is followed.
  "request.reason.interrupted": "Quadit stopped before it was done. Ask again.",
  "request.reason.in_use": "In use: {what}. Try again once they end.",
  "request.reason.source_changed": "The folder was changed meanwhile. Look at it as it is now, then try again.",
  "request.reason.not_found": "It is no longer there.",
  "request.reason.path_taken": "Another project's folder is already there. Choose a folder no other project uses.",
  "request.reason.changed_since": "It changed since it was asked about. Look at it as it is now, then ask again.",
  "request.reason.still_held": "Still held.",
  "request.reason.not_allowed": "You may no longer do this.",
  "request.reason.agents_moved": "The agents moved to another machine before it was answered. Ask again.",
  "request.reason.busy": "Its folder was in use. It is left as a leftover folder.",
  "request.reason.bad_args": "Quadit could not read what was asked. Ask again.",
  "request.reason.unreadable":
    "What was to be read there could not be read. Look at it on that machine, then ask again.",
  "request.reason.outside_roots":
    "The folder, as the machine found it, leads outside the folders this workspace may use. Choose one inside them.",
  "request.reason.unpushed_work":
    "This git source has unpushed merged commits in its server-managed clone. Push or resolve them first.",
  "request.reason.unknown": "Refused.",
  "request.inUse.runs": "{n} agent | {n} agents",
  "request.inUse.operations": "{n} merge or removal | {n} merges or removals",
  "request.inUse.quarantined": "{n} held | {n} held",
  "request.inUse.elsewhere": "{n} by another install on that machine | {n} by another install on that machine",
  "request.agents_unbound": "No machine runs agents yet, so nothing can be asked of one.",
  "request.agents_elsewhere": "Another Quadit server runs the agents.",
};
