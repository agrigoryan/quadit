// An agent's run in a task's timeline: its block, its transcript (the
// agent's words and its work, folded per stretch), its facts, stopping it,
// and how much of it shows.

export const transcript = {
  // A run's block, named for screen readers: "Run of @ada: Ann assigned it".
  "transcript.block": "Run of {agent}: {title}",
  "transcript.details": "Details",
  "transcript.detailsHide": "Hide details",
  "transcript.showWork": "Show what it did",
  "transcript.hideWork": "Hide what it did",
  "transcript.reading": "Reading what it did…",
  "transcript.readFailed": "Could not read what it did: {why}",
  "transcript.readStuck": "the server's answer could not be followed",
  "transcript.showEarlier": "Show earlier ({n})",
  "transcript.newSession": "New session of {program}",
  "transcript.took": "took {duration}",
  // Where a run that starts is: its stage, first on its line.
  "transcript.stage.preparing": "Preparing",
  "transcript.stage.resuming": "Resuming",
  "transcript.stage.starting": "Starting",
  "transcript.stage.working": "Working",
  "transcript.stage.thinking": "Thinking",
  "transcript.preparing": "Preparing its folder on {computer}.",
  "transcript.resuming": "Resuming its session of {program} on {computer}.",

  // A stretch of work, counted: "Ran 6 commands, edited 3 files, and read 12 files".
  "transcript.work.command": "ran a command | ran {n} commands",
  "transcript.work.edit": "edited a file | edited {n} files",
  "transcript.work.read": "read a file | read {n} files",
  "transcript.work.search": "searched once | searched {n} times",
  "transcript.work.webSearch": "searched the web | searched the web {n} times",
  "transcript.work.fetch": "read a web page | read {n} web pages",
  "transcript.work.subagent": "started a subagent | started {n} subagents",
  "transcript.work.otherTool": "used {tool} | used {tool} {n} times",
  "transcript.work.other": "made another tool call | made {n} other tool calls",
  "transcript.work.thought": "Thought",
  "transcript.work.thoughtFor": "Thought for {time}",
  "transcript.failedCount": "{n} failed | {n} failed",
  "transcript.thinking": "Thinking…",
  "transcript.thinkingFor": "Thinking… {time}",
  // The agent's words while it is still saying them.
  "transcript.writing": "Writing…",
  // The run's plan: its to-do list, as a card in the run.
  "transcript.plan.label": "Plan",
  "transcript.plan.title": "Plan",
  "transcript.plan.count": "{done} of {total} done",
  "transcript.plan.pending": "To do: ",
  "transcript.plan.doing": "In progress: ",
  "transcript.plan.done": "Done: ",
  "transcript.plan.now": "Now: {entry}",
  "transcript.running": "Running",
  "transcript.failed": "Failed",
  // A call or a subagent that was still running when its run ended.
  "transcript.unfinished": "Did not finish",
  // An item of a kind this version of the page does not know.
  "transcript.unknownItem": "Something this page cannot show yet",
  "transcript.untitled": "A call with no name",
  "transcript.exit": "exit {n}",
  "transcript.outputCut": "Only the end of its output is kept.",
  "transcript.outputOf": "Output of {title}",
  "transcript.diffOf": "Changes to {path}",
  "transcript.subagent": "Subagent",
  "transcript.subagentResult": "What it found",

  // A run's facts, in its details and at the side of the task's page.
  "transcript.facts.model": "Model",
  "transcript.facts.context": "Context",
  "transcript.facts.contextOf": "{used} of {window} ({percent}%)",
  "transcript.facts.tokens": "Tokens",
  "transcript.facts.in": "{n} in",
  "transcript.facts.out": "{n} out",
  "transcript.facts.cached": "{n} from cache",
  "transcript.facts.cacheWritten": "{n} written to cache",
  "transcript.facts.underCent": "under $0.01",
  "transcript.facts.cost": "Cost",
  "transcript.atWork": "{agent} at work",
  "transcript.ended": "{agent}'s last run",
  "transcript.files": "Changed a file | Changed {n} files",
  "transcript.filesMain":
    "Changed in the main checkout while it ran: a file | Changed in the main checkout while it ran: {n} files",
  "transcript.filesAll": "Show all {n}",
  "transcript.filesListed": "Show all {n} listed",
  "transcript.filesFewer": "Show fewer",
  "transcript.filesMore": "and {n} more | and {n} more",

  // Stopping a run.
  "transcript.forceStop": "Force stop",
  "transcript.forceStopping": "Force stopping…",
  "transcript.forceStopTitle": "Force stop {agent}?",
  "transcript.forceStopBody":
    "{computer} is asked to kill the program at once, without letting it finish what it is doing: changes it was in the middle of may be left half made. If the computer does not answer within 30 seconds, the server ends the run, and the program may still be running there.",
  "transcript.forceUnreachable":
    "The server could not be reached, so the force stop was not sent. Try again when you are back online.",
  "transcript.forceStoppedBy": "Force stopped by {name}.",
  "transcript.stopUnconfirmed":
    "The server ended it: the computer did not answer. The program may still be running there.",

  // How much of agents' work shows: the timeline's menu and Account settings.
  "transcript.shows": "Agents' work",
  "transcript.shows.all": "Everything",
  "transcript.shows.quiet": "Quiet",
  "transcript.shows.messages": "Messages only",
  "transcript.showsLead":
    "How much of an agent's work a task's timeline shows. Everything: all it did. Quiet: its words, with work that went well only counted. Messages only: its words, questions and errors. Its plan shows in each.",

  "transcript.newActivity": "New activity",
  // Asking a run that came to nothing again (run.retry): the same request, for you.
  "transcript.retry": "Retry",
  "transcript.runActions": "Run options",
  // Starting an agent's conversation on a task afresh (conversation.fresh), from a run's menu or the comment box's.
  "transcript.freshFromHere": "New session…",
  "transcript.freshWith": "New session of {agent}…",
  "transcript.fresh": "Start new session",
  "transcript.freshTitle": "Start a new session of {agent}?",
  "transcript.freshBody":
    "{agent}'s next run on {key} starts its program afresh: it won't remember what was said in its earlier runs here, and that can't be undone. The task, its comments and its files stay, and it can read them. Nothing runs until someone writes to {agent}, assigns it, or presses Retry on its last run.",
  "transcript.freshBodyChat":
    "{agent}'s next run in this chat starts its program afresh, with a new session; it is given the chat's latest messages, not the rest of what its earlier runs did. That can't be undone. Nothing runs until you write to {agent}, a task from this chat moves on, or someone presses Retry on its last run.",
  // Told to screen readers as the timeline changes.
  "transcript.say.run": "{agent}: {state}",
  "transcript.say.message": "New message from {name}",
  "transcript.say.fresh": "{agent} starts a new session from here",
  "transcript.say.taken": "{agents} took a queued message",
};
