// Strings for a project's Source (settings/projects/source.tsx): where its
// code is on the machine that runs the agents, how agents work in it, how
// their work is merged and pushed, its state as last checked, and changing
// it, which that machine does when nothing is in use.

export const sourceStrings = {
  "project.tab.source": "Source",

  "source.lead":
    "Where this project's code is on the machine that runs the agents, and how they work in it. Agents start on its tasks and in its agent chat once it is set and ready.",
  "source.none": "No folder is set, so this project's agents do not start.",
  "source.noneAdmin": "Set the folder of this project's code to let its agents start.",
  "source.set": "Set its folder",
  "source.setGit": "Clone repository",
  "source.change": "Change",
  "source.remove": "Remove",
  "source.check": "Check again",
  "source.checkingNow": "Checking…",
  "source.repin": "Take it as it is now",

  "source.kind": "Source type",
  "source.kind.local": "Local folder on host",
  "source.kind.git": "Git repository (server-managed clone)",
  "source.url": "Repository URL",
  "source.urlHint":
    "HTTPS or SSH URL (never put tokens in the URL). Quadit clones it into its own data folder and pushes after each merge.",
  "source.urlBad": "Give a valid https://, ssh://, or git@host:path URL without embedded credentials",
  "source.secret": "Authentication secret",
  "source.secretNone": "None (public repo or host SSH key)",
  "source.secretHint": "Optional workspace secret sent as an HTTPS token during clone, fetch, and push.",
  "source.subfolder": "Subfolder",
  "source.subfolderHint": "Optional relative folder inside the repository (for monorepos).",
  "source.gitPushFixed": "Server-managed clones always push to origin after merging so work is never trapped on disk.",
  "source.path": "Folder",
  "source.pathHint":
    "Its full path on the machine that runs the agents, which may not be this one. For a git repository, its top folder.",
  "source.rootsHint": "Inside one of the folders this workspace may use: {roots}.",
  "source.rootsNone": "Only an install admin can set this project's folder.",
  "source.outside_roots": "That folder is not inside the folders this workspace may use: {roots}.",
  "source.outsideRoots": "Outside the folders this workspace was given",
  "source.outsideRootsHint":
    "The install's admin took that folder away from this workspace since. The project goes on using it; its admins can no longer set it again.",
  "source.choose": "Choose…",
  "source.chooseLabel": "Choose the folder on this computer",
  "source.pathBad": "A full path: /home/you/code/game, or C:\\code\\game on Windows",
  "source.mode": "How agents work in it",
  "source.mode.worktree": "Each task on a branch of its own",
  "source.mode.worktreeHint":
    "Tasks go on side by side, each in its own copy of the folder, on a branch made from the base branch. In the agent chat, the agent works in the folder itself and merges the finished branches there. It needs a git repository with a commit.",
  "source.mode.in_place": "In the folder itself",
  "source.mode.in_placeHint":
    "Agents work in the folder itself, on whatever branch it is on, one at a time. Quadit merges and pushes nothing.",
  "source.base": "Base branch",
  "source.baseHint":
    "Each task's branch is made from it. Leave it empty for the default branch: origin's, or the one the folder is on when there is no remote.",
  "source.baseBad": "Not a branch name git takes",
  "source.merge": "Merging finished work",
  "source.merge.auto": "Merge by itself",
  "source.merge.ask": "Ask a person first",
  "source.push": "Pushing",
  "source.push.after_merge": "Push to origin after merging",
  "source.push.never": "Never push",

  "source.isolation.worktree":
    "Each task's agent works in its own copy of the folder, on a branch made from {base}, apart from the others. In the agent chat, the agent works in {path} itself. {merge}",
  "source.isolation.in_place":
    "Every agent works in {path} itself, one at a time, on the branch it is on: they share its files with each other and with anyone else who works in it.",
  "source.isolation.merge.auto.after_merge":
    "Into {base}, the agent in the agent chat merges what it handed off without asking, and a task you assign directly merges when its agent finishes; then {base} is pushed to origin if only the tasks' work would go.",
  "source.isolation.merge.auto.never":
    "Into {base}, the agent in the agent chat merges what it handed off without asking, and a task you assign directly merges when its agent finishes; nothing is pushed.",
  "source.isolation.merge.ask.after_merge":
    "Before merging into {base}, the agent in the agent chat asks you first, and a task you assign directly waits for your Merge; then {base} is pushed to origin if only the tasks' work would go.",
  "source.isolation.merge.ask.never":
    "Before merging into {base}, the agent in the agent chat asks you first, and a task you assign directly waits for your Merge; nothing is pushed.",
  "source.defaultBase": "the default branch",

  "source.state.unchecked": "Not checked yet",
  "source.state.checking": "Checking",
  "source.identity.repository": "Merge commits are made as the repository's own git identity.",
  "source.identity.quadit":
    "Merge commits are made as Quadit <quadit@localhost>: git has no name and email set for this repository. Set user.name and user.email there to have them made as yours.",
  "source.state.ready": "Ready",
  "source.state.missing": "Not there",
  "source.state.not_a_folder": "Not a folder",
  "source.state.not_a_repository": "Not a git repository",
  "source.state.not_top": "Not the repository's top folder",
  "source.state.base_missing": "Base branch not there",
  "source.state.unreadable": "Cannot be read",
  "source.state.unknown": "Could not be checked",
  "source.state.inside_data": "Inside Quadit's own data",
  "source.state.changed": "Changed",
  "source.state.conflict": "Overlaps another source",
  "source.why.unchecked": "The machine that runs the agents has not looked at it yet. Agents wait until it has.",
  "source.why.checking": "The machine that runs the agents is looking at it. Agents wait until it has.",
  "source.why.ready": "Agents start in it.",
  "source.why.missing": "Nothing is at this path on the machine that runs the agents. Agents wait until it is there.",
  "source.why.not_a_folder": "This path is a file, not a folder. Agents wait until it is fixed.",
  "source.why.not_a_repository":
    "A branch for each task needs a git repository with a commit, and this folder is not one. Agents wait until it is, or until it is set to work in the folder itself.",
  "source.why.not_top":
    "This folder is inside a repository, not its top folder. Agents wait until the source is the top folder.",
  "source.why.base_missing": "The base branch {base} is not in the repository. Agents wait until it is there.",
  "source.why.unreadable": "Quadit cannot read this folder. Agents wait until it can.",
  "source.why.unknown": "The check did not finish. Agents wait until a check does.",
  "source.why.inside_data": "This folder is inside Quadit's own data. Set another one.",
  "source.why.changed":
    "Another folder or repository is at this path now, not the one set. Agents wait: take it as it is now, or set another place.",
  "source.why.conflict": "It overlaps another source: {words}. Agents wait until one of them moves.",
  "source.checked": "Checked {time}",

  "source.pending.source_set": "Changing the folder: waiting for the machine that runs the agents.",
  "source.pending.source_clear": "Removing the folder: waiting for the machine that runs the agents.",
  "source.pending.source_repin": "Taking the folder as it is now: waiting for the machine that runs the agents.",
  "source.pendingHint": "Agents of this project wait until it is done.",
  "source.refused.source_set": "The folder was not changed.",
  "source.refused.source_clear": "The folder was not removed.",
  "source.refused.source_repin": "The folder was not taken as it is now.",

  "source.inUse": "In use now: {what}. Until they end, the folder cannot be changed, removed or taken as it is now.",
  "source.trees": "Open branches",
  "source.treesHint":
    "Changing or removing the folder, or taking it as it is now, leaves these behind: they stay on that machine as they are, and Quadit no longer looks after them.",
  "source.tree": "{key}: {branch} from {base}",
  "source.treeForeign": "of an earlier machine",
  // A tree of a task in a project the reader cannot read: the server leaves its key out.
  "source.treeHiddenTask": "A task you cannot see",

  "source.formTitle": "The folder of {project}",
  "source.save": "Save",
  "source.abandonTitle": "Leave {n} open branch behind? | Leave {n} open branches behind?",
  "source.abandonBody":
    "Changing the folder leaves these branches behind. The folders their agents worked in stay on that machine as they are, with any work not merged. Quadit no longer looks after them, and their tasks do not go on in them.",
  "source.abandonConfirm": "Change all the same",
  "source.removeTitle": "Remove {project}'s folder?",
  "source.removeBody":
    "Agents of {project} stop starting until another folder is set. Nothing on that machine is deleted.",
  "source.repinTitle": "Take {path} as it is now?",
  "source.repinBody":
    "Quadit takes the folder now at this path as the project's source, and checks it. Sessions begun in the old one do not go on.",

  "source.source_changed": "The folder was changed meanwhile. It is shown as it is now: look, then try again.",
  "source.worktrees_live": "The open branches changed meanwhile. They are shown as they are now: look, then try again.",
  "source.unpushed_work":
    "This git source has unpushed merged commits in its server-managed clone. Push or resolve them before replacing or removing it.",
};
