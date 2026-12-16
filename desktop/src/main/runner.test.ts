import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { FakeChild, FakeClock } from "@/main/child-process.fake";
import { Runner } from "@/main/runner";
import type { ComputerDetail, Done } from "@/main/runner-cli";
import type { AppSettings } from "@/main/settings";

const SETUP: NonNullable<ComputerDetail["setup"]> = {
  server: "https://quadit.example",
  workspace: { id: "w1", slug: "acme", name: "Acme" },
  computer: { id: "r1", name: "Studio" },
};

/** SETUP's key (setupKey), which the person allowed. */
const KEY = "https://quadit.example w1 r1";

function detail(extra: Partial<ComputerDetail> = {}): ComputerDetail {
  return { version: "1.0.0", setup: SETUP, serving: false, folders: [], programs: [], runs: [], closed: [], ...extra };
}

/** A runner over a stand-in quadit command; what it was asked is noted in `said`, in order. */
function setUp({
  on = false,
  obeys = true,
  dies = true,
  setUp = true,
}: { on?: boolean; obeys?: boolean; dies?: boolean; setUp?: boolean } = {}) {
  const logFile = join(mkdtempSync(join(tmpdir(), "quadit-desktop-runner-")), "runner.log");
  let settings = { runnerOn: on ? KEY : "", agentsAllowed: [KEY] } as AppSettings;
  const clock = new FakeClock();
  const children: FakeChild[] = [];
  const said: string[] = [];
  /** The computer each command was held to. */
  const guards: string[] = [];
  /** What the app wrote to the runner's log in its own words. */
  const logged: string[] = [];
  let status = detail({ setup: setUp ? SETUP : null });
  /** A status answer that has not come (or fails), instead of `status`. */
  let pending: Promise<ComputerDetail> | null = null;
  const answers: { join: Done; forget: Done; ready: Promise<void>; serverReady: Promise<boolean> } = {
    join: { ok: true },
    forget: { ok: true },
    ready: Promise.resolve(),
    serverReady: Promise.resolve(true),
  };
  const runner = new Runner({
    say: (line) => logged.push(line),
    serverReady: () => answers.serverReady,
    cli: {
      status: async () => pending ?? status,
      serve: async (computer) => {
        guards.push(computer);
        // Getting ready may wait (the login shell's PATH).
        await answers.ready;
        return () => {
          said.push("serve");
          const child = new FakeChild(obeys, dies);
          children.push(child);
          return child;
        };
      },
      join: async (server, workspace, computer) => {
        said.push(`join ${server} ${workspace} ${JSON.stringify(computer)}`);
        if (answers.join.ok) status = detail();
        return answers.join;
      },
      forget: async (computer, options) => {
        guards.push(computer);
        said.push(options?.local ? "forget --local" : "forget");
        if (answers.forget.ok) status = detail({ setup: null });
        return answers.forget;
      },
    },
    logFile,
    settings: { get: () => settings, change: (change) => (settings = { ...settings, ...change }) },
    clock,
  });
  const states: string[] = [];
  runner.onChange(() => states.push(runner.view().state));
  return {
    runner,
    clock,
    children,
    said,
    guards,
    logged,
    states,
    answers,
    logFile,
    settings: () => settings,
    setStatus: (next: ComputerDetail) => (status = next),
    setStatusPending: (next: Promise<ComputerDetail>) => {
      next.catch(() => {});
      pending = next;
    },
  };
}

/** Lets the runner start and settle as serving. */
async function serving(made: ReturnType<typeof setUp>) {
  made.runner.turnOn(KEY);
  await made.clock.advance(2_000);
  expect(made.runner.view().state).toBe("serving");
}

describe("Runner", () => {
  it("starts quadit runner serve when turned on, serving once it stays up, and remembers it is on", async () => {
    const made = setUp();
    made.runner.turnOn(KEY);
    await made.clock.advance(0);
    expect(made.runner.view()).toEqual({ state: "starting", setup: SETUP });
    await made.clock.advance(2_000);
    expect(made.runner.view().state).toBe("serving");
    expect(made.said).toEqual(["serve"]);
    expect(made.settings().runnerOn).toBe(KEY);
  });

  it("starts with the app only when it was on when the app last ran", async () => {
    const off = setUp({ on: false });
    off.runner.startWithApp();
    await off.clock.advance(5_000);
    expect(off.said).toEqual([]);
    const on = setUp({ on: true });
    on.runner.startWithApp();
    await on.clock.advance(2_000);
    expect(on.runner.view().state).toBe("serving");
  });

  it("off at the app's start, learns only its setup, for the panel", async () => {
    const made = setUp({ on: false });
    made.runner.startWithApp();
    await made.clock.advance(0);
    expect(made.runner.view()).toEqual({ state: "off", setup: SETUP });
    expect(made.said).toEqual([]);
  });

  it("never starts on a computer that is not set up, which serve would set up with a person's login", async () => {
    const made = setUp({ on: true, setUp: false });
    made.runner.startWithApp();
    await made.clock.advance(60_000);
    expect(made.said).toEqual([]);
    expect(made.runner.view().state).toBe("off");
    expect(made.settings().runnerOn).toBe("");
  });

  it("is off when it exits 0, stopped as asked by someone else, and is not started again", async () => {
    const made = setUp();
    await serving(made);
    made.children[0]?.exit(0);
    await made.clock.advance(60_000);
    expect(made.runner.view().state).toBe("off");
    expect(made.said).toEqual(["serve"]);
  });

  it("waits when another runner serves this computer (exit 3), and tries again every minute", async () => {
    const made = setUp();
    made.runner.turnOn(KEY);
    await made.clock.advance(0);
    made.children[0]?.exit(3);
    await made.clock.advance(0);
    expect(made.runner.view().state).toBe("waiting");
    await made.clock.advance(59_000);
    expect(made.said).toEqual(["serve"]);
    await made.clock.advance(1_000);
    expect(made.said).toEqual(["serve", "serve"]);
    // The terminal's runner stopped: this one serves.
    await made.clock.advance(2_000);
    expect(made.runner.view().state).toBe("serving");
  });

  it("is removed when the server no longer has the computer (exit 4), and stays so", async () => {
    const made = setUp();
    await serving(made);
    made.children[0]?.exit(4);
    await made.clock.advance(10 * 60_000);
    expect(made.runner.view().state).toBe("removed");
    // Its switch is cleared: the app's next start starts nothing.
    expect(made.settings().runnerOn).toBe("");
    expect(made.said).toEqual(["serve"]);
  });

  it("is failed at once, run wrongly, when it was run wrongly (exit 2); its log stays in the log", async () => {
    const made = setUp();
    made.runner.turnOn(KEY);
    await made.clock.advance(0);
    made.children[0]?.exit(2);
    await made.clock.advance(60_000);
    expect(made.runner.view()).toEqual({ state: "failed", trouble: "run_wrongly", setup: SETUP });
    expect(made.said).toEqual(["serve"]);
    expect(made.logged).toEqual(["It stopped unexpectedly (exit code 2)."]);
  });

  it("starts again after 1 s, 3 s and 10 s when it fails, then is failed, in fixed words", async () => {
    const made = setUp();
    made.runner.turnOn(KEY);
    for (const wait of [1_000, 3_000, 10_000]) {
      await made.clock.advance(0);
      made.children.at(-1)?.exit(1);
      await made.clock.advance(wait - 1);
      const before = made.children.length;
      await made.clock.advance(1);
      expect(made.children.length).toBe(before + 1);
    }
    await made.clock.advance(0);
    writeFileSync(made.logFile, "Started by the Quadit app\ncannot reach quadit.example\n");
    made.children.at(-1)?.emit("exit", null, "SIGSEGV");
    await made.clock.advance(60_000);
    expect(made.runner.view()).toEqual({ state: "failed", trouble: "stopped", setup: SETUP });
    expect(JSON.stringify(made.runner.view())).not.toContain("cannot reach");
    expect(made.logged.at(-1)).toBe("It stopped unexpectedly (signal SIGSEGV).");
    expect(made.children).toHaveLength(4);
  });

  it("gets its starts again after serving steadily for a minute", async () => {
    const made = setUp();
    await serving(made);
    for (let i = 0; i < 5; i++) {
      await made.clock.advance(60_000);
      made.children.at(-1)?.exit(1);
      await made.clock.advance(1_000 + 2_000);
      expect(made.runner.view().state).toBe("serving");
    }
  });

  it("is failed at once, without starts again, when it cannot be run at all", async () => {
    const made = setUp();
    made.runner.turnOn(KEY);
    await made.clock.advance(0);
    made.children[0]?.emit("error", new Error("spawn quadit ENOENT"));
    await made.clock.advance(60_000);
    expect(made.runner.view()).toEqual({ state: "failed", trouble: "could_not_start", setup: SETUP });
    expect(made.logged.at(-1)).toBe("It could not be started: spawn quadit ENOENT");
    expect(made.children).toHaveLength(1);
  });

  it("stops by closing its input, and turned off is off for the next start of the app too", async () => {
    const made = setUp();
    await serving(made);
    await made.runner.turnOff();
    expect(made.children[0]?.told).toEqual(["input closed"]);
    expect(made.runner.view().state).toBe("off");
    expect(made.settings().runnerOn).toBe("");
  });

  it("ends a runner outright that has not stopped 45 s after its input closed", async () => {
    const made = setUp({ obeys: false });
    await serving(made);
    const stopped = made.runner.turnOff();
    await made.clock.advance(44_999);
    expect(made.children[0]?.told).toEqual(["input closed"]);
    await made.clock.advance(1);
    await stopped;
    expect(made.children[0]?.told).toEqual(["input closed", "SIGKILL"]);
    expect(made.runner.view().state).toBe("off");
  });

  it("starts nothing when stopped while it got ready: the last check comes right before the start", async () => {
    const made = setUp();
    let ready = () => {};
    made.answers.ready = new Promise<void>((done) => (ready = done));
    made.runner.turnOn(KEY);
    await made.clock.advance(0);
    const stopped = made.runner.turnOff();
    ready();
    await stopped;
    await made.clock.advance(60_000);
    expect(made.said).toEqual([]);
    expect(made.children).toHaveLength(0);
    expect(made.runner.view().state).toBe("off");
  });

  it("a runner that never exits, not even ended outright, did not stop: nothing starts again on its own until status shows nothing working, or the person tries again", async () => {
    const made = setUp({ obeys: false, dies: false });
    await serving(made);
    const stopped = made.runner.turnOff();
    await made.clock.advance(45_000);
    expect(made.children[0]?.told).toEqual(["input closed", "SIGKILL"]);
    await made.clock.advance(4_999);
    expect(made.runner.view().state).toBe("serving");
    await made.clock.advance(1);
    // The wait after the kill is bounded: the stop returns.
    await stopped;
    expect(made.runner.view().state).toBe("not_stopped");
    expect(made.logged.at(-1)).toContain("did not stop");
    await made.clock.advance(10 * 60_000);
    expect(made.children).toHaveLength(1);

    // Status still shows it working: it stays so.
    const run = { run: "u1", task: "SVA-1", agent: "", words: "", since: "", folder: "" };
    made.runner.noteStatus({ setup: SETUP, serving: true, runs: [{ ...run, state: "working" }] });
    expect(made.runner.view().state).toBe("not_stopped");
    // Nothing of it serves or works any more: off.
    made.runner.noteStatus({ setup: SETUP, serving: false, runs: [{ ...run, state: "closed" }] });
    expect(made.runner.view().state).toBe("off");

    // Try again (the person's Turn on) starts it even while it is not_stopped.
    const again = setUp({ obeys: false, dies: false });
    await serving(again);
    const stopping = again.runner.turnOff();
    await again.clock.advance(50_000);
    await stopping;
    again.runner.turnOn(KEY);
    await again.clock.advance(2_000);
    expect(again.children).toHaveLength(2);
  });

  it("serves the server on this computer only once it is proven running, stops with it, and starts again with it", async () => {
    const made = setUp();
    let ready: (proven: boolean) => void = () => {};
    made.answers.serverReady = new Promise<boolean>((done) => (ready = done));
    made.runner.turnOn(KEY);
    await made.clock.advance(10_000);
    expect(made.said).toEqual([]);
    expect(made.runner.view().state).toBe("starting");
    ready(true);
    await made.clock.advance(2_000);
    expect(made.runner.view().state).toBe("serving");

    // It stops: so do the agents, their switch kept.
    await made.runner.serverDown("https://quadit.example");
    expect(made.children[0]?.told).toEqual(["input closed"]);
    expect(made.runner.view().state).toBe("off");
    expect(made.settings().runnerOn).toBe(KEY);
    // Another server's stop is not theirs.
    made.runner.serverUp("https://other.example");
    await made.clock.advance(2_000);
    expect(made.children).toHaveLength(1);
    // Back: they start again.
    made.runner.serverUp("https://quadit.example");
    await made.clock.advance(2_000);
    expect(made.runner.view().state).toBe("serving");
    expect(made.children).toHaveLength(2);

    // Failed to start: nothing is served.
    const failed = setUp();
    failed.answers.serverReady = Promise.resolve(false);
    failed.runner.turnOn(KEY);
    await failed.clock.advance(60_000);
    expect(failed.said).toEqual([]);
    expect(failed.runner.view().state).toBe("off");
  });

  it("off while a terminal serves this computer: says so, and tells each change of the setup, whatever the state", async () => {
    const made = setUp({ on: false });
    made.setStatus(detail({ serving: true }));
    made.runner.startWithApp();
    await made.clock.advance(0);
    expect(made.runner.view()).toEqual({ state: "terminal", setup: SETUP });
    const told = made.states.length;
    // The terminal's runner stopped: off, and told.
    made.runner.noteStatus(detail({ serving: false }));
    expect(made.runner.view().state).toBe("off");
    expect(made.states.length).toBe(told + 1);
    // Forgotten while off: the setup's going is told though the state stays off.
    await made.runner.forget("r1");
    expect(made.runner.view()).toEqual({ state: "off", setup: null });
    expect(made.states.length).toBe(told + 2);
  });

  it("at the app's quit, only closes its input, and starts nothing again", async () => {
    const made = setUp();
    await serving(made);
    made.runner.stopWithoutWaiting();
    await made.clock.advance(60_000);
    expect(made.children[0]?.told).toEqual(["input closed"]);
    expect(made.said).toEqual(["serve"]);
  });

  it("asks once, saying agents may be working, when it cannot tell within a few seconds; one check at a time", async () => {
    const made = setUp();
    await serving(made);
    // A status that never answers.
    made.setStatusPending(new Promise(() => {}));
    const asked: (number | null)[] = [];
    const ask = (working: number | null) => {
      asked.push(working);
      return true;
    };
    const first = made.runner.mayQuit(ask);
    const second = made.runner.mayQuit(ask);
    expect(second).toBe(first);
    await made.clock.advance(2_999);
    expect(asked).toEqual([]);
    await made.clock.advance(1);
    expect(await first).toBe(true);
    expect(asked).toEqual([null]);
    // A status that fails: unsure, asked.
    made.setStatusPending(Promise.reject(new Error("busy")));
    expect(await made.runner.mayQuit(ask)).toBe(true);
    expect(asked).toEqual([null, null]);
  });

  it("lets the app quit at once with no agent working, and asks first with some, saying how many", async () => {
    const made = setUp();
    const asked: (number | null)[] = [];
    const answering = (answer: boolean) => (working: number | null) => {
      asked.push(working);
      return answer;
    };
    expect(await made.runner.mayQuit(answering(false))).toBe(true);
    await serving(made);
    expect(await made.runner.mayQuit(answering(false))).toBe(true);
    const run = { run: "r", task: "SVA-1", agent: "coder", since: "", folder: "", words: "" };
    made.setStatus(
      detail({
        runs: [
          { ...run, state: "working" },
          { ...run, state: "waiting" },
          { ...run, state: "ending" },
        ],
      }),
    );
    expect(await made.runner.mayQuit(answering(false))).toBe(false);
    expect(await made.runner.mayQuit(answering(true))).toBe(true);
    expect(asked).toEqual([2, 2]);
  });

  it("sets the computer up with join, turning nothing on itself; forgetting the setup it replaces first, when asked", async () => {
    const made = setUp({ setUp: false });
    const computer = { computer: "r1", name: "Studio", token: "qd_secret" };
    expect(await made.runner.setUp("https://quadit.example", "acme", computer)).toEqual({ ok: true });
    await made.clock.advance(2_000);
    expect(made.said).toEqual([`join https://quadit.example acme ${JSON.stringify(computer)}`]);
    expect(made.runner.view().state).toBe("off");
    // Turned on by the one who kept the person's allowing (computer.ts).
    made.runner.turnOn(KEY);
    await made.clock.advance(2_000);
    expect(made.runner.view().state).toBe("serving");

    await made.runner.setUp("https://quadit.example", "other", computer, {
      replacing: { computer: "r1", local: true },
    });
    expect(made.said.slice(2, 4)).toEqual([
      "forget --local",
      `join https://quadit.example other ${JSON.stringify(computer)}`,
    ]);
    expect(made.runner.view().state).toBe("off");
    // The token was handed on, and is nowhere in what the runner keeps or shows.
    expect(JSON.stringify(made.runner.view())).not.toContain("qd_secret");
    expect(JSON.stringify(made.settings())).not.toContain("qd_secret");
  });

  it("starts only the setup it is on for, and only one the person allowed: never another set up meanwhile", async () => {
    // On for this setup, but the person's allowing taken back (its server left the app).
    const notAllowed = setUp({ on: true });
    notAllowed.settings().agentsAllowed = [];
    notAllowed.runner.startWithApp();
    await notAllowed.clock.advance(60_000);
    expect(notAllowed.said).toEqual([]);
    expect(notAllowed.runner.view().state).toBe("off");

    // Set up again in a terminal as another computer while the app was away: off until turned on for it.
    const other = setUp({ on: true });
    other.setStatus(detail({ setup: { ...SETUP, computer: { id: "r7", name: "Studio" } } }));
    other.settings().agentsAllowed.push("https://quadit.example w1 r7");
    other.runner.startWithApp();
    await other.clock.advance(60_000);
    expect(other.said).toEqual([]);

    // A start again after a failure checks it each time.
    const again = setUp();
    again.runner.turnOn(KEY);
    await again.clock.advance(0);
    again.setStatus(detail({ setup: { ...SETUP, computer: { id: "r7", name: "Studio" } } }));
    again.children[0]?.exit(1);
    await again.clock.advance(60_000);
    expect(again.said).toEqual(["serve"]);
    expect(again.runner.view().state).toBe("off");
  });

  it("stops before it forgets, and a refused forget leaves it serving as it was", async () => {
    const made = setUp();
    await serving(made);
    made.answers.forget = { ok: false, code: 5, words: "quadit.example cannot be reached: nothing was removed" };
    expect(await made.runner.forget("r1")).toEqual(made.answers.forget);
    expect(made.children[0]?.told).toEqual(["input closed"]);
    await made.clock.advance(2_000);
    expect(made.runner.view().state).toBe("serving");
    expect(made.settings().runnerOn).toBe(KEY);

    made.answers.forget = { ok: true };
    expect(await made.runner.forget("r1", { local: true })).toEqual({ ok: true });
    expect(made.guards).toEqual(["r1", "r1", "r1", "r1"]);
    expect(made.said.at(-1)).toBe("forget --local");
    expect(made.runner.view()).toEqual({ state: "off", setup: null });
    expect(made.settings().runnerOn).toBe("");
  });
});
