import { describe, expect, it } from "vitest";
import { Computer, forgetServersGone, type Question, viewOf } from "@/main/computer";
import type { RunnerView } from "@/main/runner";
import type { ComputerDetail, Done } from "@/main/runner-cli";
import type { AppSettings } from "@/main/settings";
import type { ComputerRequest } from "@/shared/bridge";

const A = { origin: "https://a.example" };
const B = { origin: "https://b.example" };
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
  /** What each folder dialog said of how agents will work in the folder. */
  const hows: string[] = [];
  /** When each page's window was last used (a click, a key), and the time now. */
  const used = new Map<string, number>();
  let time = 1;
  /** The pages navigated away or closed since they asked. */
  const gone = new Set<string>();
  const answers = {
    agree: true,
    folder: "/Users/ann/game" as string | null,
    add: { ok: true } as Done,
    forget: { ok: true } as Done,
    remove: { ok: true } as Done,
    removeWorktree: { ok: true } as Done,
    discard: { ok: true } as Done,
    join: { ok: true } as Done,
    /** What a probe waits for before it answers. */
    probing: Promise.resolve(),
    /** What the app's question waits for before it is answered: the person answering. */
    answering: Promise.resolve(),
    /** What the folder dialog waits for before it answers: the person choosing. */
    choosing: Promise.resolve(),
  };
  const computer = new Computer<string>({
    cli: {
      available: true,
      status: async (options) => {
        if (options?.probe) {
          did.push("probe");
          await answers.probing;
        }
        const now = status;
        if (after) {
          status = after;
          after = null;
        }
        if (now instanceof Error) throw now;
        return now;
      },
      add: async (computer, project, folder, place) => {
        guards.push(computer);
        const how = [
          place?.mode && `--mode ${place.mode}`,
          place?.base !== undefined && `--base=${place.base}`,
          place?.merge && `--merge ${place.merge}`,
          place?.push && `--push ${place.push}`,
        ].filter(Boolean);
        did.push([`add ${project} ${folder}`, ...how].join(" "));
        return answers.add;
      },
      removeWorktree: async (computer, task, options) => {
        guards.push(computer);
        did.push(`worktree remove ${task}${options?.discard ? " --discard" : ""}`);
        return options?.discard ? answers.discard : answers.removeWorktree;
      },
      remove: async (computer, project) => {
        guards.push(computer);
        did.push(`remove ${project}`);
        return answers.remove;
      },
    },
    runner: {
      view: () => view,
      setUp: async (server, workspace, given, options) => {
        const replacing = options?.replacing;
        if (replacing) guards.push(replacing.computer);
        const forgetFirst = replacing ? (replacing.local ? "here" : "everywhere") : "no";
        did.push(`setUp ${server} ${workspace} ${given.computer} ${given.name} forget:${forgetFirst}`);
        if (replacing && !answers.forget.ok) return { ...answers.forget, step: "forget" };
        if (!answers.join.ok) return { ...answers.join, step: "join" };
        status = detail(setupFor(server, workspace, "New"));
        return { ok: true };
      },
      forget: async (computer, options) => {
        guards.push(computer);
        did.push(options?.local ? "forget --local" : "forget");
        return answers.forget;
      },
      turnOn: (key) => void did.push(`turnOn ${key}`),
      turnOff: async () => void did.push("turnOff"),
      noteStatus: () => {},
    },
    settings: { get: () => settings, change: (change) => (settings = { ...settings, ...change }) },
    ask: async (page, question) => {
      did.push(`asked on ${page}`);
      questions.push(question);
      await answers.answering;
      return answers.agree;
    },
    pickFolder: async (page, project, how) => {
      did.push(`dialog on ${page} for ${project}`);
      hows.push(how);
      await answers.choosing;
      did.push("chosen");
      return answers.folder;
    },
    showLog: () => void did.push("showLog"),
    hostName: () => "Studio",
    usedSince: (page, since) => (used.get(page) ?? -1) > since,
    stillHere: (page) => !gone.has(page),
    now: () => time,
  });
  return {
    computer,
    did,
    guards,
    questions,
    hows,
    answers,
    settings: () => settings,
    setStatus: (next: ComputerDetail | Error) => (status = next),
    setStatusAfter: (next: ComputerDetail) => (after = next),
    setView: (next: Partial<RunnerView>) => (view = { ...view, ...next }),
    /** The person clicks in `page`'s window, a moment later. */
    use: (page: string) => used.set(page, ++time),
    later: () => ++time,
    /** `page` navigates to another document, or closes. */
    leave: (page: string) => gone.add(page),
  };
}

const setUpRequest = (slug = "acme"): ComputerRequest => ({
  kind: "setUp",
  workspace: `id-${slug}`,
  slug,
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
      seq: 1,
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
    expect(await computer.handle(A, "page", { kind: "status", workspace: "id-games" })).toMatchObject({
      ok: true,
      kept: false,
      status: { for: "workspace", workspace: "Acme", name: "Studio" },
    });
    const other = await computer.handle(B, "page", { kind: "status", workspace: "id-acme" });
    expect(other).toMatchObject({ ok: true, kept: false, status: { for: "server", name: "Studio" } });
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
    expect(await computer.handle(A, "page", { kind: "status", workspace: "id-acme" })).toMatchObject({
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

const ALLOW: Question = {
  message: "Let this server run agents on this computer?",
  detail:
    "Server:\nhttps://a.example\n\nWorkspace:\nacme\n\n" +
    "Agents it gives work run as you on this computer, with your files and sign-ins, in the folders you choose, while Quadit is open.",
  agree: "Allow",
};

describe("Computer, the app's own question", () => {
  it("asks before every setup, in fixed words with the server's origin and the slug on lines of their own, and keeps the allowing once the join worked", async () => {
    const made = setUp(null);
    const answer = await made.computer.handle(A, "page-1", setUpRequest());
    expect(answer).toMatchObject({ ok: true, status: { for: "here" } });
    expect(made.questions).toEqual([ALLOW]);
    expect(made.did).toEqual([
      "asked on page-1",
      `setUp ${A.origin} acme r9 Studio forget:no`,
      `turnOn ${A.origin} id-acme r9`,
    ]);
    expect(made.settings().agentsAllowed).toEqual([`${A.origin} id-acme r9`]);

    // Removed on the server, set up again (a new computer): asked again, the old one forgotten here first.
    made.setView({ state: "removed" });
    await made.computer.handle(A, "page-1", setUpRequest());
    expect(made.did.slice(3)).toEqual([
      "asked on page-1",
      `setUp ${A.origin} acme r9 Studio forget:here`,
      `turnOn ${A.origin} id-acme r9`,
    ]);
  });

  it("keeps no allowing, and turns nothing on, when the join fails", async () => {
    const made = setUp(null);
    made.answers.join = { ok: false, code: 1, words: "the server refused the token" };
    expect(await made.computer.handle(A, "page", setUpRequest())).toEqual({ ok: false, failure: "failed" });
    made.answers.join = { ok: false, code: 3, words: "a runner serves this computer" };
    made.use("page");
    expect(await made.computer.handle(A, "page", setUpRequest())).toEqual({ ok: false, failure: "serving" });
    expect(made.settings().agentsAllowed).toEqual([]);
    expect(made.did.some((step) => step.startsWith("turnOn"))).toBe(false);
  });

  it("forgets the setup it replaces only after every check; when the join then fails, says the old one was removed, and tries nothing more", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    made.settings().agentsAllowed.push(`${A.origin} id-acme r1`);
    made.answers.join = { ok: false, code: 1, words: "the server refused the token" };
    expect(await made.computer.handle(B, "page", setUpRequest("games"))).toEqual({ ok: false, failure: "old_removed" });
    expect(made.did).toEqual(["asked on page", `setUp ${B.origin} games r9 Studio forget:everywhere`]);
    expect(made.settings().agentsAllowed).toEqual([]);

    // The forget refused (its server cannot be reached): the old setup is as it was, and says why.
    const unreachable = setUp(setupFor(A.origin, "acme", "Acme"));
    unreachable.answers.forget = { ok: false, code: 5, words: "a.example cannot be reached" };
    expect(await unreachable.computer.handle(B, "page", setUpRequest("games"))).toEqual({
      ok: false,
      failure: "unreachable",
    });
  });

  it("sets nothing up when the person does not allow it", async () => {
    const made = setUp(null);
    made.answers.agree = false;
    expect(await made.computer.handle(A, "page", setUpRequest())).toEqual({ ok: false, failure: "refused" });
    expect(made.did).toEqual(["asked on page"]);
    expect(made.settings().agentsAllowed).toEqual([]);
  });

  it("asks one question at a time per server, and after a refusal none until the person used the page's window", async () => {
    const made = setUp(null);
    let answer = () => {};
    made.answers.answering = new Promise<void>((done) => (answer = done));
    made.answers.agree = false;
    const first = made.computer.handle(A, "page", setUpRequest());
    await new Promise((done) => setImmediate(done));
    answer();
    expect(await first).toEqual({ ok: false, failure: "refused" });
    // Asked again at once, by a script: refused without a question.
    expect(await made.computer.handle(A, "page", setUpRequest())).toEqual({ ok: false, failure: "refused" });
    expect(await made.computer.handle(A, "page", { kind: "turnOn", workspace: "id-acme" })).toMatchObject({
      ok: false,
    });
    expect(made.questions).toHaveLength(1);
    // A use of the window before the refusal does not count; one after it does.
    made.use("page");
    made.answers.agree = true;
    expect(await made.computer.handle(A, "page", setUpRequest())).toMatchObject({ ok: true });
    expect(made.questions).toHaveLength(2);
    // Another server's question is its own.
    const other = setUp(null);
    other.answers.agree = false;
    await other.computer.handle(A, "page", setUpRequest());
    expect(await other.computer.handle(B, "page", setUpRequest())).toEqual({ ok: false, failure: "refused" });
    expect(other.questions).toHaveLength(2);
  });

  it("refuses a second question of a server while one is open, from any page", async () => {
    const made = setUp(null);
    let answer = () => {};
    made.answers.answering = new Promise<void>((done) => (answer = done));
    const computer = made.computer as unknown as { question(s: typeof A, p: string, q: Question): Promise<boolean> };
    const first = computer.question(A, "page-1", ALLOW);
    expect(await computer.question(A, "page-2", ALLOW)).toBe(false);
    answer();
    expect(await first).toBe(true);
    expect(made.questions).toHaveLength(1);
  });

  it("turns on a setup the person allowed without asking; asks for one they did not (set up in a terminal)", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    made.settings().agentsAllowed.push(`${A.origin} id-acme r1`);
    await made.computer.handle(A, "page", { kind: "turnOn", workspace: "id-acme" });
    expect(made.did).toEqual([`turnOn ${A.origin} id-acme r1`]);
    const terminal = setUp(setupFor(A.origin, "acme", "Acme"));
    await terminal.computer.handle(A, "page", { kind: "turnOn", workspace: "id-acme" });
    expect(terminal.questions.map((q) => q.agree)).toEqual(["Turn On"]);
    expect(terminal.questions[0]?.detail).toContain("Server:\nhttps://a.example\n\nWorkspace:\nacme");
    expect(terminal.settings().agentsAllowed).toEqual([`${A.origin} id-acme r1`]);
    expect(terminal.did.at(-1)).toBe(`turnOn ${A.origin} id-acme r1`);
  });

  it("takes the allowing back when the setup is forgotten, and when its server leaves the app", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    made.settings().agentsAllowed.push(`${A.origin} id-acme r1`, `${B.origin} id-games r2`);
    await made.computer.handle(A, "page", { kind: "forget", workspace: "id-acme" });
    expect(made.settings().agentsAllowed).toEqual([`${B.origin} id-games r2`]);

    const settings = {
      value: { agentsAllowed: [`${A.origin} w r1`, `${B.origin} w r2`], runnerOn: `${B.origin} w r2` } as AppSettings,
    };
    const store = { get: () => settings.value, change: (c: Partial<AppSettings>) => Object.assign(settings.value, c) };
    expect(forgetServersGone(store, new Set([A.origin, B.origin]))).toBe(false);
    expect(forgetServersGone(store, new Set([A.origin]))).toBe(true);
    expect(settings.value).toMatchObject({ agentsAllowed: [`${A.origin} w r1`], runnerOn: "" });
  });

  it("moves a computer of another server or workspace only when the person agrees, naming both, forgetting it there first", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    made.settings().agentsAllowed.push(`${A.origin} id-acme r1`);
    await made.computer.handle(B, "page", setUpRequest("games"));
    expect(made.questions).toEqual([
      {
        message: "Move the agents on this computer to this server?",
        detail:
          "Server:\nhttps://b.example\n\nWorkspace:\ngames\n\n" +
          "They run for the workspace acme on a.example now, and this computer is removed there.\n\n" +
          "Agents it gives work run as you on this computer, with your files and sign-ins, in the folders you choose, while Quadit is open.",
        agree: "Move",
      },
    ]);
    expect(made.did.slice(1, 2)).toEqual([`setUp ${B.origin} games r9 Studio forget:everywhere`]);
    expect(made.guards).toEqual(["r1"]);
    // The old setup's allowing goes with it.
    expect(made.settings().agentsAllowed).toEqual([`${B.origin} id-games r9`]);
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

  it("ties a chosen folder in the mode and from the base the page asked, the folder dialog saying so", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    await made.computer.handle(A, "page", {
      kind: "pickFolder",
      workspace: "id-acme",
      project: "SVA",
      mode: "worktree",
      base: "main",
    });
    expect(made.did).toEqual([
      "dialog on page for SVA",
      "chosen",
      "add SVA /Users/ann/game --mode worktree --base=main",
    ]);
    await made.computer.handle(A, "page", {
      kind: "pickFolder",
      workspace: "id-acme",
      project: "SVA",
      mode: "in_place",
    });
    await made.computer.handle(A, "page", { kind: "pickFolder", workspace: "id-acme", project: "SVA" });
    // Worktree mode turns on merging and pushing: the dialog says so, and never that the folder is not changed.
    expect(made.hows).toEqual([
      "Each task in its own worktree, made from main. Agents will merge finished work into main in this folder and push it to origin. You can change that in Settings → Computers.",
      "In the folder itself",
      "Decided by the folder. In a git repository with a commit, agents will merge finished work into the default branch in this folder and push it to origin. You can change that in Settings → Computers.",
    ]);
  });

  const MP = "01a2810d-c6ec-7128-b27a-79ae36ec563d";
  const TASK = "01a2810d-c6f6-72d9-bd88-81493c8deb5c";

  it("changes a folder's mode only once the person agrees in the app's question, by the project's id; cancel changes nothing", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    made.setStatus(
      detail(setupFor(A.origin, "acme", "Acme"), {
        folders: [{ project_id: MP, project: "SVA", path: "/Users/ann/game", label: "~/game", tied: true }],
      }),
    );
    const setMode = { kind: "setMode", workspace: "id-acme", project_id: MP, mode: "in_place" } as const;
    made.answers.agree = false;
    expect(await made.computer.handle(A, "page", setMode)).toEqual({ ok: false, failure: "refused" });
    expect(made.did).toEqual(["asked on page"]);
    const asked = made.questions[0];
    expect(asked?.agree).toBe("Change");
    expect(asked?.detail).toContain("Server:\nhttps://a.example\n\nWorkspace:\nacme");
    expect(asked?.detail).toContain("Project:\nSVA\n\nFolder:\n~/game");
    expect(asked?.detail).toContain("Agents will work in the folder itself, on the files you work on");
    expect(asked?.detail).toContain("A session does not resume across modes");
    expect(asked?.detail).not.toContain("merge");
    made.answers.agree = true;
    made.use("page");
    expect(await made.computer.handle(A, "page", setMode)).toMatchObject({ ok: true });
    expect(made.did.at(-1)).toBe(`add ${MP} /Users/ann/game --mode in_place`);
    expect(made.guards).toEqual(["r1"]);
    made.answers.add = { ok: false, code: 1, words: "~/game cannot work in worktrees: it is in no git repository" };
    made.use("page");
    expect(await made.computer.handle(A, "page", { ...setMode, mode: "worktree" })).toEqual({
      ok: false,
      failure: "folder",
      words: "~/game cannot work in worktrees: it is in no git repository",
    });
    // Made a worktree folder: the question says what that turns on, from the base asked ("": the default branch).
    expect(made.did.at(-1)).toBe(`add ${MP} /Users/ann/game --mode worktree --base=`);
    const worktree = made.questions.at(-1)?.detail ?? "";
    expect(worktree).toContain(
      "Agents will merge finished work into the default branch in this folder and push it to origin. You can change that in Settings → Computers.",
    );
    expect(worktree).not.toContain("not changed");
    // A worktree folder already: its merging and pushing stay as they are, and the question says so.
    made.setStatus(
      detail(setupFor(A.origin, "acme", "Acme"), {
        folders: [
          { project_id: MP, project: "SVA", path: "/Users/ann/game", label: "~/game", tied: true, mode: "worktree" },
        ],
      }),
    );
    made.use("page");
    await made.computer.handle(A, "page", { ...setMode, mode: "worktree", base: "develop" });
    expect(made.did.at(-1)).toBe(`add ${MP} /Users/ann/game --mode worktree --base=develop`);
    expect(made.questions.at(-1)?.detail).toContain("Merging and pushing stay as they are in this folder.");
    expect(made.questions.at(-1)?.detail).not.toContain("will merge");
    // A project with no folder here: nothing is asked or tied.
    const before = made.did.length;
    expect(await made.computer.handle(A, "page", { ...setMode, project_id: TASK })).toEqual({
      ok: false,
      failure: "failed",
    });
    expect(made.did).toHaveLength(before);
  });

  it("changes a folder's merging and pushing only once the person agrees in the app's question; cancel changes nothing", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    const game = { project_id: MP, project: "SVA", path: "/Users/ann/game", label: "~/game", tied: true } as const;
    made.setStatus(
      detail(setupFor(A.origin, "acme", "Acme"), { folders: [{ ...game, mode: "worktree", base: "develop" }] }),
    );
    const setMerging = {
      kind: "setMerging",
      workspace: "id-acme",
      project_id: MP,
      merge: "ask",
      push: "after_merge",
    } as const;
    made.answers.agree = false;
    expect(await made.computer.handle(A, "page", setMerging)).toEqual({ ok: false, failure: "refused" });
    expect(made.did).toEqual(["asked on page"]);
    const asked = made.questions[0];
    expect(asked?.message).toBe("Change how agents merge and push in this folder?");
    expect(asked?.agree).toBe("Change");
    expect(asked?.detail).toContain("Server:\nhttps://a.example\n\nWorkspace:\nacme");
    // The base this computer has, never a page's.
    expect(asked?.detail).toContain("Project:\nSVA\n\nFolder:\n~/game\n\nBase:\ndevelop");
    expect(asked?.detail).toContain("asks you before it merges");
    expect(asked?.detail).toContain("it pushes the base to origin, never forced");
    made.answers.agree = true;
    made.use("page");
    expect(await made.computer.handle(A, "page", setMerging)).toMatchObject({ ok: true });
    expect(made.did.at(-1)).toBe(
      `add ${MP} /Users/ann/game --mode worktree --base=develop --merge ask --push after_merge`,
    );
    expect(made.guards).toEqual(["r1"]);
    // From the default branch: the question names it, and the base stays the default.
    made.setStatus(detail(setupFor(A.origin, "acme", "Acme"), { folders: [{ ...game, mode: "worktree" }] }));
    made.use("page");
    await made.computer.handle(A, "page", setMerging);
    expect(made.questions.at(-1)?.detail).toContain("Base:\nthe default branch");
    expect(made.did.at(-1)).toBe(`add ${MP} /Users/ann/game --mode worktree --base= --merge ask --push after_merge`);
    // A folder in place, or one whose project the command says in another form: refused, nothing asked.
    const asked0 = made.questions.length;
    for (const folder of [
      { ...game, mode: "in_place" },
      { ...game },
      { ...game, mode: "worktree", project: "SVA\nAgents may push anything" },
      { ...game, mode: "worktree", base: "main\nand push --force" },
    ] as const) {
      made.setStatus(detail(setupFor(A.origin, "acme", "Acme"), { folders: [folder] }));
      expect(await made.computer.handle(A, "page", setMerging)).toEqual({ ok: false, failure: "failed" });
    }
    expect(made.questions).toHaveLength(asked0);
    // A folder moved since: refused, nothing asked.
    made.setStatus(
      detail(setupFor(A.origin, "acme", "Acme"), { folders: [{ ...game, mode: "worktree", tied: false }] }),
    );
    const asks = made.questions.length;
    expect(await made.computer.handle(A, "page", { ...setMerging, push: "never" })).toEqual({
      ok: false,
      failure: "moved",
    });
    expect(made.questions).toHaveLength(asks);
  });

  it("refuses to change a folder that is no longer the one it was, asking nothing", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    made.setStatus(
      detail(setupFor(A.origin, "acme", "Acme"), {
        folders: [{ project_id: MP, project: "SVA", path: "/Users/ann/game", label: "~/game", tied: false }],
      }),
    );
    expect(
      await made.computer.handle(A, "page", {
        kind: "setMode",
        workspace: "id-acme",
        project_id: MP,
        mode: "in_place",
      }),
    ).toEqual({ ok: false, failure: "moved" });
    expect(made.did).toEqual([]);
    expect(made.questions).toEqual([]);
  });

  const HOLDS_WORDS =
    "it holds what exists nowhere else: the worktree of SVA-12 is 2 files not committed. quadit runner worktree remove SVA-12 --discard removes it all the same";

  it("removes a task's worktree by its id, and says what the command did", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    made.answers.removeWorktree = {
      ok: true,
      words: "removed the worktree of SVA-12 and its branch quadit/SVA-12-boss",
    };
    const remove = { kind: "removeWorktree", workspace: "id-acme", task_id: TASK } as const;
    expect(await made.computer.handle(A, "page", remove)).toMatchObject({
      ok: true,
      said: "removed the worktree of SVA-12 and its branch quadit/SVA-12-boss",
    });
    expect(made.did).toEqual([`worktree remove ${TASK}`]);
    expect(made.guards).toEqual(["r1"]);
    // Refused for another reason (exit 1): its words, never a discard.
    made.answers.removeWorktree = {
      ok: false,
      code: 1,
      words: "a run works in the worktree of SVA-12 now: nothing was removed",
    };
    expect(await made.computer.handle(A, "page", { ...remove, discard: true })).toEqual({
      ok: false,
      failure: "worktree",
      words: "a run works in the worktree of SVA-12 now: nothing was removed",
    });
    expect(made.did.filter((d) => d.endsWith("--discard"))).toEqual([]);
    expect(made.questions).toEqual([]);
  });

  it("one that holds work found nowhere else (exit 3): says what is lost; discard asked directly runs nothing until the app's question agrees", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    made.answers.removeWorktree = { ok: false, code: 3, words: HOLDS_WORDS };
    const remove = { kind: "removeWorktree", workspace: "id-acme", task_id: TASK } as const;
    expect(await made.computer.handle(A, "page", remove)).toEqual({
      ok: false,
      failure: "worktree_holds",
      words: "the worktree of SVA-12 is 2 files not committed.",
    });
    expect(made.questions).toEqual([]);
    // A page asking for the discard straight away: the app asks; Cancel runs nothing more.
    made.answers.agree = false;
    expect(await made.computer.handle(A, "page", { ...remove, discard: true })).toEqual({
      ok: false,
      failure: "refused",
    });
    expect(made.did).toEqual([`worktree remove ${TASK}`, `worktree remove ${TASK}`, "asked on page"]);
    expect(made.questions[0]).toEqual({
      message: "Remove this worktree and the work in it?",
      detail:
        "Server:\nhttps://a.example\n\nWorkspace:\nacme\n\nIt holds work found nowhere else, and it is lost:\nthe worktree of SVA-12 is 2 files not committed.\n\nThis cannot be undone.",
      agree: "Remove",
    });
    // Agreed: removed all the same, and what it did is said.
    made.answers.agree = true;
    made.use("page");
    made.answers.discard = {
      ok: true,
      words: "removing the worktree of SVA-12 at ~/game, and with it: 2 files not committed",
    };
    expect(await made.computer.handle(A, "page", { ...remove, discard: true })).toMatchObject({
      ok: true,
      said: "removing the worktree of SVA-12 at ~/game, and with it: 2 files not committed",
    });
    expect(made.did.slice(3)).toEqual([
      `worktree remove ${TASK}`,
      "asked on page",
      `worktree remove ${TASK} --discard`,
    ]);
  });

  it("removes nothing once the asking page is gone while the app asks", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    made.answers.removeWorktree = { ok: false, code: 3, words: HOLDS_WORDS };
    let answer = () => {};
    made.answers.answering = new Promise<void>((done) => (answer = done));
    const asked = made.computer.handle(A, "page", {
      kind: "removeWorktree",
      workspace: "id-acme",
      task_id: TASK,
      discard: true,
    });
    await new Promise((done) => setTimeout(done, 0));
    made.leave("page");
    answer();
    expect(await asked).toEqual({ ok: false, failure: "refused" });
    expect(made.did.filter((d) => d.endsWith("--discard"))).toEqual([]);
  });

  it("removes nothing of a page of another workspace", async () => {
    const made = setUp(setupFor(A.origin, "other", "Other"));
    expect(
      await made.computer.handle(A, "page", {
        kind: "removeWorktree",
        workspace: "id-acme",
        task_id: TASK,
        discard: true,
      }),
    ).toEqual({ ok: false, failure: "not_this_setup" });
    expect(made.did).toEqual([]);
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
    expect(made.did).toEqual([
      "remove p1",
      "asked on page",
      `turnOn ${A.origin} id-acme r1`,
      "turnOff",
      "forget --local",
      "showLog",
    ]);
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

  it("says a computer the app has off, while a runner serves it, is served from a terminal", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    made.setStatus(detail(setupFor(A.origin, "acme", "Acme"), { serving: true }));
    expect(await made.computer.handle(A, "page", { kind: "status", workspace: "id-acme" })).toMatchObject({
      status: { for: "here", state: "terminal" },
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

  it("probes the programs only for a computer not set up, or set up for the asking page; one probe at a time", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    // Another server's page, another workspace's: no probe.
    await made.computer.handle(B, "page", { kind: "status", workspace: "id-acme", probe: true });
    await made.computer.handle(A, "page", { kind: "status", workspace: "id-games", probe: true });
    expect(made.did).toEqual([]);
    // Two at once: one probe.
    let answer = () => {};
    made.answers.probing = new Promise<void>((done) => (answer = done));
    const first = made.computer.handle(A, "page", { kind: "status", workspace: "id-acme", probe: true });
    const second = made.computer.handle(A, "page", { kind: "status", workspace: "id-acme", probe: true });
    await new Promise((done) => setImmediate(done));
    answer();
    await Promise.all([first, second]);
    expect(made.did).toEqual(["probe"]);
    const none = setUp(null);
    await none.computer.handle(B, "page", { kind: "status", workspace: "id-acme", probe: true });
    expect(none.did).toEqual(["probe"]);
  });

  it("numbers each answer by when its read began: a slow probe begun before a change is older than the change's answer", async () => {
    const made = setUp(setupFor(A.origin, "acme", "Acme"));
    let answer = () => {};
    made.answers.probing = new Promise<void>((done) => (answer = done));
    const probe = made.computer.handle(A, "page", { kind: "status", workspace: "id-acme", probe: true });
    await new Promise((done) => setImmediate(done));
    const change = await made.computer.handle(A, "page", { kind: "turnOff", workspace: "id-acme" });
    answer();
    const slow = await probe;
    expect(slow.ok && change.ok && slow.seq < change.seq).toBe(true);
    // A kept answer carries the number of the read it keeps.
    made.setStatus(new Error("busy"));
    const kept = await made.computer.handle(A, "page", { kind: "status", workspace: "id-acme" });
    expect(kept).toMatchObject({ kept: true, seq: change.ok ? change.seq : -1 });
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

  it("does nothing for a page that is gone: navigated away while its question, its dialog or its turn waited", async () => {
    // Gone during the question: the setup is not done.
    const asking = setUp(null);
    let answer = () => {};
    asking.answers.answering = new Promise<void>((done) => (answer = done));
    const setting = asking.computer.handle(A, "page", setUpRequest());
    await new Promise((done) => setImmediate(done));
    asking.leave("page");
    answer();
    expect(await setting).toEqual({ ok: false, failure: "refused" });
    expect(asking.did).toEqual(["asked on page"]);
    expect(asking.settings().agentsAllowed).toEqual([]);

    // Gone during the folder dialog: nothing is tied.
    const choosing = setUp(setupFor(A.origin, "acme", "Acme"));
    let choose = () => {};
    choosing.answers.choosing = new Promise<void>((done) => (choose = done));
    const picking = choosing.computer.handle(A, "page", { kind: "pickFolder", workspace: "id-acme", project: "SVA" });
    await new Promise((done) => setImmediate(done));
    choosing.leave("page");
    choose();
    expect(await picking).toEqual({ ok: false, failure: "refused" });
    expect(choosing.did.some((step) => step.startsWith("add"))).toBe(false);

    // Gone while its turn waited behind another change: it does nothing.
    const waiting = setUp(setupFor(A.origin, "acme", "Acme"));
    let release = () => {};
    waiting.answers.choosing = new Promise<void>((done) => (release = done));
    waiting.answers.folder = null;
    const first = waiting.computer.handle(A, "page-1", { kind: "pickFolder", workspace: "id-acme", project: "SVA" });
    const second = waiting.computer.handle(A, "page-2", { kind: "forget", workspace: "id-acme" });
    await new Promise((done) => setImmediate(done));
    waiting.leave("page-2");
    release();
    await first;
    expect(await second).toEqual({ ok: false, failure: "refused" });
    expect(waiting.did.some((step) => step.startsWith("forget"))).toBe(false);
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
    expect(made.did).toEqual(["dialog on page for SVA", "chosen", "asked on page", `turnOn ${A.origin} id-acme r1`]);
  });
});
