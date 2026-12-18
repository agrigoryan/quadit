// What the Quadit desktop app gives the pages of a server it opens: its
// preload script sets window.quaditDesktop on the server's own origin, and
// nowhere else. In a browser it is not there. The app's own copy of these
// shapes is desktop/src/shared/bridge.ts; the two are kept the same.
// Status's Go source is internal/runner/status.go.

/** A button the page defines; the app hands `request` back unchanged when the person presses it. */
export interface DesktopAction {
  /** At most 40 characters. */
  label: string;
  /** At most 500 characters; what it means is the page's (shell/desktop-requests.ts), the app only hands it back. */
  request: string;
}

export interface DesktopNotification {
  title: string;
  body: string;
  /** Where clicking it goes: a page of the web app on this server. */
  path: string;
  /** A notification with the tag of an earlier one replaces it. */
  tag?: string;
  /** The inbox item's id: the app shows each once, whichever of its windows tells it. */
  id?: string;
  /** At most 3; shown on macOS only. */
  actions?: DesktopAction[];
  /** A reply box (macOS only); the text comes back with `request`. */
  reply?: { placeholder: string; request: string };
}

/** What this window's workspace looks like to the app's own windows (the panel, quick capture). */
export interface DesktopSummary {
  workspace: { id: string; slug: string; name: string };
  /** Decisions waiting on me, newest first, at most 10 (20 from an older page), each with at most 6 actions. */
  waiting: { title: string; detail: string; path: string; actions: DesktopAction[] }[];
  /** Agents in the workspace, at most 50. */
  agents: {
    id: string;
    handle: string;
    name: string;
    state: "working" | "waiting" | "has_work" | "idle";
    detail: string;
    path: string;
  }[];
  /** Projects I may create tasks in, at most 200, for quick capture. */
  projects: { key: string; name: string }[];
  /** How many more decisions wait on me than `waiting` holds (it holds at most 10). */
  waitingMore?: number;
  /** Tasks that wait on me (no question of theirs is in `waiting`): the task, and the handle of its assignee, who waits ("" for none). */
  tasks?: SummaryList<{ key: string; title: string; who: string; path: string }>;
  /**
   * Runs open now: waiting, working, or done and waiting for an answer; the
   * agent's handle, the task, the state's word, when it started (ms), and
   * Stop where I may stop it.
   */
  working?: SummaryList<{
    agent: string;
    key: string;
    title: string;
    state: string;
    since: number;
    path: string;
    stop?: DesktopAction;
  }>;
}

/** At most 10 of something, newest or most pressing first, and how many more there are. */
export interface SummaryList<T> {
  items: T[];
  more: number;
}

/** Something the person asked for in the app, which the page carries out through its own write paths. */
export type DesktopRequest =
  /** A notification's or the panel's button, with the reply's text (at most 10000 characters) for a reply. */
  | { kind: "action"; request: string; text?: string }
  /** Quick capture; `project` null is allowed only for a page. */
  | { kind: "capture"; project: string | null; what: "task" | "page"; title: string; body: string };

/** How a request went: the page it made, or the server's refusal (at most 500 characters). */
export type DesktopOutcome = { ok: true; path?: string } | { ok: false; message: string; path?: string };

/**
 * This computer as a page of the server and workspace it is set up for is
 * told it (main/computer.ts): labels, states and counts, as the server
 * already has them or as fixed words name them. Never a path, a line of a
 * log or what the quadit command printed.
 */
export interface ComputerView {
  /** The computer as its server knows it. */
  computer: { id: string; name: string };
  /** Whether a runner serves this computer now: the app's, or one in a terminal. */
  serving: boolean;
  /** A folder for each project that has one here, by the label the server shows too (~/game); `tied`: still the folder it was. */
  folders: { project_id: string; project: string; label: string; tied: boolean }[];
  /** The agent programs as they were last looked at; `checked`: they ever were. */
  programs: {
    program: "claude" | "codex";
    found: boolean;
    version: string;
    signed_in: boolean;
    /** How it is signed in; "unknown" often (a key in the environment, a cloud provider). */
    sign_in: "subscription" | "api_key" | "unknown";
    checked: boolean;
  }[];
  /** The runs working or waiting here now, and nothing else: the key of its task, or of its chat (C-7), and the agent's handle ("" when not known). */
  runs: { key: string; agent: string; state: "working" | "waiting" }[];
  /**
   * The folders no run starts in until someone looks, by label, and why:
   * something of a run may still run there (stuck), what became of a run
   * cannot be told (cannot_tell), or an earlier run's program still ends
   * there (busy).
   */
  closed: { folder: string; key: string; why: "stuck" | "cannot_tell" | "busy" }[];
}

/**
 * Where the app's agents on this computer stand (main/runner.ts): off (not
 * set up, or turned off); starting; serving; on, while another runner
 * (one started in a terminal) serves this computer, the app trying again
 * about once a minute to take over (waiting); off, while such a runner
 * serves it (terminal: nothing is pending); no longer accepted by the
 * server (removed: removed there, or set up again elsewhere, its token
 * replaced); failed; or did not stop when told (not_stopped: programs
 * they started may still run).
 */
export type ComputerState =
  "off" | "starting" | "serving" | "waiting" | "terminal" | "removed" | "failed" | "not_stopped";

/** Why the app's runner failed, in fixed words: it could not be started; it stopped on its own, again and again; it was run wrongly. */
export type ComputerTrouble = "could_not_start" | "stopped" | "run_wrongly";

/**
 * This computer as a page of a server is told it (main/computer.ts). A
 * page learns the computer's details only when it is set up for that
 * page's server and workspace; set up for another workspace of the same
 * server, only that workspace's name; for another server, nothing but that.
 * `name` is the name a computer set up here gets (its host name).
 */
export type ComputerStatus =
  | { for: "none"; name: string }
  | {
      for: "here";
      state: ComputerState;
      /** Why it failed; set only when `state` is failed. */
      trouble?: ComputerTrouble;
      view: ComputerView;
    }
  | { for: "workspace"; workspace: string; name: string }
  | { for: "server"; name: string };

/** How a folder of this computer works: each task in a worktree of its own, or in the folder itself. */
export type FolderMode = "worktree" | "in_place";

/** Whether a chat's agent merges a worktree folder's finished branches into its base by itself, or asks first. */
export type FolderMerge = "auto" | "ask";

/** Whether it then pushes the base to origin, or leaves that to the person. */
export type FolderPush = "after_merge" | "never";

/**
 * What a server's page asks of the app about this computer, for its
 * workspace (`workspace`, its id: the setup is matched by it). The app does what needs the computer;
 * the page what needs the person's sign-in (making the computer on the
 * server, pausing it).
 */
export type ComputerRequest =
  /**
   * With `probe`, the agent programs are looked at now, which can take a
   * while; with `again` too (Check again), on the login shell's PATH found
   * anew.
   */
  | { kind: "status"; workspace: string; probe?: boolean; again?: boolean }
  /**
   * Sets this computer up as the computer the page just made on its server,
   * after the person allowed it in the app's own question; its token goes
   * to the quadit command's standard input and is kept nowhere.
   */
  | {
      kind: "setUp";
      workspace: string;
      /** The workspace's slug, which the quadit command sets the computer up with, and the app's question names. */
      slug: string;
      computer: string;
      name: string;
      token: string;
    }
  /**
   * Ties a folder chosen in the app's folder dialog to the project
   * `project` (its key): with `mode`, worktree or in place (absent: the
   * quadit command decides by the folder), and with `base`, the branch each
   * task's worktree is made from (absent: origin's default branch).
   */
  | { kind: "pickFolder"; workspace: string; project: string; mode?: FolderMode; base?: string }
  | { kind: "removeFolder"; workspace: string; project_id: string }
  /**
   * Ties the folder the project (its id) has here again, in `mode` (and
   * from `base`), once the person agreed in the app's own question: its
   * sessions do not resume across modes. A folder no longer the one it was
   * is refused (moved).
   */
  | { kind: "setMode"; workspace: string; project_id: string; mode: FolderMode; base?: string }
  /**
   * Ties the worktree folder the project (its id) has here again, in its
   * mode and from its base as this computer has them, with `merge` and
   * `push`: what a chat's agent does with its tasks' finished branches.
   * Only once the person agreed in the app's own question, which names the
   * base; a folder no longer the one it was is refused (moved), and one
   * not of worktree mode too.
   */
  | { kind: "setMerging"; workspace: string; project_id: string; merge: FolderMerge; push: FolderPush }
  /**
   * Removes the worktree of the task `task_id` (its id) here; refused when
   * it holds work found nowhere else (worktree_holds, with what would be
   * lost), unless `discard`: then the app finds out itself what would be
   * lost, and removes it all the same only once the person agreed in its
   * own question.
   */
  | { kind: "removeWorktree"; workspace: string; task_id: string; discard?: boolean }
  | { kind: "turnOn"; workspace: string }
  | { kind: "turnOff"; workspace: string }
  /** Removes this computer from its server and from here; with `local`, from here only (the server cannot be reached). */
  | { kind: "forget"; workspace: string; local?: boolean }
  | { kind: "showLog"; workspace: string };

/**
 * Why a request about this computer was not done, as fixed words name it:
 *   - unavailable: this copy of the app carries no quadit command;
 *   - unreachable: the computer's server could not be reached, and nothing
 *     was removed;
 *   - serving: a runner serves this computer (one in a terminal);
 *   - open_runs: runs are open here, which removing would leave behind;
 *   - refused: the person said no in the app's question, or was not asked
 *     (a question of this server's is open, or one was just refused);
 *   - not_this_setup: this computer is not set up for this page's
 *     workspace (any more);
 *   - folder: the quadit command refused the chosen folder, and `words`
 *     say why in its own sentence (its tokens blanked);
 *   - old_removed: the setup it had was removed, and the new one failed;
 *   - moved: the project's folder here is no longer the one it was (moved
 *     or replaced): it is chosen again, not changed;
 *   - worktree: the quadit command did not remove a task's worktree, and
 *     `words` say why in its own sentence;
 *   - worktree_holds: it did not, because the worktree holds work found
 *     nowhere else, and `words` say what removing it all the same loses;
 *   - failed: anything else; the runner's log says more (Show log).
 */
export type ComputerFailure =
  | "unavailable"
  | "unreachable"
  | "serving"
  | "open_runs"
  | "refused"
  | "not_this_setup"
  | "folder"
  | "old_removed"
  | "moved"
  | "worktree"
  | "worktree_holds"
  | "failed";

/**
 * How a request about this computer went: done, and where the computer
 * stands now (`kept`: the quadit command could not say just now, and this
 * is what it said last); or not done, and why. `seq` numbers when the app
 * began to read the status it gives: a page keeps the answer with the
 * highest, and drops one older than what it shows (a slow probe begun
 * before a change, answering after it). `said` is, for a worktree's
 * removal, what the quadit command said it did (what went with it, whether
 * its branch stays), its tokens blanked.
 */
export type ComputerAnswer =
  | { ok: true; status: ComputerStatus; kept: boolean; seq: number; said?: string }
  | { ok: false; failure: ComputerFailure; words?: string };

export interface QuaditDesktop {
  /** The app's version, e.g. "0.1.0". */
  version: string;
  /**
   * Shows a native notification; clicking it focuses the window and opens
   * `path` (a page of the web app on this server). `id` is the inbox item's:
   * the app shows each once, whichever of its windows tells it.
   */
  notify(n: DesktopNotification): void;
  /**
   * The unread count of `workspace` (its id), the one this window shows; 0
   * is a count like any other. Without a workspace, the window shows none
   * and its count is taken off. The app counts each workspace once (its
   * newest report), and adds up the servers, for its dock and tray badge.
   */
  setBadge(count: number, workspace?: string): void;
  // The app is released apart from the server: an app older than these two has neither, and gets no summary and no requests.
  /** Replaces this window's summary; null takes it back (signed out, the shell gone). */
  publish?(summary: DesktopSummary | null): void;
  /** The one handler for requests the person made in the app; returns a function that stops it. */
  onRequest?(handler: (r: DesktopRequest) => Promise<DesktopOutcome>): () => void;
  /** Opens `path`, a page of the web app on this server, in the person's browser. Missing in an older app. */
  openInBrowser?(path: string): void;
  /** Asks the app about this computer, which runs agents for one workspace of one server. Missing in an older app. */
  computer?(request: ComputerRequest): Promise<ComputerAnswer>;
}

declare global {
  interface Window {
    quaditDesktop?: QuaditDesktop;
  }
}
