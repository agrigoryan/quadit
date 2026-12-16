// What the app's own bundled pages (the first run, the server list, the sign-in
// bar, the find bar, the connection error, setup, the menu-bar panel and quick
// capture) may ask of the app, through the preload src/preload/pages.ts. The server's
// web pages never see this: they get only the bridge of the contract.

import type { ComputerState, DesktopOutcome, DesktopSummary } from "@/shared/bridge";

export interface ServerView {
  id: string;
  name: string;
  origin: string;
  /** How its address carries what is said: see src/main/origins.ts, transportOf. */
  transport: "secure" | "local" | "insecure";
  /** Whether it is the server the app runs on this computer (LocalServerView). */
  local: boolean;
}

/** Where the server the app runs on this computer stands (src/main/local-server.ts). */
export type LocalState =
  | { kind: "stopped" }
  | { kind: "starting" }
  | { kind: "running" }
  /** `log` is the last lines of the server's log. */
  | { kind: "failed"; reason: string; log: string[] };

export type LocalControl = "start" | "stop" | "restart";

/** The server the app can run on this computer. */
export interface LocalServerView {
  /** Whether this build can run one: it carries a Quadit server (not a run from source without one). */
  available: boolean;
  /** Its id in the server list; null when it is not in the list (never set up, or removed). */
  serverId: string | null;
  state: LocalState;
  /** Its data folder, kept when it is removed from the list. */
  dataDir: string;
  /** It was set up before and removed from the list: running it again uses the data it left. */
  dataKept: boolean;
}

/** How a server answered just now; see src/main/probe.ts for what each fit means. */
export type ServerStatus =
  { reachable: true; version: string; fit: "ok" | "old-server" | "new-server" } | { reachable: false; reason: string };

/** `insecure`: refused only because the address is plain http elsewhere; asking again with allowInsecure adds it. */
export type AddResult = { ok: true; server: ServerView } | { ok: false; error: string; insecure?: true };

/** A quadit://open link named a server that is not added yet: the server list offers to add it. */
export interface Invitation {
  origin: string;
}

/** A workspace one of a server's windows shows, as its page published it. */
export interface SummaryView {
  serverId: string;
  serverName: string;
  summary: DesktopSummary;
  /** Whether its page takes requests: a server whose web app is older than the app's does not. */
  listening: boolean;
}

export interface SetupState {
  setupDone: boolean;
  captureShortcut: boolean;
  /** The quick-capture key, as Electron names it. */
  shortcut: string;
  /** Why the key could not be taken, when it is on and could not be. */
  shortcutError?: string;
  /** The servers a window has shown a workspace of: signed in. */
  signedIn: string[];
  /** Whether the app starts when the person logs in; null where the app does not offer it (login-item.ts). */
  openAtLogin: boolean | null;
}

export type CaptureWhat = "task" | "page";

/** Where quick capture puts what it makes; the last one is offered again. */
export interface CaptureTarget {
  serverId: string;
  workspaceId: string;
  /** A project's key; null for no project, which only a page may have. */
  project: string | null;
  what: CaptureWhat;
}

/** Why something was refused. */
export type Refused = { ok: false; error: string };

export interface PagesApi {
  listServers(): Promise<ServerView[]>;
  checkServer(id: string): Promise<ServerStatus>;
  /** Adds a server; one at a plain http address beyond this computer and private networks only with `allowInsecure`. */
  addServer(address: string, name: string, allowInsecure?: boolean): Promise<AddResult>;
  removeServer(id: string): Promise<void>;
  openServer(id: string): Promise<void>;
  /** Starts the sign-in through the system browser for that server. */
  signIn(id: string): Promise<void>;
  /** The pending invitation from a link, given once. */
  takeInvitation(): Promise<Invitation | null>;
  /** Calls `listener` when the list of servers changes or an invitation arrives. */
  onChanged(listener: () => void): void;
  /** Hides the sign-in bar of the window it sits in. */
  dismissSignInBar(): void;
  /** Loads again the server's page that the connection error it sits over is about. */
  retryServer(): void;

  localServer(): Promise<LocalServerView>;
  /**
   * The first run's Welcome (desktop contract §10): sets Quadit up on this
   * computer, starting the server here (or the one set up before), making its
   * owner, named `name` (signing in, for one set up before), and loading its
   * workspace in the window the first run shows over.
   */
  setUpHere(name: string): Promise<{ ok: true } | { ok: false; error: string }>;
  /**
   * The first run's other way: adds the server at `address` (as addServer),
   * whose window, the one the first run showed over, opens on its sign-in
   * page; that ends the first run.
   */
  connectServer(address: string, allowInsecure?: boolean): Promise<AddResult>;
  /** Takes the first run away, showing the window under it; it never comes back by itself. */
  endFirstRun(): Promise<void>;
  controlLocalServer(control: LocalControl): Promise<void>;
  /** Shows the local server's data folder, or its log, in the system's file manager. */
  showLocalServerFiles(what: "data" | "log"): Promise<void>;

  /** The workspaces the server windows show now. */
  summaries(): Promise<SummaryView[]>;
  /** The agents on this computer, for the panel's line: null when this computer is not set up, or for a server the app does not list. */
  agentsHere(): Promise<AgentsHereView | null>;
  /** Opens a server's window at `path`, a page of its web app. */
  openPath(serverId: string, path: string): Promise<void>;
  /** The panel's button on a decision waiting on the person, or on a run (Stop): carried out by the workspace's own page. */
  act(serverId: string, workspaceId: string, action: { request: string; text?: string }): Promise<DesktopOutcome>;
  /** The panel is `height` pixels tall as drawn: the app sizes it to that, up to its most, past which it scrolls. */
  fitPanel(height: number): Promise<void>;
  /** Opens quick capture, for a new task. */
  openCapture(): Promise<void>;

  /** Makes a task or a page through the workspace's window, and remembers where. */
  capture(c: CaptureTarget & { title: string; body: string }): Promise<DesktopOutcome>;
  lastCapture(): Promise<CaptureTarget | null>;

  /** Shows the first run's Welcome, where Quadit is set up on this computer or a server is connected to. */
  showWelcome(): Promise<void>;
  /** The full name of the person's account on this computer, which Welcome offers as their name. */
  accountName(): Promise<string>;

  setupState(): Promise<SetupState>;
  saveSetup(s: { setupDone?: boolean; captureShortcut?: boolean }): Promise<SetupState>;
  /** Starts the app at login, or no longer (login-item.ts). */
  setOpenAtLogin(on: boolean): Promise<SetupState>;
  testNotification(): Promise<void>;
  /** Opens the system's notification settings; false where the app knows none to open. */
  openNotificationSettings(): Promise<boolean>;

  /**
   * The find bar's search of the page under it, for `text` (at most
   * FIND_TEXT_MAX characters; empty clears it): the match after the one
   * shown, or before it when not `forward`. What it found comes to onFind.
   */
  find(text: string, forward: boolean): Promise<void>;
  /** Takes the find bar away, its matches cleared and the keys back on the page. */
  closeFind(): Promise<void>;
  /** Calls `listener` with what the app tells the find bar this page is. */
  onFind(listener: (news: FindNews) => void): void;
}

/**
 * The agents on this computer as the app's own runner has them
 * (main/runner.ts): the server and workspace they serve, and its state.
 */
export interface AgentsHereView {
  serverId: string;
  /** The workspace's slug and name. */
  slug: string;
  workspace: string;
  state: ComputerState;
}

/**
 * What the app tells the find bar (main/find-bar.ts): to take the keys, its
 * text selected (Find… asked again); or what the search for `text` found,
 * the match shown being `active` (from 1) of `matches`.
 */
export type FindNews = { kind: "focus" } | { kind: "found"; text: string; active: number; matches: number };

/** The longest text the find bar searches for. */
export const FIND_TEXT_MAX = 500;

/** The IPC channels of this API: "pages:" and the method's name, the one the app sends changes on, and the find bar's. */
export const PAGES_CHANNEL = "pages:";
export const PAGES_CHANGED = "pages:changed";
export const PAGES_FIND = "pages:find-news";

declare global {
  interface Window {
    quaditPages?: PagesApi;
  }
}
