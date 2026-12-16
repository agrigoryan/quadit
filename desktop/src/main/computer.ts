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
//     in the app's own question, naming both.
//   - Before the app runs agents for a workspace, the person allows it, once,
//     in a question of the app's own (not the page's): "Let WORKSPACE on
//     SERVER run agents on this computer?". The answer is remembered per
//     server and workspace.
//   - Each folder is chosen in the system's folder dialog, never named by
//     the page; the quadit command holds it to its rules and its refusal
//     comes back as it said it.
//   - The computer's token, made by the page, goes to the quadit command's
//     standard input and nowhere else: it is not kept, logged or shown.
//   - Requests that change the computer are carried out one at a time.

import type { Runner } from "@/main/runner";
import type { Done, RunnerCli } from "@/main/runner-cli";
import type { Settings } from "@/main/settings";
import type { ComputerAnswer, ComputerDetail, ComputerRequest, ComputerStatus } from "@/shared/bridge";

/** The app's own question, in a dialog over the asking page's window: whether the person agrees. */
export interface Question {
  message: string;
  detail: string;
  /** The button that agrees; the other is Cancel. */
  agree: string;
}

export interface ComputerParts<Page> {
  cli: Pick<RunnerCli, "available" | "status" | "add" | "remove">;
  runner: Pick<Runner, "view" | "setUp" | "forget" | "turnOn" | "turnOff">;
  /** Where the workspaces allowed to run agents here are remembered. */
  settings: Pick<Settings, "get" | "change">;
  ask(page: Page, question: Question): Promise<boolean>;
  /** The system's folder dialog over `page`'s window, for the folder of `project` (its key); null when cancelled. */
  pickFolder(page: Page, project: string): Promise<string | null>;
  /** Shows the runner's log in the system's file manager. */
  showLog(): void;
  /** This computer's host name: the name it gets on a server when it is set up. */
  hostName(): string;
}

/** The server whose page asks: its origin, and the name the person gave it in the app. */
export interface AskingServer {
  origin: string;
  name: string;
}

/** Where the computer's setup is, seen from the asking page's server and workspace. */
type Place = "none" | "here" | "workspace" | "server";

export class Computer<Page> {
  /** The changes under way, one after the other. */
  private changing: Promise<unknown> = Promise.resolve();
  /** The last status the quadit command gave: kept for when it cannot give one. */
  private lastGood: ComputerDetail | null = null;

  constructor(private parts: ComputerParts<Page>) {}

  /** Answers `request`, which `page` of `server` made. Never throws: what goes wrong is a refusal, in a sentence. */
  async handle(server: AskingServer, page: Page, request: ComputerRequest): Promise<ComputerAnswer> {
    if (!this.parts.cli.available) return refused("This copy of the app carries no quadit command to run agents with.");
    try {
      if (request.kind === "status") return await this.answer(server, request.workspace, request.probe === true);
      const change = this.changing.then(() => this.change(server, page, request));
      this.changing = change.catch(() => {});
      return await change;
    } catch (err) {
      return refused(err instanceof Error ? err.message : String(err));
    }
  }

  private async change(
    server: AskingServer,
    page: Page,
    request: Exclude<ComputerRequest, { kind: "status" }>,
  ): Promise<ComputerAnswer> {
    const { cli, runner, settings } = this.parts;
    const { workspace } = request;
    const { place, detail } = await this.where(server, workspace);
    if (request.kind === "setUp") {
      const removed = place === "here" && runner.view().state === "removed";
      if (place === "here" && !removed) return refused("This computer runs agents for this workspace already.");
      const key = `${server.origin} ${workspace}`;
      const moving = place === "workspace" || place === "server";
      const from = detail.setup;
      const agreed =
        moving && from
          ? await this.parts.ask(page, {
              message: `Move the agents on this computer to ${request.workspaceName} on ${server.name}?`,
              detail:
                `They run for ${from.workspace.name} on ${hostOf(from.server)} now, and this computer is removed there. ` +
                "They run as you, in the folders you choose.",
              agree: "Move",
            })
          : settings.get().agentsAllowed.includes(key) ||
            (await this.parts.ask(page, {
              message: `Let ${request.workspaceName} on ${server.name} run agents on this computer?`,
              detail: "They run as you, in the folders you choose.",
              agree: "Allow",
            }));
      if (!agreed) return refused("Not allowed on this computer.");
      const allowed = settings.get().agentsAllowed;
      if (!allowed.includes(key)) settings.change({ agentsAllowed: [...allowed, key] });
      const { computer, name, token } = request;
      return this.after(
        await runner.setUp(
          server.origin,
          request.slug,
          { computer, name, token },
          {
            forgetFirst: moving ? "everywhere" : removed ? "here" : "no",
          },
        ),
        server,
        workspace,
      );
    }
    if (place !== "here") return refused(notHere[place]);
    switch (request.kind) {
      case "pickFolder": {
        const folder = await this.parts.pickFolder(page, request.project);
        return this.after(folder === null ? { ok: true } : await cli.add(request.project, folder), server, workspace);
      }
      case "removeFolder":
        return this.after(await cli.remove(request.project_id), server, workspace);
      case "turnOn":
        runner.turnOn();
        break;
      case "turnOff":
        await runner.turnOff();
        break;
      case "forget":
        return this.after(await runner.forget({ local: request.local === true }), server, workspace);
      case "showLog":
        this.parts.showLog();
        break;
    }
    return this.answer(server, workspace);
  }

  /** The answer after a change that was `done`: the computer as it stands now, or the refusal in the command's words. */
  private async after(done: Done, server: AskingServer, workspace: string): Promise<ComputerAnswer> {
    return done.ok ? this.answer(server, workspace) : refused(done.message);
  }

  /** This computer as the page of `server` showing `workspace` may see it. */
  private async answer(server: AskingServer, workspace: string, probe = false): Promise<ComputerAnswer> {
    const { place, detail } = await this.where(server, workspace, probe);
    const name = this.parts.hostName();
    const status: ComputerStatus =
      place === "here"
        ? this.here(detail)
        : place === "workspace"
          ? { for: "workspace", workspace: detail.setup?.workspace.name ?? "", name }
          : { for: place, name };
    return { ok: true, status };
  }

  private here(detail: ComputerDetail): ComputerStatus {
    const { state, reason, log } = this.parts.runner.view();
    // Off in the app, while a runner serves it: one started in a terminal.
    return { for: "here", state: state === "off" && detail.serving ? "elsewhere" : state, detail, reason, log };
  }

  /** Where the computer is set up, for `server` and `workspace` (its id), and what the quadit command says of it (its last good word when it cannot say). */
  private async where(
    server: AskingServer,
    workspace: string,
    probe = false,
  ): Promise<{ place: Place; detail: ComputerDetail }> {
    let detail: ComputerDetail;
    try {
      detail = await this.parts.cli.status({ probe });
      this.lastGood = detail;
    } catch (err) {
      if (!this.lastGood) throw err;
      detail = this.lastGood;
    }
    const { setup } = detail;
    if (!setup) return { place: "none", detail };
    if (originOf(setup.server) !== server.origin) return { place: "server", detail };
    return { place: setup.workspace.id === workspace ? "here" : "workspace", detail };
  }
}

const notHere: Record<Exclude<Place, "here">, string> = {
  none: "This computer is not set up to run agents.",
  workspace: "This computer runs agents for another workspace.",
  server: "This computer runs agents for another server.",
};

function refused(message: string): ComputerAnswer {
  return { ok: false, message };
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
