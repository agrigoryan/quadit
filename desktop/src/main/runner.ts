// The agents on this computer: the bundled quadit's runner (`quadit runner
// serve`, through runner-cli.ts), which takes the runs of agents the person
// gives work and starts Claude Code or Codex for each. The app keeps it
// running while the app runs, the way it keeps the server on this computer
// (local-server.ts):
//
//   - Told to stop, it is ended outright when it has not stopped in time,
//     and given a few seconds more; still there, it did not stop
//     (not_stopped): programs it started may still run. Nothing starts
//     it again on its own then: not until status shows nothing of this
//     computer working (noteStatus), or the person presses Try again. The
//     next start (internal/runner/recover.go) stops first what an earlier
//     runner left running, where it can tell the program is surely the one
//     its record names; a folder where it cannot tell stays closed until a
//     person looks (stuck.go). While the old runner itself still runs, the
//     new one finds it serving, and waits for it (waiting).
//   - It runs only while the app does, started with the app when it was on
//     when the app last ran. It is on for one setup (server, workspace id,
//     computer id: setupKey), and every start (with the app, after a
//     failure, after another runner stopped) finds the setup on disk to be
//     that one and allowed in the app's question (computer.ts); any other
//     setup is off. Its standard input is the app's: closing it is
//     how the app stops it, on every system, and if the app dies the input
//     closes and it stops on its own. One that has not stopped in time is
//     ended outright.
//   - Set up for the server the app runs on this computer (local-server.ts),
//     it starts only once that server is proven running, and stops when it
//     stops (serverDown), to start again when it is back (serverUp).
//   - It never starts on a computer that is not set up: `quadit runner
//     serve` would set one up with a person's own quadit login.
//   - Its output goes straight to runner.log in the app's data folder (no
//     pipe the app must keep reading), rolled as child-log.ts says. When it
//     fails, the app says so in fixed words (ComputerTrouble); its log, and
//     what went wrong in the app's words, stay on this computer: the log is
//     opened in the file manager (Show log), and nothing of it reaches a
//     page.
//   - How it ended says what comes next (runner-cli.ts): stopped as asked,
//     it is off; another runner serves this computer (one started in a
//     terminal), it waits ("waiting"), tried again about once a minute, and
//     takes over once that one stops; the computer was removed on the server, it stays
//     removed until it is set up again; run wrongly (a usage error), it is
//     failed at once; anything else, it is started again a few times, a
//     little later each time, then shown as failed.
//
// Setting the computer up and forgetting it go through here too, so that
// nothing serves a setup while it changes.

import { closeSync } from "node:fs";
import { openLog } from "@/main/child-log";
import type { Child, Clock } from "@/main/child-process";
import { type ComputerDetail, type Done, RunnerCli } from "@/main/runner-cli";
import type { Settings } from "@/main/settings";
import type { ComputerState, ComputerTrouble } from "@/shared/bridge";

/** Where the agents on this computer stand, and which server and workspace they serve. */
export interface RunnerView {
  state: ComputerState;
  /** Why it failed, in fixed words; set only when it failed. */
  trouble?: ComputerTrouble;
  /** The computer's setup, as it was when the runner last started or was set up; null when not set up or not known yet. */
  setup: ComputerDetail["setup"];
}

/** How a setup went: done, or not, at its forget or its join. */
export type SetUpDone = { ok: true } | (Extract<Done, { ok: false }> & { step: "forget" | "join" });

export interface RunnerParts {
  cli: Pick<RunnerCli, "status" | "serve" | "join" | "forget">;
  /** The runner's log, in the app's data folder. */
  logFile: string;
  /**
   * Whether the server `server` (a setup's address) can be served now: for
   * the server the app runs on this computer, once it is proven running
   * (false when it failed or is stopped); for any other, at once.
   */
  serverReady(server: string): Promise<boolean>;
  /** Writes a line of the app's own to the runner's log: what went wrong, in the app's words. */
  say(line: string): void;
  /** Where whether it is on is remembered, for the app's next start. */
  settings: Pick<Settings, "get" | "change">;
  clock: Clock;
}

/**
 * A setup's key: its server's origin, its workspace's id and its computer's
 * id. The on switch and the person's allowing are kept by it, so neither
 * holds for any other setup.
 */
export function setupKey(setup: NonNullable<ComputerDetail["setup"]>): string {
  return `${originOf(setup.server)} ${setup.workspace.id} ${setup.computer.id}`;
}

/** The origin of an address; "" for one that is not one (which no server's origin matches). */
function originOf(address: string): string {
  try {
    return new URL(address).origin;
  } catch {
    return "";
  }
}

/**
 * How long a runner told to stop is given before it is ended outright: its
 * own bound (internal/runner: each program stopped within 16 s, then its
 * last reports and ends sent within 15 s more), and a margin.
 */
const STOP_LIMIT_MS = 45_000;
/** How long the quit check waits to learn whether agents work here; not told by then, it asks as if they may. */
const QUIT_CHECK_MS = 3_000;
/** How long a runner ended outright is given to be gone; still there after, it did not stop (not_stopped). */
const KILL_LIMIT_MS = 5_000;
/** A runner still up this long after its start is serving: one that cannot serve says so at once. */
const SETTLE_MS = 2_000;
/** The waits before each start again after it exited on its own; then it is shown as failed. */
const RESTART_DELAYS_MS = [1_000, 3_000, 10_000];
/** A runner that served this long before it exited gets its starts again back. */
const STEADY_MS = 60_000;
/** How often the app tries again while another runner serves this computer. */
const ELSEWHERE_RETRY_MS = 60_000;

export class Runner {
  private current: Omit<RunnerView, "setup"> = { state: "off" };
  private setup: RunnerView["setup"] = null;
  private listeners = new Set<() => void>();
  private child: Child | undefined;
  private exited: Promise<void> = Promise.resolve();
  /** Counts each start and stop: a step of an older one finds it changed and does nothing more. */
  private generation = 0;
  private restarts = 0;
  private servingSince: number | null = null;
  /** Whether a runner serves this computer, as the status the app read last said: one of a terminal, while this one is off. */
  private servedElsewhere = false;
  /** The quit check under way (mayQuit). */
  private quitCheck: Promise<boolean> | null = null;

  constructor(private parts: RunnerParts) {}

  /** Where it stands; off while a runner of a terminal serves this computer (as status last said), "terminal". */
  view(): RunnerView {
    if (this.current.state === "off" && this.servedElsewhere) return { state: "terminal", setup: this.setup };
    return { ...this.current, setup: this.setup };
  }

  /** Calls `listener` after every change; gives the function that stops it. */
  onChange(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  /** At the app's start: starts the runner when it was on when the app last ran (for the setup here: launch checks); else learns only the setup, for the panel. */
  startWithApp() {
    if (this.parts.settings.get().runnerOn) {
      this.start();
      return;
    }
    const generation = this.generation;
    this.parts.cli.status().then(
      (detail) => {
        if (generation === this.generation) this.noteStatus(detail);
      },
      () => {},
    );
  }

  /**
   * Turns the agents on this computer on for the setup `key` (setupKey),
   * for this start of the app and the next ones; the person allowed that
   * setup (computer.ts asks).
   */
  turnOn(key: string) {
    this.parts.settings.change({ runnerOn: key });
    this.start();
  }

  /** Turns them off, for this start of the app and the next ones, and waits until the runner has stopped. */
  async turnOff() {
    this.parts.settings.change({ runnerOn: "" });
    await this.stop();
  }

  /**
   * Sets this computer up as `computer`, which `server` made in the
   * workspace `workspace` (quadit runner join); turning it on is the
   * caller's, once it has kept the person's allowing it. With
   * `replacing`, the setup it has (that computer) is forgotten first: on
   * its server too (of another workspace), or here only (`local`: removed
   * on its server already). The token is handed on, never kept. Not
   * done, it says which step was not: the forget (the old setup is as it
   * was) or the join (after a forget, the old setup is gone).
   */
  async setUp(
    server: string,
    workspace: string,
    computer: { computer: string; name: string; token: string },
    { replacing }: { replacing?: { computer: string; local: boolean } } = {},
  ): Promise<SetUpDone> {
    if (replacing) {
      const forgotten = await this.forget(replacing.computer, { local: replacing.local });
      if (!forgotten.ok) return { ...forgotten, step: "forget" };
    }
    // A join is refused while a runner serves this computer.
    await this.turnOff();
    const joined = await this.parts.cli.join(server, workspace, computer);
    return joined.ok ? joined : { ...joined, step: "join" };
  }

  /**
   * Stops the runner and forgets this computer, the computer `computer`
   * only (quadit runner forget): on its server, then here; with `local`,
   * here only. Refused (the server cannot be reached, say), the runner is
   * as it was.
   */
  async forget(computer: string, { local = false } = {}): Promise<Done> {
    const wasOn = this.parts.settings.get().runnerOn;
    await this.turnOff();
    const done = await this.parts.cli.forget(computer, { local });
    if (!done.ok) {
      if (wasOn) this.turnOn(wasOn);
      return done;
    }
    this.learn(null, false);
    this.set({ state: "off" });
    return done;
  }

  /**
   * Whether the app may quit: at once when no agent works here; else as
   * `ask` answers, told how many runs quitting stops, or null when that
   * could not be told in a few seconds (agents may be working). One check
   * at a time: asked again while one runs, it is that one's answer.
   */
  mayQuit(ask: (working: number | null) => boolean): Promise<boolean> {
    this.quitCheck ??= this.checkQuit(ask).finally(() => (this.quitCheck = null));
    return this.quitCheck;
  }

  private async checkQuit(ask: (working: number | null) => boolean): Promise<boolean> {
    if (this.current.state !== "serving") return true;
    const { cli, clock } = this.parts;
    const working = await Promise.race([
      cli.status().then(
        ({ runs }) => runs.filter((run) => run.state === "working" || run.state === "waiting").length,
        () => null,
      ),
      clock.sleep(QUIT_CHECK_MS).then(() => null),
    ]);
    return working === 0 || ask(working);
  }

  /** Tells the runner to stop (its input closed) and does not wait: for the app's quitting, which must not be held up. */
  stopWithoutWaiting() {
    this.generation++;
    this.child?.stdin?.end();
  }

  /** The server at `origin` (the one the app runs on this computer) stopped or failed: a runner serving it stops too, its switch kept. */
  async serverDown(origin: string) {
    if (!this.setup || originOf(this.setup.server) !== origin) return;
    if (this.current.state === "off" || this.current.state === "not_stopped") return;
    await this.stop();
  }

  /** That server is running again: the runner starts again when it is on. */
  serverUp(origin: string) {
    if (!this.setup || originOf(this.setup.server) !== origin || !this.parts.settings.get().runnerOn) return;
    if (this.current.state === "off") this.start();
  }

  /**
   * After a runner that did not stop, what status says now: nothing of this
   * computer serving or working any more, it is off (and may be started
   * again). Called with each status the app reads.
   */
  noteStatus(detail: Pick<ComputerDetail, "setup" | "serving" | "runs">) {
    // What the panel shows follows: the setup, and whether a terminal serves it.
    this.learn(detail.setup, detail.serving);
    if (this.current.state !== "not_stopped") return;
    if (detail.serving || detail.runs.some((run) => run.state === "working" || run.state === "waiting")) return;
    this.set({ state: "off" });
  }

  /** Keeps the setup, and whether a runner serves this computer; a change is told, whatever the state. */
  private learn(setup: RunnerView["setup"], served = this.servedElsewhere) {
    if (JSON.stringify(setup) === JSON.stringify(this.setup) && served === this.servedElsewhere) return;
    this.setup = setup;
    this.servedElsewhere = served;
    this.notify();
  }

  /** Starts the runner, unless it is starting or serving already. A person's Turn on (Try again) starts it after one that did not stop, too. */
  private start() {
    if (this.current.state === "starting" || this.current.state === "serving") return;
    this.restarts = 0;
    void this.launch(++this.generation);
  }

  /** Stops the runner and waits for it: its input closed, then ended outright if it has not exited in time. */
  private async stop() {
    const generation = ++this.generation;
    const stopped = this.child ? await this.terminate(this.child, this.exited) : true;
    if (!stopped) {
      this.parts.say("It did not stop when told, nor when ended outright: programs it started may still run.");
      this.child = undefined;
      this.set({ state: "not_stopped" });
      return;
    }
    if (generation === this.generation && this.current.state !== "not_stopped") this.set({ state: "off" });
  }

  /** Stops `child`: its input closed, then ended outright when it has not exited in time; false when it is still there after. */
  private async terminate(child: Child, exited: Promise<void>): Promise<boolean> {
    const { clock } = this.parts;
    child.stdin?.end();
    const within = (ms: number) => Promise.race([exited.then(() => true), clock.sleep(ms).then(() => false)]);
    if (await within(STOP_LIMIT_MS)) return true;
    child.kill("SIGKILL");
    return within(KILL_LIMIT_MS);
  }

  /** One start of the runner, as the start numbered `generation`: whatever goes wrong ends as failed. */
  private async launch(generation: number) {
    const { cli, clock, logFile } = this.parts;
    this.set({ state: "starting" });
    let child: Child;
    try {
      const { setup } = await cli.status();
      if (generation !== this.generation) return;
      this.learn(setup);
      if (!setup) {
        // Forgotten meanwhile (in a terminal): nothing to serve.
        this.parts.settings.change({ runnerOn: "" });
        this.set({ state: "off" });
        return;
      }
      // On for another setup than the one here (set up again in a terminal), or one not allowed: off.
      const key = setupKey(setup);
      const { runnerOn, agentsAllowed } = this.parts.settings.get();
      if (runnerOn !== key || !agentsAllowed.includes(key)) {
        this.set({ state: "off" });
        return;
      }
      // The server on this computer, not running: off until it is (serverUp).
      const ready = await this.parts.serverReady(setup.server);
      if (generation !== this.generation) return;
      if (!ready) {
        this.set({ state: "off" });
        return;
      }
      const start = await cli.serve(setup.computer.id);
      // The last check, with nothing awaited from here to the start: a stop meanwhile starts nothing.
      if (generation !== this.generation) return;
      const log = openLog(logFile);
      try {
        child = start(log);
      } finally {
        closeSync(log); // the runner has its own copy
      }
    } catch (err) {
      if (generation === this.generation) this.fail("could_not_start", err);
      return;
    }
    // A runner that is gone before it reads its input closes it: ending it fails, and its exit says why.
    child.stdin?.on("error", () => {});
    this.child = child;
    let ended = false;
    let exitedNow = () => {};
    this.exited = new Promise<void>((done) => (exitedNow = done));
    // `code` null: it was ended by a signal, or (`again` false) could not be run at all.
    const end = (code: number | null, why: string, again: boolean) => {
      if (ended) return;
      ended = true;
      if (this.child === child) this.child = undefined;
      exitedNow();
      if (generation === this.generation) void this.exitedOnItsOwn(code, why, again);
    };
    child.once("exit", (code, signal) =>
      end(code, `It stopped unexpectedly (${code !== null ? `exit code ${code}` : `signal ${signal}`}).`, true),
    );
    child.once("error", (err) => end(null, `It could not be started: ${err.message}`, false));
    await clock.sleep(SETTLE_MS);
    if (generation !== this.generation || ended) return;
    this.servingSince = clock.now();
    this.set({ state: "serving" });
  }

  /** The runner ended without being asked: what its exit says comes next; a failure is started again while it has starts left (`again`). */
  private async exitedOnItsOwn(code: number | null, why: string, again: boolean) {
    // Said in the log, never to a page.
    this.parts.say(why);
    const { clock } = this.parts;
    if (this.servingSince !== null && clock.now() - this.servingSince >= STEADY_MS) this.restarts = 0;
    this.servingSince = null;
    const generation = ++this.generation;
    switch (RunnerCli.ended(code)) {
      case "stopped":
        this.set({ state: "off" });
        return;
      case "removed":
        // Gone on the server, or not the computer it means (exit 4): off, and not on for any setup.
        this.parts.settings.change({ runnerOn: "" });
        this.set({ state: "removed" });
        return;
      case "served":
        this.set({ state: "waiting" });
        await clock.sleep(ELSEWHERE_RETRY_MS);
        if (generation === this.generation) void this.launch(generation);
        return;
      case "unusable":
        this.fail("run_wrongly");
        return;
      case "failed": {
        const delay = again ? RESTART_DELAYS_MS[this.restarts] : undefined;
        if (delay === undefined) {
          this.fail(again ? "stopped" : "could_not_start");
          return;
        }
        this.restarts++;
        this.set({ state: "starting" });
        await clock.sleep(delay);
        if (generation === this.generation) void this.launch(generation);
      }
    }
  }

  /** Failed, for `trouble`; what went wrong (`err`) goes to the log, not to a page. */
  private fail(trouble: ComputerTrouble, err?: unknown) {
    if (err !== undefined) this.parts.say(`It could not be started: ${err instanceof Error ? err.message : "unknown"}`);
    this.set({ state: "failed", trouble });
  }

  private set(next: Omit<RunnerView, "setup">) {
    if (JSON.stringify(next) === JSON.stringify(this.current)) return;
    this.current = next;
    // Serving itself, it is the one that serves.
    if (next.state === "serving") this.servedElsewhere = false;
    this.notify();
  }

  private notify() {
    for (const listener of this.listeners) listener();
  }
}
