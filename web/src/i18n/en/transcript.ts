// An agent's run in a task's timeline: its block, its transcript (the
// agent's words and its work, folded per stretch), its facts, stopping it,
// and how much of it shows.

export const transcript = {
  // A run's block, named for screen readers: "@ada's work: Ann assigned it".
  "transcript.block": "{agent}'s work: {title}",
  // On a block under a comment written as the run worked, after the agent's name.
  "transcript.goesOn": "continued",
  "transcript.goesOnBlock": "{agent}'s work, continued",
  "transcript.details": "Details",
  "transcript.detailsHide": "Hide details",
  "transcript.showWork": "Show what it did",
  "transcript.hideWork": "Hide what it did",
  "transcript.reading": "Reading what it did…",
  "transcript.readFailed": "Could not read what it did: {why}",
  "transcript.readStuck": "the server's answer could not be followed",
  "transcript.showEarlier": "Show earlier ({n})",
  "transcript.newSession": "{agent} started afresh: it does not remember what is above",
  "transcript.turnedTo": "{agent} works with {provider} from here",
  "transcript.took": "took {duration}",
  // Nothing has come of it for longer than a start takes.
  "transcript.silent": "Nothing from {agent} for {duration}, longer than usual. You can stop it and ask again.",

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
  "transcript.facts.branch": "Branch",
  "transcript.facts.branchFrom": "{branch} from {base}",
  "transcript.atWork": "{agent} at work",
  "transcript.files": "Changed a file | Changed {n} files",
  "transcript.filesMain":
    "Changed a file in the project's folder while it worked | Changed {n} files in the project's folder while it worked",
  "transcript.filesAll": "Show all {n}",
  "transcript.filesListed": "Show all {n} listed",
  "transcript.filesFewer": "Show fewer",
  "transcript.filesMore": "and {n} more | and {n} more",

  // Stopping a run.
  "transcript.forceStop": "Force stop",
  "transcript.forceStopping": "Force stopping…",
  "transcript.forceStopTitle": "Force stop {agent}?",
  "transcript.forceStopBody":
    "Quadit ends it at once, without letting it finish what it is doing: changes it was in the middle of may be left half made.",
  "transcript.forceUnreachable":
    "The server could not be reached, so the force stop was not sent. Try again when you are back online.",
  "transcript.forceStoppedBy": "Force stopped by {name}.",
  "transcript.stopUnconfirmed":
    "Quadit could not confirm that it ended, so new work may wait until it has. An install admin sees it in Admin → Agents, under Held.",

  // How much of agents' work shows: the timeline's menu and Account settings.
  "transcript.shows": "Agents' work",
  "transcript.shows.all": "Everything",
  "transcript.shows.quiet": "Quiet",
  "transcript.shows.messages": "Messages only",
  "transcript.showsLead":
    "How much of an agent's work a task's timeline shows. Everything: all it did. Quiet: its words, with its work only counted; a count opens to what failed. Messages only: its words and questions, and how much failed, which opens. Its plan shows in each.",

  "transcript.newActivity": "New activity",
  // Asking a run that came to nothing again (run.retry): the same request, for you.
  "transcript.retry": "Retry",
  // The same of one that was cut short: it goes on from where it was.
  "transcript.continue": "Continue",
  "transcript.runActions": "More for {agent}",
  // Starting an agent's conversation on a task afresh (conversation.fresh), from a run's menu or the comment box's.
  "transcript.freshFromHere": "Reset context…",
  "transcript.freshWith": "Reset {agent}'s context…",
  "transcript.fresh": "Reset context",
  "transcript.freshTitle": "Reset {agent}'s context?",
  "transcript.freshBody":
    "{agent} starts with a fresh context on {key}: it won't remember what was said here before, and that can't be undone. The task, its comments and its files stay, and it can read them. Nothing starts until someone writes to {agent}, assigns it, or presses Retry.",
  // Told to screen readers as the timeline changes.
  "transcript.say.run": "{agent}: {state}",
  "transcript.say.message": "New message from {name}",
  "transcript.say.fresh": "{agent}'s context was reset",
  "transcript.say.taken": "{agents} took a waiting message",
};
