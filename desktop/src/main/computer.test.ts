import { describe, expect, it } from "vitest";
import { Computer, type Question, viewOf } from "@/main/computer";
import type { RunnerView } from "@/main/runner";
import type { ComputerDetail, Done } from "@/main/runner-cli";
import type { AppSettings } from "@/main/settings";
import type { ComputerRequest } from "@/shared/bridge";

const A = { origin: "https://a.example", name: "Work" };
const B = { origin: "https://b.example", name: "Elsewhere" };
const TOKEN = "qd_4f3e2d1c0b9a8f7e6d5c4b3a2f1e0d9c";

const setupFor = (server: string, slug: string, name: string): NonNullable<ComputerDetail["setup"]> => ({
  server,
  workspace: { id: `id-${slug}`, slug, name },
  computer: { id: "r1", name: "Studio" },
});

function detail(setup: ComputerDetail["setup"], extra: Partial<ComputerDetail> = {}): ComputerDetail {
  return {
    version: "1.0.0",
    setup,
    serving: false,
    folders: [{ project_id: "p1", project: "SVA", path: "/Users/ann/game", label: "~/game", tied: true }],
    programs: [{ program: "claude", found: true, version: "2.1", signed_in: true, sign_in: "subscription" }],
    runs: [],
    closed: [],
    ...extra,
  };
}

/**
 * A computer over stand-ins: the quadit command answering `status`, the
 * runner, the person's answers to the app's questions and folder dialogs.
 * What was done is noted in `did`, in order.
 */
function setUp(setup: ComputerDetail["setup"] = null) {
  let status: ComputerDetail | Error = detail(setup);
  /** What status says from its next read on, once read once more. */
  let after: ComputerDetail | null = null;
  let view: RunnerView = { state: "off", setup };
  let settings = { agentsAllowed: [] as string[] } as AppSettings;
  const did: string[] = [];
  /** The computer each command was held to. */
  const guards: string[] = [];
  const questions: Question[] = [];
  const answers = {
    agree: true,
    folder: "/Users/ann/game" as string | null,
    add: { ok: true } as Done,
    forget: { ok: true } as Done,
    remove: { ok: true } as Done,
    /** What the folder dialog waits for before it answers: the person choosing. */
    choosing: Promise.resolve(),
  };
  const computer = new Computer<string>({
    cli: {
      available: true,
      status: async (options) => {
        if (options?.probe) did.push("probe");
        const now = status;
        if (after) {
          status = after;
          after = null;
        }
        if (now instanceof Error) throw now;
        return now;
      },
      add: async (computer, project, folder) => {
        guards.push(computer);
        did.push(`add ${project} ${folder}`);
        return answers.add;
      },
      remove: async (computer, project) => {
        guards.push(computer);
        did.push(`remove ${project}`);
        return answers.remove;
      },
    },
    runner: {
      view: () => view,
      setUp: async (server, workspace, given, { replacing } = {}) => {
        if (replacing) guards.push(replacing.computer);
        const forgetFirst = replacing ? (replacing.local ? "here" : "everywhere") : "no";
        did.push(`setUp ${server} ${workspace} ${given.computer} ${given.name} forget:${forgetFirst}`);
        status = detail(setupFor(server, workspace, "New"));
        return { ok: true };
      },
      forget: async (computer, options) => {
        guards.push(computer);
        did.push(options?.local ? "forget --local" : "forget");
        return answers.forget;
      },
      turnOn: () => void did.push("turnOn"),
      turnOff: async () => void did.push("turnOff"),
    },
    settings: { get: () => settings, change: (change) => (settings = { ...settings, ...change }) },
    ask: async (page, question) => {
      did.push(`asked on ${page}`);
      questions.push(question);
      return answers.agree;
    },
    pickFolder: async (page, project) => {
      did.push(`dialog on ${page} for ${project}`);
      await answers.choosing;
      did.push("chosen");
      return answers.folder;
    },
    showLog: () => void did.push("showLog"),
    hostName: () => "Studio",
  });
  return {
    computer,
    did,
    guards,
    questions,
    answers,
    settings: () => settings,
    setStatus: (next: ComputerDetail | Error) => (status = next),
    setStatusAfter: (next: ComputerDetail) => (after = next),
    setView: (next: Partial<RunnerView>) => (view = { ...view, ...next }),
  };
}

const setUpRequest = (slug = "acme", workspaceName = "Acme"): ComputerRequest => ({
  kind: "setUp",
  workspace: `id-${slug}`,
  slug,
  workspaceName,
  computer: "r9",
  name: "Studio",
  token: TOKEN,
});

describe("Computer, the per-server rule", () => {
  it("tells the page of the server and workspace it is set up for all of it", async () => {
    const { computer, setView } = setUp(setupFor(A.origin, "acme", "Acme"));
    setView({ state: "serving" });
    expect(await computer.handle(A, "page", { kind: "status", workspace: "id-acme" })).toEqual({
      ok: true,
      kept: false,
      status: {
        for: "here",
        state: "serving",
        view: {
          computer: { id: "r1", name: "Studio" },
          serving: false,
          folders: [{ project_id: "p1", project: "SVA", label: "~/game", tied: true }],
          programs: [
            {
              program: "claude",
              found: true,
              version: "2.1",
              signed_in: true,
              sign_in: "subscription",
              checked: false,
            },
          ],
          runs: [],
          closed: [],
        },
      },
    });
  });

  it("gives a page no local path, log line or words of the quadit command; runs only while they work or wait", () => {
    const view = viewOf(
      detail(setupFor(A.origin, "acme", "Acme"), {
        runs: [
          {
            run: "u1",
            task: "SVA-1",
            agent: "ann",
            state: "working",
            words: "working since 10:02",
            since: "",
            folder: "~/game",
          },
          {
            run: "u2",
            task: "SVA-2",
            agent: "ann",
            state: "closed",
            words: "closed in /Users/ann/game",
            since: "",
            folder: "",
          },
          { run: "u3", task: "SVA-3", agent: "", state: "ending", words: "ending", since: "", folder: "" },
        ],
        closed: [
          { why: "cannot_tell", folder: "~/game", run: "u2", task: "SVA-2", words: "/Users/ann/game: pid 12 unknown" },
        ],
        programs: [
          { program: "claude", found: true, version: "2.1", signed_in: true, sign_in: "subscription", probed_at: "x" },
          { program: "/usr/bin/evil", found: true, version: "", signed_in: false, sign_in: "unknown" },
        ],
      }),
    );
    expect(view.runs).toEqual([{ task: "SVA-1", agent: "ann", state: "working" }]);
    expect(view.closed).toEqual([{ folder: "~/game", task: "SVA-2", why: "cannot_tell" }]);
    expect(view.programs.map((p) => p.program)).toEqual(["claude"]);
    const said = JSON.stringify(view);
    for (const secret of ["/Users/ann", "pid", "since", "words", "/usr/bin"]) expect(said).not.toContain(secret);
  });

  it("tells a page of another workspace of that server only that workspace's name, and one of another server nothing", async () => {
    const { computer } = setUp(setupFor(A.origin, "acme", "Acme"));
    expect(await computer.handle(A, "page", { kind: "status", workspace: "id-games" })).toEqual({
      ok: true,
      kept: false,
      status: { for: "workspace", workspace: "Acme", name: "Studio" },
    });
    const other = await computer.handle(B, "page", { kind: "status", workspace: "id-acme" });
    expect(other).toEqual({ ok: true, kept: false, status: { for: "server", name: "Studio" } });
    // Not its server's address, its workspace, its folders or its programs.
    for (const secret of ["a.example", "Acme", "~/game", "claude"]) expect(JSON.stringify(other)).not.toContain(secret);
  });

  it("lets no page of another server or workspace change the computer: nothing is run", async () => {
    const { computer, did } = setUp(setupFor(A.origin, "acme", "Acme"));
    const changes: ComputerRequest[] = [
      { kind: "pickFolder", workspace: "id-acme", project: "SVA" },
      { kind: "removeFolder", workspace: "id-acme", project_id: "p1" },
      { kind: "turnOn", workspace: "id-acme" },
      { kind: "turnOff", workspace: "id-acme" },
      { kind: "forget", workspace: "id-acme" },
      { kind: "showLog", workspace: "id-acme" },
    ];
    for (const request of changes) {
      expect(await computer.handle(B, "page", request)).toEqual({ ok: false, failure: "not_this_setup" });
      expect(await computer.handle(A, "page", { ...request, workspace: "id-games" })).toEqual({
        ok: false,
        failure: "not_this_setup",
      });
    }
    expect(did).toEqual([]);
  });

  it("matches the workspace by its id: a page naming the slug in its place is another workspace's", async () => {
    const { computer, did } = setUp(setupFor(A.origin, "acme", "Acme"));
    expect(await computer.handle(A, "page", { kind: "status", workspace: "acme" })).toMatchObject({
      status: { for: "workspace" },
    });
    expect(await computer.handle(A, "page", { kind: "forget", workspace: "acme" })).toMatchObject({ ok: false });
    expect(did).toEqual([]);
  });

  it("is not set up for anyone before it is set up: a page learns only the name it would get", async () => {
    const { computer } = setUp(null);
    expect(await computer.handle(A, "page", { kind: "status", workspace: "id-acme" })).toEqual({
      ok: true,
      kept: false,
      status: { for: "none", name: "Studio" },
    });
    expect(await computer.handle(A, "page", { kind: "turnOn", workspace: "id-acme" })).toEqual({
      ok: false,
      failure: "not_this_setup",
    });
  });
});

describe("Computer, the app's own question", () => {
  it("asks before it sets a computer up for a server and workspace, once each, over the asking page", async () => {
    const made = setUp(null);
    const answer = await made.computer.handle(A, "page-1", setUpRequest());
    expect(answer).toMatchObject({ ok: true, status: { for: "here" } });
    expect(made.questions).toEqual([
      {
        message: "Let Acme on Work run agents on this computer?",
        detail: "They run as you, in the folders you choose.",
        agree: "Allow",
      },
    ]);
    expect(made.did).toEqual(["asked on page-1", `setUp ${A.origin} acme r9 Studio forget:no`]);
    expect(made.settings().agentsAllowed).toEqual([`${A.origin} id-acme`]);

    // Removed on the server, set up again: forgotten here first, and not asked again.
    made.setView({ state: "removed" });
    await made.computer.handle(A, "page-1", setUpRequest());
    expect(made.did.slice(2)).toEqual([`setUp ${A.origin} acme r9 Studio forget:here`]);
  });

  it("sets nothing up when the person does not allow it", async () => {
    const made = setUp(null);
    made.answers.agree = false;
    expect(await made.computer.handle(A, "page", setUpRequest())).toEqual({ ok: false, failure: "refused" });
    expect(made.did).toEqual(["asked on page"]);
    expect(made.settings().agentsAllowed).toEqual([]);
  });

  it("moves a computer of another server or workspace only when the person agrees, in a question naming both, forgetting it there first", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    // Allowed before: moving asks all the same.
    made.settings().agentsAllowed.push(`${B.origin} id-games`);
    await made.computer.handle(B, "page", setUpRequest("games", "Games"));
    expect(made.questions).toEqual([
      {
        message: "Move the agents on this computer to Games on Elsewhere?",
        detail:
          "They run for Acme on a.example now, and this computer is removed there. They run as you, in the folders you choose.",
        agree: "Move",
      },
    ]);
    expect(made.did.at(-1)).toBe(`setUp ${B.origin} games r9 Studio forget:everywhere`);
  });

  it("refuses to set up again a computer already serving the asking workspace", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    made.setView({ state: "serving" });
    expect(await made.computer.handle(A, "page", setUpRequest())).toEqual({ ok: false, failure: "not_this_setup" });
    expect(made.did).toEqual([]);
  });

  it("hands the token on, and keeps it nowhere: not in the settings, not in an answer", async () => {
    const made = setUp(null);
    const answer = await made.computer.handle(A, "page", setUpRequest());
    expect(JSON.stringify(answer)).not.toContain(TOKEN);
    expect(JSON.stringify(made.settings())).not.toContain(TOKEN);
    expect(JSON.stringify(made.did)).not.toContain(TOKEN);
  });
});

describe("Computer, what it does for its own page", () => {
  it("ties a folder chosen in the system's dialog, and gives the command's refusal as it said it", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    expect(
      await made.computer.handle(A, "page", { kind: "pickFolder", workspace: "id-acme", project: "SVA" }),
    ).toMatchObject({
      ok: true,
    });
    expect(made.did).toEqual(["dialog on page for SVA", "chosen", "add SVA /Users/ann/game"]);
    made.answers.add = { ok: false, code: 1, words: "the folder must not be your home folder itself" };
    expect(await made.computer.handle(A, "page", { kind: "pickFolder", workspace: "id-acme", project: "SVA" })).toEqual(
      { ok: false, failure: "folder", words: "the folder must not be your home folder itself" },
    );
    // Not a refusal of the folder (the command could not run): no words of it.
    made.answers.add = { ok: false, code: null, words: "spawn /Applications/Quadit.app/quadit ENOENT" };
    expect(await made.computer.handle(A, "page", { kind: "pickFolder", workspace: "id-acme", project: "SVA" })).toEqual(
      { ok: false, failure: "failed" },
    );
    // Cancelled: nothing is tied.
    made.answers.folder = null;
    await made.computer.handle(A, "page", { kind: "pickFolder", workspace: "id-acme", project: "SVA" });
    expect(made.did.filter((step) => step.startsWith("add"))).toHaveLength(3);
  });

  it("removes a folder by its project, turns the agents on and off, forgets, here only when asked, and shows the log", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    for (const request of [
      { kind: "removeFolder", workspace: "id-acme", project_id: "p1" },
      { kind: "turnOn", workspace: "id-acme" },
      { kind: "turnOff", workspace: "id-acme" },
      { kind: "forget", workspace: "id-acme", local: true },
      { kind: "showLog", workspace: "id-acme" },
    ] as ComputerRequest[])
      await made.computer.handle(A, "page", request);
    expect(made.did).toEqual(["remove p1", "turnOn", "turnOff", "forget --local", "showLog"]);
    // Each held to the computer the setup was just read as.
    expect(made.guards).toEqual(["r1", "r1"]);
  });

  it("holds every command to the computer it means: refused as another (set up again in a terminal), it says so, and gives no words", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    // The command refuses (exit 1) because the setup on disk changed under it.
    made.answers.add = { ok: false, code: 1, words: "this computer is set up as r7, not r1" };
    made.answers.remove = { ok: false, code: 1, words: "this computer is set up as r7, not r1" };
    made.answers.forget = { ok: false, code: 1, words: "this computer is set up as r7, not r1" };
    const replaced = { ...setupFor(A.origin, "acme", "Acme"), computer: { id: "r7", name: "Studio" } };
    const requests: ComputerRequest[] = [
      { kind: "pickFolder", workspace: "id-acme", project: "SVA" },
      { kind: "removeFolder", workspace: "id-acme", project_id: "p1" },
      { kind: "forget", workspace: "id-acme" },
    ];
    for (const request of requests) {
      made.setStatus(detail(setupFor(A.origin, "acme", "Acme")));
      made.setStatusAfter(detail(replaced));
      expect(await made.computer.handle(A, "page", request)).toEqual({ ok: false, failure: "not_this_setup" });
    }
    expect(made.guards).toEqual(["r1", "r1", "r1"]);
  });

  it("says a computer the app does not serve, while a runner does, is served elsewhere (a terminal)", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    made.setStatus(detail(setupFor(A.origin, "acme", "Acme"), { serving: true }));
    expect(await made.computer.handle(A, "page", { kind: "status", workspace: "id-acme" })).toMatchObject({
      status: { for: "here", state: "elsewhere" },
    });
  });

  it("probes the programs only when asked, and keeps its last good word when the command cannot say", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    const first = await made.computer.handle(A, "page", { kind: "status", workspace: "id-acme", probe: true });
    expect(made.did).toEqual(["probe"]);
    made.setStatus(new Error("quadit is busy in /Users/ann"));
    // Kept, and said to be.
    expect(await made.computer.handle(A, "page", { kind: "status", workspace: "id-acme" })).toEqual({
      ...first,
      kept: true,
    });
    // A change never acts on a kept word: it fails.
    expect(await made.computer.handle(A, "page", { kind: "turnOff", workspace: "id-acme" })).toEqual({
      ok: false,
      failure: "failed",
    });
    expect(made.did).toEqual(["probe"]);
    const fresh = setUp(null);
    fresh.setStatus(new Error("quadit is busy in /Users/ann"));
    expect(await fresh.computer.handle(A, "page", { kind: "status", workspace: "id-acme" })).toEqual({
      ok: false,
      failure: "failed",
    });
  });

  it("names why a removal was not done, by the command's exit, and no more", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    const forget = { kind: "forget", workspace: "id-acme" } as const;
    made.answers.forget = { ok: false, code: 5, words: "a.example cannot be reached: nothing was removed" };
    expect(await made.computer.handle(A, "page", forget)).toEqual({ ok: false, failure: "unreachable" });
    made.answers.forget = { ok: false, code: 3, words: "a runner serves this computer (pid 4242)" };
    expect(await made.computer.handle(A, "page", forget)).toEqual({ ok: false, failure: "serving" });
    made.answers.forget = { ok: false, code: 1, words: "SVA-1 is open here in /Users/ann/game" };
    made.setStatus(
      detail(setupFor(A.origin, "acme", "Acme"), {
        runs: [{ run: "u1", task: "SVA-1", agent: "", state: "working", words: "", since: "", folder: "" }],
      }),
    );
    expect(await made.computer.handle(A, "page", forget)).toEqual({ ok: false, failure: "open_runs" });
    made.setStatus(detail(setupFor(A.origin, "acme", "Acme")));
    expect(await made.computer.handle(A, "page", forget)).toEqual({ ok: false, failure: "failed" });
  });

  it("carries out changes one at a time", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    let choose = () => {};
    made.answers.choosing = new Promise<void>((done) => (choose = done));
    made.answers.folder = null;
    // The first waits in its dialog; the second waits its turn.
    const first = made.computer.handle(A, "page", { kind: "pickFolder", workspace: "id-acme", project: "SVA" });
    const second = made.computer.handle(A, "page", { kind: "turnOn", workspace: "id-acme" });
    await new Promise((done) => setImmediate(done));
    expect(made.did).toEqual(["dialog on page for SVA"]);
    choose();
    await Promise.all([first, second]);
    expect(made.did).toEqual(["dialog on page for SVA", "chosen", "turnOn"]);
  });
});
