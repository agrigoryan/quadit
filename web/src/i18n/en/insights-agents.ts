// Strings for the agents page and for agent work shown in the task panel.

export const agentsStrings = {
  "agents.count": "{n} agent | {n} agents",
  "agents.side.needs": "Needs you",
  "agents.side.working": "Working",
  "agents.side.workingOn": "{n} runs",
  "agents.side.cannot": "No program",
  "agents.side.fold": "Hide the agents",
  "agents.side.unfold": "Show the agents",
  "agents.side.showAll": "Show all ({n} suspended)",
  "agents.side.showOn": "Show those turned on",
  "agents.side.none": "No agents yet.",
  "agents.page.running": "Running now",
  "agents.page.notRunning": "Not running anything.",
  "agents.page.tasks": "Its tasks",
  "agents.page.noTasks": "It has no tasks.",
  "agents.workingCount": "{n} working",
  "agents.empty": "No agents yet",
  "agents.emptyHint":
    "An agent is a member you assign tasks and write to like anyone else. Add one, and Quadit runs it when there is work for it.",
  "agents.emptyHintMember": "An agent is a member you assign tasks and write to like anyone else. An admin adds them.",
  "agents.add": "Add an agent",
  "agents.suspendedNote": "Suspended: nothing starts it.",

  "agents.doing.idle": "Nothing in hand. {n} open task assigned. | Nothing in hand. {n} open tasks assigned.",
  "agents.doing.waiting": "All of its open work waits on {who}.",
  "agents.doing.hasWork": "{n} task waits on it, and it is not working. | {n} tasks wait on it, and it is not working.",
  "agents.doing.working": "Working on {task}.",
  "agents.holdsUntil": "holds it until {time}",
  "agents.claim.holding": "Holds {name} until {time}",
  "agents.claim.waiting": "In line for {name}",

  // An agent's card.
  "agents.card.more": "More for {name}",
  "agents.card.settings": "Settings",

  "agents.waits": "Waiting on it",
  "agents.waits.none": "Nothing waits on it.",
  "agents.waits.question": "A question asked of it",
  "agents.showMore": "{n} more",
  "agents.showLess": "Show fewer",

  "agents.lastActed": "Last acted {when}",
  "agents.neverActed": "Has not acted yet",

  "agents.runs": "Recent runs",
  "agents.runs.none": "No runs in the last week.",
  // A run's state, first on its line.
  "agents.run.requested": "Queued",
  "agents.run.claimed": "Starting",
  "agents.run.running": "Working",
  "agents.run.awaiting": "Waiting for an answer",
  "agents.run.done": "Done",
  "agents.run.failed": "Failed",
  "agents.run.stopped": "Stopped",
  "agents.run.not_started": "Not started",
  // What started a run (its cause, an inbox item's type), naming who: a person, or an agent in a run of its own.
  "agents.run.cause.assigned": "{who} assigned it",
  "agents.run.cause.mentioned": "{who} mentioned it",
  "agents.run.cause.waiting_on": "{who} handed it the task",
  "agents.run.cause.decision_asked": "{who} asked it a question",
  "agents.run.cause.picked": "{who} answered its question",
  "agents.run.cause.unclear": "{who} found its question unclear",
  "agents.run.cause.replied": "{who} replied to it",
  "agents.run.cause.comment": "{who} commented",
  "agents.run.cause.result": "{who} posted a result",
  "agents.run.cause.not_needed": "{who} closed its question",
  "agents.run.cause.handoff": "A task from its agent chat moved on",
  "agents.run.cause.other": "Run",
  "agents.run.cause.goesOn": "Goes on where it stopped",
  "agents.run.cause.retry": "{who} asked again",
  "agents.run.anAgent": "An agent",
  "agents.run.someone": "Someone",
  "agents.run.queuedAgo": "queued {time}",
  "agents.run.working": "for {duration}",
  "agents.run.workingJustNow": "for under a minute",
  "agents.run.starting": "Starting {program}.",
  "agents.run.stoppedBy": "Stopped by {name}.",
  "agents.run.asked": "{agent} asked: “{question}”",
  "agents.run.stop": "Stop",
  "agents.run.stopLabel": "Stop {agent}'s run on {key}",
  "agents.run.stopping": "Stopping…",
  "agents.run.expand": "Show the run: {title}",
  "agents.run.collapse": "Hide the run: {title}",
  "agents.run.summary": "Its last message",
  // The way from a run's line to its task, whose timeline shows what the run did.
  "agents.run.work": "What it did, on {key}",
  "agents.run.chat": "What it did, in {title}",
  "agents.run.for": "For",
  "agents.run.queued": "Queued",
  "agents.run.started": "Started",
  "agents.run.ended": "Ended",
  "agents.run.itsProgram": "its program",

  "agents.res.title": "Shared resources",
  "agents.res.lead": "Machines and devices agents take turns on.",
  "agents.res.add": "Add resource",
  "agents.res.addTitle": "Add a shared resource",
  "agents.res.addLead": "Something only one agent can use at a time. Agents ask for it by name and wait in line.",
  "agents.res.name": "Name",
  "agents.res.nameHint": "Short and typeable, such as build-box. Agents use it in resource.acquire.",
  "agents.res.description": "What it is",
  "agents.res.empty":
    "No shared resources yet. Add a build machine or a test device here, and agents will queue for it instead of colliding.",
  "agents.res.emptyMember":
    "No shared resources yet. An admin can add a build machine or a test device for agents to queue for.",
  "agents.res.free": "Free",
  "agents.res.inUse": "In use",
  "agents.res.waitingCount": "{n} waiting",
  "agents.res.nobody": "Nobody holds it and nobody is waiting.",
  "agents.res.queueOf": "Queue for {name}",
  "agents.res.until": "until {time}",
  "agents.res.ranOut": "hold ran out at {time}",
  "agents.res.asked": "asked {when}",
  "agents.res.release": "Release",
  "agents.res.releaseOf": "Release the hold of {name} on {resource}",
  "agents.res.remove": "Remove",
  "agents.res.removeOf": "Remove {name} from the queue for {resource}",
  "agents.res.more": "More for {name}",
  "agents.res.delete": "Delete resource",
  "agents.res.deleteTitle": "Delete {name}?",
  "agents.res.deleteLead": "Agents will no longer be able to ask for it.",
  "agents.res.deleteLeadBusy":
    "{n} agent is holding or waiting for it. Agents will no longer be able to ask for it. | {n} agents are holding or waiting for it. Agents will no longer be able to ask for it.",

  "run.program.claude": "Claude Code",
  "run.program.codex": "Codex",
  "run.program.agy": "Antigravity",

  // Why a queued run waits (core.Waits*): about the person it is for, "you" when that is me.
  "agents.waits.next": "It starts next.",
  "agents.waits.agent_off": "{agent} is suspended or no longer in the workspace, so nothing starts it.",
  "agents.waits.no_program": "{agent} has no program chosen. An admin chooses one in its settings.",
  "agents.waits.no_longer_asked":
    "Nothing asks {agent} for it any more, or the person it is for may no longer give it work here. It ends without starting.",
  "agents.waits.paused": "Agents are paused.",
  "agents.waits.blocked.open":
    "Waits for {key}: it is still open. It can start once {key} is closed and its work is merged.",
  "agents.waits.blocked.working": "Waits for {key}: it is closed, and its agent is still working on it.",
  "agents.waits.blocked.not_merged": "Waits for {key}: it is closed, but its work is not merged into {base} yet.",
  "agents.waits.blocked.not_known":
    "Waits for {key}: it is closed, but what its worktree holds is not known yet (it is being made, or not known on disk).",
  "agents.waits.blocked.hidden": "Waits for a task you cannot see.",
  // The ways out of a wait for a closed task's work (insights/agents/blocked-wait.tsx).
  "agents.waits.mergeBranch": "Merge its branch {branch} into {base}, or remove the relation.",
  "agents.waits.mergeIt": "Merge its work into {base}, or remove the relation.",
  "agents.waits.removeRelation": "Remove the relation",
  "agents.waits.removeRelationTitle": "Stop waiting for {key}?",
  "agents.waits.removeRelationBody":
    "{key} will no longer block {task}, and its run is tried again without {key}'s work. Undo puts the relation back, but not a run started meanwhile.",
  "agents.waits.not_installed": "{program} isn't installed where Quadit runs agents.",
  "agents.waits.not_signed_in": "{program} is not signed in where Quadit runs agents.",
  "agents.waits.fixIt": "Fix it in Admin → Agents",
  "agents.waits.adminFixes": "An install admin fixes that, and the run then starts by itself.",
  "agents.waits.no_account_key":
    "{agent} uses an API-key account whose key was refused or cannot be read. An admin enters it again in the agents settings.",
  "agents.waits.needs_api_key_account":
    "Container isolation is on: assign this agent an API-key account instead of the host sign-in.",
  "agents.waits.no_container_image":
    "Container isolation is on, but no container image is set for this account or the install.",
  "agents.waits.account_held": "{program} is held until {time}, after a usage limit.",
  "agents.waits.busy": "Quadit is running as many agents as it takes at once.",
  "agents.waits.busyCount": "Quadit is running {running} agents, as many as it takes at once ({parallel}).",
  // Why a run waits on the project's folder or the machine that runs the agents (runners design v3.2, 3.4).
  "agents.waits.no_source":
    "{project} has no folder for its code set. A project admin sets it in the project's settings.",
  "agents.waits.source_not_ready":
    "{project}'s folder is not ready. A project admin sees why, and checks it again, in the project's settings.",
  "agents.waits.source_changing":
    "{project}'s folder is being changed. It starts once the machine that runs the agents has answered.",
  "agents.waits.chat_busy": "Another reply is in progress in this chat. It starts once that ends.",
  "agents.waits.source_busy":
    "{project}'s folder is in use by another run, a merge or something held. It starts once that ends.",
  "agents.waits.agents_off": "Agents are turned off. An install admin turns them on.",
  "agents.waits.workspace_not_allowed":
    "The install's admin has not allowed agents in this workspace, so nothing starts here.",
  "agents.waits.workspace_off":
    "Agents are turned off in this workspace. Its admins turn them on in the workspace's settings, under Agents.",
  "agents.waits.workspace_busy": "This workspace is running as many agents as it may at once.",
  "agents.waits.workspace_busyCount":
    "This workspace is running {running} agents, as many as it may at once ({parallel}).",
  "agents.waits.agents_elsewhere":
    "Agents run on another machine, which is not taking work. An install admin moves them here, or starts Quadit there again.",
  "agents.waits.quiet": "The agents just moved to another machine: nothing starts for 30 seconds.",
  "agents.waits.tree_busy": "Its worktree is in use by a run, a merge or a removal. It starts once that ends.",
  "agents.waits.tree_unknown":
    "It is not known what is on disk of its worktree. A project admin inspects it again on the task.",
  "agents.waits.tree_foreign":
    "Its worktree is of an earlier machine that ran the agents. A project admin abandons it on the task.",
  "agents.waits.tree_lost":
    "Its worktree was lost, with any work not merged. A project admin accepts the loss on the task.",
  "agents.waits.merge_unresolved":
    "A merge into {project}'s folder was interrupted. A person closes it after looking at the checkout.",
  "agents.waits.theProject": "The project",

  // Why a run did not start or failed (core.Run*), and what to do about it.
  "agents.run.reason.no_asker": "Not started: an agent wrote this outside a run, so it was for no one.",
  "agents.run.todo.no_asker": "Write to {agent} here to start it.",
  "agents.run.reason.no_program": "Not started: {agent} has no program chosen.",
  "agents.run.todo.no_program": "An admin chooses one in the agent's settings.",
  "agents.run.reason.run_cap": "Not started: agents started {agent} too often in the last hour.",
  "agents.run.todo.run_cap": "The hourly limit lifts at {time}. Write to {agent} here to start it now.",
  "agents.run.todo.run_capUnknown": "Write to {agent} here to start it now.",
  "agents.run.reason.no_progress": "Not started: its last two runs on this task changed nothing.",
  "agents.run.todo.no_progress": "Write to {agent} here to start it.",
  "agents.run.reason.no_longer_asked":
    "Not started: nothing asked {agent} for it any more, or no one who may still give it work.",
  "agents.run.reason.start_failed": "Failed: {program} did not start. | Failed: {program} did not start in {n} tries.",
  "agents.run.todo.start_failed": "The server's log says why. Write to {agent} here to try again.",
  "agents.run.reason.program_error": "Failed: {program} stopped with an error.",
  "agents.run.todo.program_error": "Write to {agent} here to go on.",
  "agents.run.reason.idle": "Failed: {program} printed nothing for too long, so it was stopped.",
  "agents.run.todo.idle": "Write to {agent} here to go on.",
  "agents.run.reason.time_limit": "Failed: the run went past its time limit.",
  "agents.run.todo.time_limit": "Write to {agent} here to go on.",
  "agents.run.reason.session_lost":
    "Its session was lost: {program} could not go on with it, so the next run starts a new one.",
  "agents.run.todo.session_lost": "Write to {agent} here to go on.",
  "agents.run.reason.workspace_deleted": "Not started: the workspace was trashed.",
  "agents.run.reason.interrupted":
    "Interrupted while {agent} worked: Quadit stopped, or the work was no longer allowed.",
  "agents.run.todo.interrupted": "Write to {agent} here to go on.",
  "agents.run.reason.usage_limit": "{program} reached its usage limit.",
  "agents.run.todo.usage_limit": "It goes on by itself after {time}.",
  "agents.run.todo.usage_limitUnknown": "It goes on by itself once the limit resets.",
  "agents.run.reason.not_signed_in": "{program} is not signed in where Quadit runs agents.",
  "agents.run.todo.not_signed_in": "An install admin signs {program} in there, and it goes on by itself.",

  "taskwork.code": "Code",
  "taskwork.kind.branch": "Branch",
  "taskwork.kind.commit": "Commit",
  "taskwork.kind.pr": "Pull request",
  "taskwork.kind.issue": "Issue",
  "taskwork.state.open": "Open",
  "taskwork.state.draft": "Draft",
  "taskwork.state.merged": "Merged",
  "taskwork.state.closed": "Closed",
  "taskwork.checks.passing": "Checks pass",
  "taskwork.checks.failing": "Checks fail",
  "taskwork.checks.pending": "Checks running",
  "taskwork.remove": "Remove {name}",
} as const;
