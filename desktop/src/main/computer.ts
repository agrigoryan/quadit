// "Agents on this computer" as the server's pages ask the app about it
// (shared/bridge.ts, ComputerRequest): the rules every request is held to,
// and what the app does for each. The page does what needs the person's
// sign-in (making the computer on its server, pausing it); the app does
// what needs the computer (the runner, runner.ts; folders and status, the
// quadit command, runner-cli.ts).
//
// Where the line is. A page is its server's content: the server is what
// the person added to the app, and what the app's own question lets use
// this computer. So the wall the app holds is the SERVER, its origin: a
// hostile server can serve a page that claims any workspace of its own,
// and nothing in the app can tell. The workspace (matched by its id, as
// the computer's setup has it) keeps honest pages apart; it is no wall
// against their server, and what a server knows already (its own
// workspaces' names) is no leak to it. Against a hostile server, what
// holds: nothing of another SERVER's setup but that one exists; no start
// without the app's question; no program but the bundled quadit, with
// fixed commands; no folder but one chosen in the system's dialog; no
// local path, log line or raw text of the quadit command.
//
// The rules:
//   - A request is answered for the server whose own page asked (the
//     window's server, server-windows.ts), never for the one a page names.
//     This computer runs agents for one workspace of one server. A page of
//     another server learns only that, without a name, and can change
//     nothing of it; a page of another workspace of the same server (by
//     its id) learns that workspace's name, and can change nothing of it
//     either. The one way past is Move it here, which the person agrees to
//     in the app's own question.
//   - Nothing starts agents without the app's own question answered for
//     that setup: Set up and Move ask every time; Turn on asks unless the
//     setup was allowed; the start with the app and the starts again start
//     only a setup that was allowed and is on (runner.ts). The question has
//     fixed words, with the server's full origin and the workspace's slug
//     on lines of their own, as checked; nothing a page worded. Cancel is
//     its default. One question at a time per server; after a refusal, none
//     until the person has used the asking page's window (a click or a key,
//     as the system tells the app: a page cannot make one).
//   - The person's allowing is kept per setup (server, workspace id,
//     computer id: setupKey, runner.ts), once its join worked; forgetting
//     the setup, or removing its server from the app, takes it back.
//   - Each folder is chosen in the system's folder dialog, never named by
//     the page; the quadit command holds it to its rules. A page names only
//     a folder's mode and base (said in the folder dialog's own words), and
//     a task's worktree to remove by the task's id, each held to its form
//     (shared/bridge.ts). A folder whose mode or base changes is the one
//     the command already has, still the folder it was (else refused:
//     moved), and only once the person agreed in the app's own question,
//     which says what the change lets agents do (worktree mode: merging
//     and pushing, said in the folder dialog too). Merging and pushing
//     change the same way, in the mode and from the base the command has,
//     never a page's: the question names the base. A worktree that holds work
//     found nowhere else is removed all the same only once the person
//     agreed in the app's own question, which says what is lost in the
//     command's own words, got by the app itself (the removal tried first
//     without --discard), never a page's. The command's refusal of a
//     folder or of a worktree's removal, what such a removal would lose,
//     and what a removal did, are the only sentences of the command's own
//     a page is given (its tokens blanked), and only a page of the
//     workspace the computer is set up for.
//   - A page is told the computer in a shape made for it (ComputerView):
//     labels, states, counts, fixed reasons (ComputerFailure,
//     ComputerTrouble). No local path, log line or other text of the
//     quadit command crosses.
//   - The computer's token, made by the page, goes to the quadit command's
//     standard input and nowhere else: it is not kept, logged or shown.
//   - Requests that change the computer are carried out one at a time.
//     Before each effect (after its turn came, after each question and
//     folder dialog), the page that asked must still be the same document
//     of the same server; otherwise nothing is done. A question or a folder
//     dialog is shown over the asking page's window, and not without it.

import { type Runner, setupKey } from "@/main/runner";
import { type ComputerDetail, type Done, type RunnerCli, WORKTREE_HOLDS } from "@/main/runner-cli";
import type { Settings } from "@/main/settings";
import {
  COMPUTER_FIELDS,
  type ComputerAnswer,
  type ComputerFailure,
  type ComputerRequest,
  type ComputerStatus,
  type ComputerView,
  type FolderMerge,
  type FolderMode,
  type FolderPush,
} from "@/shared/bridge";

/** The app's own question, in a dialog over the asking page's window: whether the person agrees. */
export interface Question {
  message: string;
  detail: string;
  /** The button that agrees; the other is Cancel. */
  agree: string;
}

export interface ComputerParts<Page> {
  cli: Pick<RunnerCli, "available" | "status" | "add" | "remove" | "removeWorktree">;
  runner: Pick<Runner, "view" | "setUp" | "forget" | "turnOn" | "turnOff" | "noteStatus">;
  /** Where the workspaces allowed to run agents here are remembered. */
  settings: Pick<Settings, "get" | "change">;
  /** The app's question over `page`'s window; false, unasked, when it has none. */
  ask(page: Page, question: Question): Promise<boolean>;
  /** Whether `page` is still the same document of the same server as when it asked. */
  stillHere(page: Page): boolean;
  /** Whether the person used `page`'s window (a click, a key: input the system gave it) since `since` (clock.now). */
  usedSince(page: Page, since: number): boolean;
  /** The time, in milliseconds. */
  now(): number;
  /**
   * The system's folder dialog over `page`'s window, for the folder of
   * `project` (its key), saying `how` agents will work in it; null when
   * cancelled, or when it has no window.
   */
  pickFolder(page: Page, project: string, how: string): Promise<string | null>;
  /** Shows the runner's log in the system's file manager. */
  showLog(): void;
  /** This computer's host name: the name it gets on a server when it is set up. */
  hostName(): string;
}

/** The server whose page asks, by its origin. */
export interface AskingServer {
  origin: string;
}

/** Where the computer's setup is, seen from the asking page's server and workspace. */
type Place = "none" | "here" | "workspace" | "server";

export class Computer<Page> {
  /** The changes under way, one after the other. */
  private changing: Promise<unknown> = Promise.resolve();
  /** The last status the quadit command gave: kept for a status asked when it cannot give one, and said to be kept. */
  private lastGood: { detail: ComputerDetail; seq: number } | null = null;
  /** Counts the status reads begun: each answer carries its read's number. */
  private reads = 0;
  /** The programs' probe under way: one at a time. */
  private probing: Promise<ComputerDetail> | null = null;
  /** The servers with a question open now. */
  private asking = new Set<string>();
  /** When a server's last question was refused: no other is asked until the person used the asking page's window since. */
  private refusedAt = new Map<string, number>();

  constructor(private parts: ComputerParts<Page>) {}

  /** Answers `request`, which `page` of `server` made. Never throws: what goes wrong is a failure of a fixed kind. */
  async handle(server: AskingServer, page: Page, request: ComputerRequest): Promise<ComputerAnswer> {
    if (!this.parts.cli.available) return failed("unavailable");
    try {
      if (request.kind === "status")
        return await this.answer(server, request.workspace, {
          probe: request.probe === true,
          again: request.again === true,
        });
      const change = this.changing.then(() => this.change(server, page, request));
      this.changing = change.catch(() => {});
      return await change;
    } catch {
      return failed("failed");
    }
  }

  private async change(
    server: AskingServer,
    page: Page,
    request: Exclude<ComputerRequest, { kind: "status" }>,
  ): Promise<ComputerAnswer> {
    const { cli, runner, settings } = this.parts;
    const { workspace } = request;
    // Its turn came: the page that asked may be gone meanwhile.
    if (!this.parts.stillHere(page)) return failed("refused");
    const { place, detail } = await this.where(server, workspace);
    if (request.kind === "setUp") {
      const removed = place === "here" && runner.view().state === "removed";
      if (place === "here" && !removed) return failed("not_this_setup");
      const moving = place === "workspace" || place === "server";
      const from = detail.setup;
      const agreed = await this.question(
        server,
        page,
        moving && from
          ? {
              message: "Move the agents on this computer to this server?",
              detail:
                `${checked(server.origin, request.slug)}\n\n` +
                `They run for the workspace ${from.workspace.slug} on ${hostOf(from.server)} now, and this computer is removed there.\n\n` +
                RUN_AS_YOU,
              agree: "Move",
            }
          : {
              message: "Let this server run agents on this computer?",
              detail: `${checked(server.origin, request.slug)}\n\n${RUN_AS_YOU}`,
              agree: "Allow",
            },
      );
      if (!agreed || !this.parts.stillHere(page)) return failed("refused");
      const { computer, name, token } = request;
      // Every check is behind: only now is the setup it had forgotten, when it is replaced.
      const replacing = from && (moving || removed) ? { computer: from.computer.id, local: removed } : undefined;
      const done = await runner.setUp(server.origin, request.slug, { computer, name, token }, { replacing });
      const before = from ? setupKey(from) : "";
      if (!done.ok) {
        if (done.step === "forget") return failed(await this.forgetFailure(done, from?.computer.id ?? ""));
        if (!replacing) return failed(joinFailure(done));
        // The old setup is gone, its allowing with it; the new one failed. Nothing more is tried.
        settings.change({ agentsAllowed: settings.get().agentsAllowed.filter((k) => k !== before) });
        return failed("old_removed");
      }
      // Allowed, kept once the join worked, for this setup only; the old one's taken back.
      const key = setupKey({
        server: server.origin,
        workspace: { id: workspace, slug: request.slug, name: "" },
        computer: { id: computer, name },
      });
      settings.change({
        agentsAllowed: [...settings.get().agentsAllowed.filter((k) => k !== key && k !== before), key],
      });
      runner.turnOn(key);
      return this.answer(server, workspace);
    }
    if (place !== "here" || !detail.setup) return failed("not_this_setup");
    // The computer the app means: every command it runs is held to it (runner-cli.ts, guarded).
    const meant = detail.setup.computer.id;
    switch (request.kind) {
      case "pickFolder": {
        // Worktree mode turns on merging and pushing: the folder dialog says so before a folder is chosen.
        const folder = await this.parts.pickFolder(page, request.project, pickWords(request.mode, request.base));
        if (folder === null) break;
        if (!this.parts.stillHere(page)) return failed("refused");
        const done = await cli.add(meant, request.project, folder, { mode: request.mode, base: request.base });
        if (done.ok) break;
        if (done.code !== 1) return failed("failed");
        if (!(await this.stillMeant(meant))) return failed("not_this_setup");
        // The command's own sentence for the folder: this page's workspace's, about a folder the person chose.
        return failed("folder", done.words);
      }
      case "removeFolder": {
        const done = await cli.remove(meant, request.project_id);
        if (!done.ok) return failed((await this.stillMeant(meant)) ? "failed" : "not_this_setup");
        break;
      }
      case "setMode": {
        // The folder it has, as the quadit command said it a moment ago: tied again as it is, in the mode asked.
        const folder = folderOf(detail, request.project_id);
        if (!folder) return failed("failed");
        // Moved or replaced since it was chosen: chosen again in the folder dialog, never tied again as it is now.
        if (!folder.tied) return failed("moved");
        const agreed = await this.question(server, page, {
          message: "Change how agents work in this folder?",
          detail:
            `${checked(server.origin, detail.setup.workspace.slug)}

` +
            `Project:
${folder.project}

Folder:
${folder.label}

` +
            `${howWords(request.mode, request.base)}.

${MODE_WORDS[request.mode]}

` +
            (request.mode === "worktree"
              ? // A worktree folder tied again keeps its merging and pushing; one becoming one gets the defaults.
                `${folder.mode === "worktree" ? "Merging and pushing stay as they are in this folder." : turnsOn(request.base)}

`
              : "") +
            "A session does not resume across modes: each task's next run starts a new one.",
          agree: "Change",
        });
        if (!agreed || !this.parts.stillHere(page)) return failed("refused");
        // By the project's id: a key the folder was tied with may name another project since.
        // The base the question named: "" is the default branch, never the one the folder had.
        const done = await cli.add(meant, folder.project_id, folder.path, {
          mode: request.mode,
          base: request.mode === "worktree" ? (request.base ?? "") : undefined,
        });
        if (done.ok) break;
        if (done.code !== 1) return failed("failed");
        if (!(await this.stillMeant(meant))) return failed("not_this_setup");
        return failed("folder", done.words);
      }
      case "setMerging": {
        // Its mode and base as this computer has them, never a page's: a worktree folder only, tied again as it is.
        const folder = folderOf(detail, request.project_id);
        if (!folder || folder.mode !== "worktree") return failed("failed");
        if (!folder.tied) return failed("moved");
        const base = folder.base || undefined;
        // Its base exactly as this computer has it ("": the default branch).
        // The page is the server's: pushing to origin, or merging without asking, is agreed to here, in the app.
        const agreed = await this.question(server, page, {
          message: "Change how agents merge and push in this folder?",
          detail:
            `${checked(server.origin, detail.setup.workspace.slug)}

` +
            `Project:
${folder.project}

Folder:
${folder.label}

Base:
${base ?? "the default branch (origin's, or the checkout's own when there is no remote)"}

` +
            `${MERGE_WORDS[request.merge]}

${PUSH_WORDS[request.push]}`,
          agree: "Change",
        });
        if (!agreed || !this.parts.stillHere(page)) return failed("refused");
        const done = await cli.add(meant, folder.project_id, folder.path, {
          mode: "worktree",
          base: base ?? "",
          merge: request.merge,
          push: request.push,
        });
        if (done.ok) break;
        if (done.code !== 1) return failed("failed");
        if (!(await this.stillMeant(meant))) return failed("not_this_setup");
        return failed("folder", done.words);
      }
      case "removeWorktree": {
        // Always first without --discard: what it holds is the command's to say, never the page's.
        const done = await cli.removeWorktree(meant, request.task_id);
        if (done.ok) return { ...(await this.answer(server, workspace)), ...(done.words ? { said: done.words } : {}) };
        if (!(await this.stillMeant(meant))) return failed("not_this_setup");
        if (done.code !== WORKTREE_HOLDS) return done.code === 1 ? failed("worktree", done.words) : failed("failed");
        const lost = lostWords(done.words);
        if (request.discard !== true) return failed("worktree_holds", lost);
        // Removed all the same only once the person agreed, in the app's own question, to lose what the command said.
        const agreed = await this.question(server, page, {
          message: "Remove this worktree and the work in it?",
          detail:
            `${checked(server.origin, detail.setup.workspace.slug)}

` +
            `It holds work found nowhere else, and it is lost:
${lost}

This cannot be undone.`,
          agree: "Remove",
        });
        if (!agreed || !this.parts.stillHere(page)) return failed("refused");
        const gone = await cli.removeWorktree(meant, request.task_id, { discard: true });
        if (gone.ok) return { ...(await this.answer(server, workspace)), ...(gone.words ? { said: gone.words } : {}) };
        if (!(await this.stillMeant(meant))) return failed("not_this_setup");
        return gone.code === 1 ? failed("worktree", gone.words) : failed("failed");
      }
      case "turnOn": {
        const key = setupKey(detail.setup);
        const allowed =
          settings.get().agentsAllowed.includes(key) ||
          (await this.question(server, page, {
            message: "Turn on agents on this computer for this server?",
            detail: `${checked(server.origin, detail.setup.workspace.slug)}\n\n${RUN_AS_YOU}`,
            agree: "Turn On",
          }));
        if (!allowed || !this.parts.stillHere(page)) return failed("refused");
        if (!settings.get().agentsAllowed.includes(key))
          settings.change({ agentsAllowed: [...settings.get().agentsAllowed, key] });
        runner.turnOn(key);
        break;
      }
      case "turnOff":
        await runner.turnOff();
        break;
      case "forget": {
        const key = setupKey(detail.setup);
        const done = await runner.forget(meant, { local: request.local === true });
        if (!done.ok) return failed(await this.forgetFailure(done, meant));
        // Forgotten: the allowing goes with it.
        settings.change({ agentsAllowed: settings.get().agentsAllowed.filter((k) => k !== key) });
        break;
      }
      case "showLog":
        this.parts.showLog();
        break;
    }
    return this.answer(server, workspace);
  }

  /**
   * Asks the person `question` over `page`, for `server`: refused without
   * asking while another question of that server is open, or after one was
   * refused until the person has used the page's window since.
   */
  private async question(server: AskingServer, page: Page, question: Question): Promise<boolean> {
    const refused = this.refusedAt.get(server.origin);
    if (this.asking.has(server.origin)) return false;
    if (refused !== undefined && !this.parts.usedSince(page, refused)) return false;
    this.asking.add(server.origin);
    try {
      const agreed = await this.parts.ask(page, question);
      if (agreed) this.refusedAt.delete(server.origin);
      else this.refusedAt.set(server.origin, this.parts.now());
      return agreed;
    } finally {
      this.asking.delete(server.origin);
    }
  }

  /**
   * Why a forget was not done: exit 5, its server could not be reached; 3,
   * a runner serves; 1, the setup here is no longer `meant`, or runs are
   * open here, or something else.
   */
  private async forgetFailure(done: Extract<Done, { ok: false }>, meant: string): Promise<ComputerFailure> {
    if (done.code === 5) return "unreachable";
    if (done.code === 3) return "serving";
    if (done.code !== 1) return "failed";
    try {
      const { setup, runs } = await this.parts.cli.status();
      if (setup?.computer.id !== meant) return "not_this_setup";
      return runs.some((run) => run.state === "working" || run.state === "waiting") ? "open_runs" : "failed";
    } catch {
      return "failed";
    }
  }

  /** Whether this computer is still set up as `meant`: a command refused with exit 1 may have been refused for not being it. */
  private async stillMeant(meant: string): Promise<boolean> {
    try {
      return (await this.parts.cli.status()).setup?.computer.id === meant;
    } catch {
      return false;
    }
  }

  /** This computer as the page of `server` showing `workspace` may see it. */
  private async answer(
    server: AskingServer,
    workspace: string,
    look: { probe: boolean; again: boolean } = { probe: false, again: false },
  ): Promise<ComputerAnswer> {
    const { place, detail, kept, seq } = await this.where(server, workspace, look, true);
    const name = this.parts.hostName();
    const status: ComputerStatus =
      place === "here"
        ? this.here(detail)
        : place === "workspace"
          ? { for: "workspace", workspace: detail.setup?.workspace.name ?? "", name }
          : { for: place, name };
    return { ok: true, status, kept, seq };
  }

  private here(detail: ComputerDetail): ComputerStatus {
    const { state, trouble } = this.parts.runner.view();
    const view = viewOf(detail);
    // Off in the app, while a runner serves it: one started in a terminal, and nothing pending.
    if ((state === "off" || state === "terminal") && detail.serving) return { for: "here", state: "terminal", view };
    if (state === "terminal") return { for: "here", state: "off", view };
    return trouble ? { for: "here", state, trouble, view } : { for: "here", state, view };
  }

  /**
   * Where the computer is set up, for `server` and `workspace` (its id),
   * and what the quadit command says of it. A change asks it just then and
   * fails when it cannot say; a status (`mayKeep`) is answered with its last
   * good word then, said to be kept.
   */
  private async where(
    server: AskingServer,
    workspace: string,
    look: { probe: boolean; again: boolean } = { probe: false, again: false },
    mayKeep = false,
  ): Promise<{ place: Place; detail: ComputerDetail; kept: boolean; seq: number }> {
    let detail: ComputerDetail;
    let kept = false;
    let seq = ++this.reads;
    try {
      detail = await this.parts.cli.status();
      // The programs are asked (slow, they start) only for a computer not set up, or set up for this page; one probe at a time.
      const mine = placeOf(detail, server, workspace);
      if (look.probe && (mine === "none" || mine === "here")) {
        this.probing ??= this.parts.cli.status(look).finally(() => (this.probing = null));
        detail = await this.probing;
      }
      // An older read answering late (a slow probe) is not kept over a newer one.
      if (!this.lastGood || seq > this.lastGood.seq) {
        this.lastGood = { detail, seq };
        this.parts.runner.noteStatus(detail);
      }
    } catch (err) {
      if (!mayKeep || !this.lastGood) throw err;
      ({ detail, seq } = this.lastGood);
      kept = true;
    }
    return { place: placeOf(detail, server, workspace), detail, kept, seq };
  }
}

/** Where `detail`'s setup is, for a page of `server` showing `workspace` (its id). */
function placeOf(detail: ComputerDetail, server: AskingServer, workspace: string): Place {
  const { setup } = detail;
  if (!setup) return "none";
  if (originOf(setup.server) !== server.origin) return "server";
  return setup.workspace.id === workspace ? "here" : "workspace";
}

/**
 * What a page of the computer's own workspace is told of it: what the
 * server knows already (its labels, the computer's name), states and
 * counts. No path, no words of the quadit command; runs only while they
 * work or wait (ended and closed ones are not listed among them).
 */
export function viewOf(detail: ComputerDetail): ComputerView {
  return {
    computer: { id: detail.setup?.computer.id ?? "", name: detail.setup?.computer.name ?? "" },
    serving: detail.serving,
    folders: detail.folders.map(({ project_id, project, label, tied }) => ({ project_id, project, label, tied })),
    programs: detail.programs.flatMap((p) =>
      p.program === "claude" || p.program === "codex"
        ? [
            {
              program: p.program,
              found: p.found,
              version: p.version,
              signed_in: p.signed_in,
              sign_in: p.sign_in === "subscription" || p.sign_in === "api_key" ? p.sign_in : "unknown",
              checked: !!p.probed_at,
            },
          ]
        : [],
    ),
    runs: detail.runs.flatMap(({ task, agent, state }) =>
      state === "working" || state === "waiting" ? [{ task, agent, state }] : [],
    ),
    closed: detail.closed.flatMap(({ folder, task, why }) =>
      why === "stuck" || why === "cannot_tell" || why === "busy" ? [{ folder, task, why }] : [],
    ),
  };
}

/**
 * How `quadit runner worktree remove` begins its refusal of a worktree that
 * holds work found nowhere else (internal/runner, ErrWorktreeHolds). The
 * refusal is known by its exit code (WORKTREE_HOLDS); its words are only
 * shown.
 */
const HOLDS = "it holds what exists nowhere else: ";

/** What such a refusal says is lost, without its first words and the command it suggests (the page and the app offer it as a button). */
export function lostWords(words: string): string {
  const said = words.startsWith(HOLDS) ? words.slice(HOLDS.length) : words;
  const suggested = said.indexOf(" quadit runner worktree remove ");
  return (suggested >= 0 ? said.slice(0, suggested) : said).trim();
}

/** What each mode lets agents do, as the app's question says it. */
const MODE_WORDS: Record<FolderMode, string> = {
  worktree: "Each task gets its own worktree and branch beside the folder.",
  in_place: "Agents will work in the folder itself, on the files you work on, one run at a time.",
};

/** What a chat's agent does with its tasks' finished branches, in the app's own words. */
const MERGE_WORDS: Record<FolderMerge, string> = {
  auto: "Merging: a chat's agent merges each finished task's branch into the base by itself, once it has read the result.",
  ask: "Merging: a chat's agent asks you before it merges a finished task's branch into the base.",
};

/** Whether it then pushes, in the app's own words. */
const PUSH_WORDS: Record<FolderPush, string> = {
  after_merge:
    "Pushing: after it merges, it pushes the base to origin, never forced and no other branch, when the base held nothing of yours that origin lacks.",
  never: "Pushing: it never pushes; you push the base yourself.",
};

/** What making a folder a worktree folder turns on, in the app's own words: its base as checked (shared/bridge.ts). */
function turnsOn(base: string | undefined, where?: string): string {
  const agents = where ? `${where}, agents` : "Agents";
  return `${agents} will merge finished work into ${base ?? "the default branch"} in this folder and push it to origin. You can change that in Settings → Computers.`;
}

/** What the folder dialog says of a folder chosen in `mode`: how agents work in it, and what worktree mode turns on. */
function pickWords(mode: FolderMode | undefined, base: string | undefined): string {
  const how = howWords(mode, base);
  if (mode === "in_place") return how;
  return `${how}. ${turnsOn(base, mode === "worktree" ? undefined : "In a git repository with a commit")}`;
}

/**
 * The project's folder as the quadit command said it, its project's id and
 * key, its mode and base held to their forms once more here (the command
 * saved what a server said): null when it has none, or one not of them.
 */
function folderOf(detail: ComputerDetail, project_id: string): ComputerDetail["folders"][number] | null {
  const folder = detail.folders.find((f) => f.project_id === project_id);
  if (!folder || !COMPUTER_FIELDS.id.test(folder.project_id) || !COMPUTER_FIELDS.project.test(folder.project))
    return null;
  if (folder.mode !== undefined && folder.mode !== "worktree" && folder.mode !== "in_place") return null;
  if (folder.base && !COMPUTER_FIELDS.base.test(folder.base)) return null;
  return folder;
}

/** How agents work in a folder, in the app's own words: its mode and base, as checked (shared/bridge.ts). */
function howWords(mode: FolderMode | undefined, base: string | undefined): string {
  if (mode === "in_place") return "In the folder itself";
  if (mode === "worktree")
    return `Each task in its own worktree, made from ${base ?? "the default branch (origin's, or the checkout's own when there is no remote)"}`;
  return base ? `Decided by the folder; worktrees made from ${base}` : "Decided by the folder";
}

/** What every question says of what it allows. */
const RUN_AS_YOU =
  "Agents it gives work run as you on this computer, with your files and sign-ins, in the folders you choose, while Quadit is open.";

/** The server's full origin and the workspace's slug, each on a line of its own: values the app checked, nothing a page worded. */
function checked(origin: string, slug: string): string {
  return `Server:\n${origin}\n\nWorkspace:\n${slug}`;
}

/**
 * Takes back what the app keeps for servers no longer in it (`origins`
 * are those that are): their setups' allowing, and the on switch when it
 * is for one of them. True when the switch was taken back (the runner is
 * then to be stopped).
 */
export function forgetServersGone(settings: Pick<Settings, "get" | "change">, origins: ReadonlySet<string>): boolean {
  const gone = (key: string) => !origins.has(key.split(" ")[0] ?? "");
  const { agentsAllowed, runnerOn } = settings.get();
  const kept = agentsAllowed.filter((key) => !gone(key));
  const off = runnerOn !== "" && gone(runnerOn);
  if (kept.length !== agentsAllowed.length || off)
    settings.change({ agentsAllowed: kept, ...(off ? { runnerOn: "" } : {}) });
  return off;
}

/** Why a setup was not done: exit 3, a runner serves this computer; anything else, failed. */
function joinFailure(done: Extract<Done, { ok: false }>): ComputerFailure {
  return done.code === 3 ? "serving" : "failed";
}

function failed(failure: ComputerFailure, words?: string): ComputerAnswer {
  return words === undefined ? { ok: false, failure } : { ok: false, failure, words };
}

/** The origin of a server's address as a setup keeps it; "" for one that is not an address. */
function originOf(address: string): string {
  try {
    return new URL(address).origin;
  } catch {
    return "";
  }
}

/** A server's address as a person reads it: its host. */
function hostOf(address: string): string {
  try {
    return new URL(address).host;
  } catch {
    return address;
  }
}
