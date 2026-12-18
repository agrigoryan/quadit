// The desktop bridge as the contract fixes it (section 3, and section 5 with
// the shapes of desktop-features-design.md, section B), the IPC channels the
// preload uses to carry it to the main process, and the shape a message
// must have to be kept. Both sides hold a message to that shape: the preload
// so that a page cannot make the app copy megabytes across, the main process
// because the preload is the page's process and cannot be trusted.
//
// One rule for every shape: text that is only shown is cut short; a string
// the app hands back or uses as an address (a request, a path, an id, a key)
// refuses the whole message when it is too long, since cut short it would
// mean something else; a long list keeps its first items.

/** A button the page defines; the app hands `request` back unchanged when the person presses it. */
export interface DesktopAction {
  label: string;
  request: string;
}

export interface DesktopNotification {
  title: string;
  body: string;
  /** Where clicking it goes: a path on the same server, starting with "/". */
  path: string;
  /** A notification with the tag of an earlier one replaces it. */
  tag?: string;
  /** The inbox item's id: the app shows each once, whichever of a server's windows tells it. */
  id?: string;
  /** Buttons on the notification (macOS only; ignored elsewhere). */
  actions?: DesktopAction[];
  /** An inline reply field (macOS only); the text typed comes back with `request`. */
  reply?: { placeholder: string; request: string };
}

export type AgentState = "working" | "waiting" | "has_work" | "idle";

/** What a window's workspace looks like to the app's own pages (the panel, quick capture). */
export interface DesktopSummary {
  workspace: { id: string; slug: string; name: string };
  /** Decisions waiting on me, newest first. */
  waiting: { title: string; detail: string; path: string; actions: DesktopAction[] }[];
  /** Agents in the workspace. */
  agents: {
    id: string;
    handle: string;
    name: string;
    state: AgentState;
    detail: string;
    path: string;
  }[];
  /** Projects I may create tasks in, for quick capture. */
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

/** What the person asked for in the app, handed to the page that is to do it. */
export type DesktopRequest =
  | { kind: "action"; request: string; text?: string }
  | { kind: "capture"; project: string | null; what: "task" | "page"; title: string; body: string };

/** How a request went: done, with the page it made or that shows it when there is one; or refused, and why. */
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

/**
 * What a server's page asks of the app about this computer, for its
 * workspace (`workspace`, its id: the setup is matched by it). The app does what needs the computer;
 * the page what needs the person's sign-in (making the computer on the
 * server, pausing it).
 */
/** How a folder of this computer works: each task in a worktree of its own, or in the folder itself. */
export type FolderMode = "worktree" | "in_place";

/** Whether a chat's agent merges a worktree folder's finished branches into its base by itself, or asks first. */
export type FolderMerge = "auto" | "ask";

/** Whether it then pushes the base to origin, or leaves that to the person. */
export type FolderPush = "after_merge" | "never";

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
   * Ties a folder chosen in the system's dialog to the project `project`
   * (its key): with `mode`, worktree or in place (absent: the quadit command
   * decides by the folder), and with `base`, the branch each task's worktree
   * is made from (absent: origin's default branch).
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
 *     `words` say why in its own sentence (a run works in it, it is not as
 *     Quadit made it);
 *   - worktree_holds: it did not, because the worktree holds work found
 *     nowhere else, and `words` say what, as the command said it: what
 *     removing it all the same (`discard`) loses;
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
  /** App version, e.g. "0.1.0". */
  version: string;
  /** Show a native notification; clicking it focuses the window and navigates to `path`. */
  notify(n: DesktopNotification): void;
  /**
   * Kept for the pages that call it, and does nothing: the app's number (on
   * the menu-bar icon and the Dock) is what waits on the person, which it
   * reads from the summary (waitsOnYou), not the unread count.
   */
  setBadge(count: number, workspace?: string): void;
  /** Replaces this window's summary; null takes it back (signed out, shell gone). */
  publish(summary: DesktopSummary | null): void;
  /** The one handler for requests the person made in the app; gives the function that stops it. */
  onRequest(handler: (request: DesktopRequest) => Promise<DesktopOutcome>): () => void;
  /**
   * Opens `path`, a page of the web app on this page's own server, in the
   * person's browser: what the app's window cannot finish (connecting an
   * account with a provider, whose page opens in the browser) is done there.
   */
  openInBrowser?(path: string): void;
  /** Asks the app about this computer, which runs agents for one workspace of one server. */
  computer?(request: ComputerRequest): Promise<ComputerAnswer>;
}

export const BRIDGE_NOTIFY = "bridge:notify";
/** Page to app: a summary, or null. */
export const BRIDGE_PUBLISH = "bridge:publish";
/** App to page: `{id, request}`. */
export const BRIDGE_REQUEST = "bridge:request";
/** Page to app: `{id, outcome}`. */
export const BRIDGE_OUTCOME = "bridge:outcome";
/** Page to app: whether the page has a request handler now. */
export const BRIDGE_LISTENING = "bridge:listening";
/** Page to app: a path of the web app on the page's own server, to open in the browser (appPage). */
export const BRIDGE_OPEN_IN_BROWSER = "bridge:open-in-browser";
/** Page to app, answered: a ComputerRequest, its answer a ComputerAnswer. */
export const BRIDGE_COMPUTER = "bridge:computer";
/**
 * The preload to the app, synchronously: the origin of the server whose
 * window it runs in ("" when none). Asked at each page load, so a window made
 * before its server is known (the first run's) gets it once it is.
 */
export const BRIDGE_ORIGIN = "bridge:origin";

const TITLE_MAX = 200;
const BODY_MAX = 1000;
const PATH_MAX = 2048;
const ID_MAX = 200;
const COUNT_MAX = 99_999;
/** The most of each list a summary carries (SummaryList), the rest counted. */
const LIST_MAX = 10;
const LABEL_MAX = 40;
const REQUEST_MAX = 500;
const PLACEHOLDER_MAX = 80;
const MESSAGE_MAX = 500;
const NOTE_ACTIONS_MAX = 3;
const WAITING_MAX = 20;
const WAITING_ACTIONS_MAX = 6;
const AGENTS_MAX = 50;
const PROJECTS_MAX = 200;
/** The longest reply text the app hands to a page. */
export const REPLY_MAX = 10_000;

const AGENT_STATES: readonly string[] = ["working", "waiting", "has_work", "idle"] satisfies AgentState[];

/** Thrown by the readers below when a message is not kept; caught only by `kept`. */
const refused = new Error("refused");

function kept<T>(read: () => T): T | null {
  try {
    return read();
  } catch (err) {
    if (err === refused) return null;
    throw err;
  }
}

function record(raw: unknown): Record<string, unknown> {
  if (typeof raw !== "object" || raw === null || Array.isArray(raw)) throw refused;
  return raw as Record<string, unknown>;
}

/** Text that is only shown: cut short. */
function shown(raw: unknown, max: number): string {
  if (typeof raw !== "string") throw refused;
  return raw.slice(0, max);
}

/** A string handed back or used as an address: refused when too long. */
function exact(raw: unknown, max: number): string {
  if (typeof raw !== "string" || raw.length > max) throw refused;
  return raw;
}

function optional<T>(raw: unknown, read: (raw: unknown) => T): T | undefined {
  return raw === undefined ? undefined : read(raw);
}

function list<T>(raw: unknown, max: number, item: (raw: unknown) => T): T[] {
  if (!Array.isArray(raw)) throw refused;
  return raw.slice(0, max).map(item);
}

/** `value` without the keys whose value is undefined, so an absent field stays absent. */
function defined<T extends object>(value: T): T {
  return Object.fromEntries(Object.entries(value).filter(([, v]) => v !== undefined)) as T;
}

function actionOf(raw: unknown): DesktopAction {
  const { label, request } = record(raw);
  return { label: shown(label, LABEL_MAX), request: exact(request, REQUEST_MAX) };
}

/**
 * `raw` as a notification the app keeps, or null when it is none: strings
 * only, nothing coerced. A path, tag or id too long refuses it, since cut
 * short it would name another page, or replace another notification.
 */
export function notificationOf(raw: unknown): DesktopNotification | null {
  return kept(() => {
    const { title, body, path, tag, id, actions, reply } = record(raw);
    return defined({
      title: shown(title, TITLE_MAX),
      body: shown(body, BODY_MAX),
      path: exact(path, PATH_MAX),
      tag: optional(tag, (v) => exact(v, ID_MAX)),
      id: optional(id, (v) => exact(v, ID_MAX)),
      actions: optional(actions, (v) => list(v, NOTE_ACTIONS_MAX, actionOf)),
      reply: optional(reply, (v) => {
        const { placeholder, request } = record(v);
        return { placeholder: shown(placeholder, PLACEHOLDER_MAX), request: exact(request, REQUEST_MAX) };
      }),
    });
  });
}

/**
 * How many things in `summary` wait on the person: the questions asked of
 * them and the tasks that wait on them, the rest beyond each list counted
 * too. A page from before the tasks says only its questions.
 */
export function waitsOnYou(summary: DesktopSummary): number {
  const { waiting, waitingMore = 0, tasks } = summary;
  return waiting.length + waitingMore + (tasks ? tasks.items.length + tasks.more : 0);
}

/** A count a page gives: a whole number from 0 up to a ceiling; refused when it is not a number. */
function countOf(raw: unknown): number {
  if (typeof raw !== "number" || !Number.isFinite(raw)) throw refused;
  return Math.min(Math.max(Math.floor(raw), 0), COUNT_MAX);
}

/** A time a page gives (ms since 1970); refused when it is not one. */
function timeOf(raw: unknown): number {
  if (typeof raw !== "number" || !Number.isFinite(raw) || raw < 0) throw refused;
  return Math.floor(raw);
}

/** A short list a page gives (SummaryList): at most LIST_MAX items, each read by `item`, and how many more. */
function shortList<T>(raw: unknown, item: (raw: unknown) => T): SummaryList<T> {
  const { items, more } = record(raw);
  return { items: list(items, LIST_MAX, item), more: countOf(more) };
}

/** `raw` as a summary the app keeps, as fresh plain data, or null when it is none. */
export function summaryOf(raw: unknown): DesktopSummary | null {
  return kept(() => {
    const { workspace, waiting, waitingMore, tasks, working, agents, projects } = record(raw);
    const ws = record(workspace);
    return {
      workspace: { id: exact(ws.id, ID_MAX), slug: exact(ws.slug, ID_MAX), name: shown(ws.name, TITLE_MAX) },
      waiting: list(waiting, WAITING_MAX, (v) => {
        const item = record(v);
        return {
          title: shown(item.title, TITLE_MAX),
          detail: shown(item.detail, BODY_MAX),
          path: exact(item.path, PATH_MAX),
          actions: list(item.actions, WAITING_ACTIONS_MAX, actionOf),
        };
      }),
      agents: list(agents, AGENTS_MAX, (v) => {
        const agent = record(v);
        if (typeof agent.state !== "string" || !AGENT_STATES.includes(agent.state)) throw refused;
        return {
          id: exact(agent.id, ID_MAX),
          handle: exact(agent.handle, ID_MAX),
          name: shown(agent.name, TITLE_MAX),
          state: agent.state as AgentState,
          detail: shown(agent.detail, BODY_MAX),
          path: exact(agent.path, PATH_MAX),
        };
      }),
      projects: list(projects, PROJECTS_MAX, (v) => {
        const project = record(v);
        return { key: exact(project.key, ID_MAX), name: shown(project.name, TITLE_MAX) };
      }),
      ...defined({
        waitingMore: optional(waitingMore, countOf),
        tasks: optional(tasks, (v) =>
          shortList(v, (i) => {
            const task = record(i);
            return {
              key: exact(task.key, ID_MAX),
              title: shown(task.title, TITLE_MAX),
              who: shown(task.who, LABEL_MAX),
              path: exact(task.path, PATH_MAX),
            };
          }),
        ),
        working: optional(working, (v) =>
          shortList(v, (i) => {
            const run = record(i);
            return defined({
              agent: shown(run.agent, LABEL_MAX),
              key: exact(run.key, ID_MAX),
              title: shown(run.title, TITLE_MAX),
              state: shown(run.state, LABEL_MAX),
              since: timeOf(run.since),
              path: exact(run.path, PATH_MAX),
              stop: optional(run.stop, actionOf),
            });
          }),
        ),
      }),
    };
  });
}

/** `raw` as a page's answer to a request, as fresh plain data, or null when it is none. */
export function outcomeOf(raw: unknown): DesktopOutcome | null {
  return kept((): DesktopOutcome => {
    const { ok, path, message } = record(raw);
    const where = optional(path, (v) => exact(v, PATH_MAX));
    if (ok === false) return defined({ ok, message: shown(message, MESSAGE_MAX), path: where });
    if (ok !== true) throw refused;
    return defined({ ok, path: where });
  });
}

/** `raw` as a request about this computer, as fresh plain data, or null when it is none. */
/**
 * The grammar of each field of a request about this computer, as the
 * server makes them: nothing reaches the quadit command's arguments that
 * could read as a switch, a second line or another value. A workspace's
 * slug may start with a dash: it goes as `--workspace=SLUG`.
 */
export const COMPUTER_FIELDS = {
  /** An id the server makes (a UUID): a workspace's, a computer's, a project's. */
  id: /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/,
  /** A workspace's slug: 2 to 40 lower-case letters, digits and dashes. */
  slug: /^[a-z0-9-]{2,40}$/,
  /** A project's key: 2 to 10 upper-case letters or digits, starting with a letter. */
  project: /^[A-Z][A-Z0-9]{1,9}$/,
  /** A computer's token, as the server makes it (auth.NewAPIToken). */
  token: /^qd_[A-Za-z0-9_-]{8}_[A-Za-z0-9_-]{40}$/,
  /**
   * A base branch: at most 200 of letters, digits and . _ / -, starting
   * with a letter or digit; none of git's forbidden runs (.., //, a
   * part that starts with a dot or ends with .lock, a trailing / or .).
   * The server holds it to all of git's rules besides.
   */
  base: /^(?!.*(?:\.\.|\/\/|\/\.|\.lock(?:\/|$)|[/.]$))[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$/,
} as const;

/** A folder's mode, exactly. */
function modeOf(raw: unknown): FolderMode {
  if (raw !== "worktree" && raw !== "in_place") throw refused;
  return raw;
}

/** A worktree folder's merge, exactly. */
function mergeOf(raw: unknown): FolderMerge {
  if (raw !== "auto" && raw !== "ask") throw refused;
  return raw;
}

/** A worktree folder's push, exactly. */
function pushOf(raw: unknown): FolderPush {
  if (raw !== "after_merge" && raw !== "never") throw refused;
  return raw;
}

/** A field that may be absent, else must be as `read` makes it. */
function absentOr<T>(raw: unknown, read: (v: unknown) => T): T | undefined {
  return raw === undefined ? undefined : read(raw);
}

/** The longest name a computer may have, as the server holds it. */
const COMPUTER_NAME_MAX = 64;

/** A field that must match `pattern`. */
function shaped(raw: unknown, pattern: RegExp): string {
  if (typeof raw !== "string" || !pattern.test(raw)) throw refused;
  return raw;
}

/** A computer's name: one line, no control or formatting characters, nothing around it, at most 64 characters. */
function oneLine(raw: unknown): string {
  if (typeof raw !== "string" || raw.length === 0 || raw.length > COMPUTER_NAME_MAX || raw.trim() !== raw)
    throw refused;
  if (/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(raw)) throw refused;
  return raw;
}

/** A switch: absent, or true or false; anything else is refused rather than read as false. */
function flag(raw: unknown): boolean {
  if (raw === undefined) return false;
  if (typeof raw !== "boolean") throw refused;
  return raw;
}

export function computerRequestOf(raw: unknown): ComputerRequest | null {
  return kept((): ComputerRequest => {
    const fields = record(raw);
    const workspace = shaped(fields.workspace, COMPUTER_FIELDS.id);
    switch (fields.kind) {
      case "status": {
        const request: ComputerRequest = { kind: "status", workspace };
        if (flag(fields.probe)) request.probe = true;
        if (flag(fields.again)) request.again = true;
        return request;
      }
      case "forget":
        return flag(fields.local) ? { kind: "forget", workspace, local: true } : { kind: "forget", workspace };
      case "turnOn":
      case "turnOff":
      case "showLog":
        return { kind: fields.kind, workspace };
      case "setUp":
        return {
          kind: "setUp",
          workspace,
          slug: shaped(fields.slug, COMPUTER_FIELDS.slug),
          computer: shaped(fields.computer, COMPUTER_FIELDS.id),
          name: oneLine(fields.name),
          token: shaped(fields.token, COMPUTER_FIELDS.token),
        };
      case "pickFolder": {
        const mode = absentOr(fields.mode, modeOf);
        const base = absentOr(fields.base, (v) => shaped(v, COMPUTER_FIELDS.base));
        // A base is a worktree's: the quadit command refuses one in place.
        if (base !== undefined && mode === "in_place") throw refused;
        return defined({
          kind: "pickFolder",
          workspace,
          project: shaped(fields.project, COMPUTER_FIELDS.project),
          mode,
          base,
        });
      }
      case "removeFolder":
        return { kind: "removeFolder", workspace, project_id: shaped(fields.project_id, COMPUTER_FIELDS.id) };
      case "setMode": {
        const mode = modeOf(fields.mode);
        const base = absentOr(fields.base, (v) => shaped(v, COMPUTER_FIELDS.base));
        if (base !== undefined && mode === "in_place") throw refused;
        return defined({
          kind: "setMode",
          workspace,
          project_id: shaped(fields.project_id, COMPUTER_FIELDS.id),
          mode,
          base,
        });
      }
      case "setMerging":
        return defined({
          kind: "setMerging",
          workspace,
          project_id: shaped(fields.project_id, COMPUTER_FIELDS.id),
          merge: mergeOf(fields.merge),
          push: pushOf(fields.push),
        });
      case "removeWorktree": {
        const task_id = shaped(fields.task_id, COMPUTER_FIELDS.id);
        return flag(fields.discard)
          ? { kind: "removeWorktree", workspace, task_id, discard: true }
          : { kind: "removeWorktree", workspace, task_id };
      }
      default:
        throw refused;
    }
  });
}

/** The command-line switch through which a server window's preload learns the app version. */
export const VERSION_SWITCH = "--quadit-version=";

declare global {
  interface Window {
    quaditDesktop?: QuaditDesktop;
  }
}
