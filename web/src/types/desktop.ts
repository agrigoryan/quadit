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
 * This computer as `quadit runner status --json` says it: what is on it,
 * with no server asked (internal/runner/status.go, Status, the one
 * definition of this shape). Its token is never in it.
 */
export interface ComputerDetail {
  version: string;
  /** Null when this computer is not set up to run agents. */
  setup: {
    server: string;
    workspace: { id: string; slug: string; name: string };
    computer: { id: string; name: string };
  } | null;
  /** Whether a runner serves this computer now, the app's or another. */
  serving: boolean;
  folders: { project_id: string; project: string; path: string; label: string; tied: boolean }[];
  /** The agent programs as they were last looked at (`--probe` looks now). */
  programs: {
    program: string;
    found: boolean;
    version: string;
    signed_in: boolean;
    /** How it is signed in; "unknown" often (a key in the environment, a cloud provider). */
    sign_in: "subscription" | "api_key" | "unknown";
    /** When it was looked at (RFC 3339); absent or empty when it never was. */
    probed_at?: string;
  }[];
  runs: { run: string; task: string; agent: string; state: string; words: string; since: string; folder: string }[];
  closed: { why: string; folder: string; run: string; task: string; words: string }[];
}

/**
 * Where the app's agents on this computer stand (main/runner.ts): off (not
 * set up, or turned off), starting, serving, served by another runner (one
 * started in a terminal), removed on the server, or failed.
 */
export type ComputerState = "off" | "starting" | "serving" | "elsewhere" | "removed" | "failed";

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
      detail: ComputerDetail;
      /** Why it failed, and the last lines of its log; empty otherwise. */
      reason: string;
      log: string[];
    }
  | { for: "workspace"; workspace: string; name: string }
  | { for: "server"; name: string };

/**
 * What a server's page asks of the app about this computer, for its
 * workspace (`workspace`, its id: the setup is matched by it). The app does what needs the computer;
 * the page what needs the person's sign-in (making the computer on the
 * server, pausing it).
 */
export type ComputerRequest =
  /** With `probe`, the agent programs are looked at now, which can take a while. */
  | { kind: "status"; workspace: string; probe?: boolean }
  /**
   * Sets this computer up as the computer the page just made on its server,
   * after the person allowed it in the app's own question; its token goes
   * to the quadit command's standard input and is kept nowhere.
   */
  | {
      kind: "setUp";
      workspace: string;
      /** The workspace's slug, which the quadit command sets the computer up with. */
      slug: string;
      workspaceName: string;
      computer: string;
      name: string;
      token: string;
    }
  | { kind: "pickFolder"; workspace: string; project: string }
  | { kind: "removeFolder"; workspace: string; project_id: string }
  | { kind: "turnOn"; workspace: string }
  | { kind: "turnOff"; workspace: string }
  /** Removes this computer from its server and from here; with `local`, from here only (the server cannot be reached). */
  | { kind: "forget"; workspace: string; local?: boolean }
  | { kind: "showLog"; workspace: string };

/** How a request about this computer went: done, and where the computer stands now; or refused, and why. */
export type ComputerAnswer = { ok: true; status: ComputerStatus } | { ok: false; message: string };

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
