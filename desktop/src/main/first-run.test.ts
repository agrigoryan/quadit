import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import type { WebContentsView } from "electron";
import { describe, expect, it } from "vitest";
import type { PageHandlers } from "@/main/app-pages";
import { FirstRun } from "@/main/first-run";
import { ServerStore } from "@/main/servers";
import { Settings } from "@/main/settings";
import type { AddResult } from "@/shared/pages-api";

type SetUp = { ok: true; serverId: string; workspace: string | null } | { ok: false; error: string };

/** A promise and the function that settles it, for work a test holds until it lets it go. */
function held<T>(): { promise: Promise<T>; settle(value: T): void } {
  let settle: (value: T) => void = () => {};
  const promise = new Promise<T>((done) => (settle = done));
  return { promise, settle };
}

/**
 * A first run over stand-ins: the server list sets up with what `setUp`
 * gives and adds with what `add` gives; the windows record what they are
 * asked, a cover over no server giving the id "waiting-<n>". The window of
 * the server `covered`, when given, has another of the app's pages over it:
 * nothing more covers it.
 */
function harness({
  setUp = () => Promise.resolve<SetUp>({ ok: false, error: "not asked for" }),
  add = () => Promise.resolve<AddResult>({ ok: false, error: "not asked for" }),
  covered,
}: {
  setUp?: () => Promise<SetUp>;
  add?: () => Promise<AddResult>;
  covered?: () => string;
} = {}) {
  const dir = mkdtempSync(join(tmpdir(), "quadit-desktop-first-run-"));
  const settings = new Settings(join(dir, "settings.json"));
  const store = new ServerStore(join(dir, "servers.json"));
  let handlers: Partial<PageHandlers> = {};
  const covers: { serverId: string | null; closed: () => void }[] = [];
  const said: string[] = [];
  const setUps: (string | undefined)[] = [];
  const adds: (string | undefined)[] = [];
  let views = 0;
  const firstRun = new FirstRun({
    pages: {
      answer: (given) => (handlers = { ...handlers, ...given }),
      // Only the windows stand-in sees it.
      view: () => ({ id: ++views }) as unknown as WebContentsView,
    },
    settings,
    store,
    accountName: async () => "Lou Local",
    list: {
      setUpHere: (_name, id) => {
        setUps.push(id);
        return setUp();
      },
      add: (_address, _name, _insecure, id) => {
        adds.push(id);
        return add();
      },
      localServer: () => store.byOrigin("http://127.0.0.1:4780"),
    },
    windows: {
      cover: (_view, serverId, closed) => {
        if (serverId && serverId === covered?.()) {
          said.push(`front ${serverId}`);
          return undefined;
        }
        covers.push({ serverId, closed });
        said.push(`cover ${serverId ?? "new"}`);
        return { donor: serverId ? null : `waiting-${covers.length}` };
      },
      uncover: () => void said.push("uncover"),
      showAfresh: (serverId, path) => void said.push(`afresh ${serverId} ${path}`),
    },
  });
  /** Calls the page's method `name` as the first run's page would. */
  const call = <K extends keyof PageHandlers>(name: K, ...args: unknown[]) =>
    (handlers[name] as (sender: unknown, ...rest: unknown[]) => unknown)({}, ...args);
  return { firstRun, settings, store, covers, said, setUps, adds, call };
}

describe("FirstRun", () => {
  it("starts the app on its very first start only", () => {
    const { firstRun, settings, store } = harness();
    expect(firstRun.due()).toBe(true);
    store.add("http://127.0.0.1:4780", "This computer", { handoff: 1, inset: 1 });
    expect(firstRun.due()).toBe(false);
    settings.change({ setupDone: true });
    expect(firstRun.due()).toBe(false);
  });

  it("sets a new install up in the window made for it: its workspace loads under the page, whose going ends the first run", async () => {
    const { firstRun, settings, said, setUps, call } = harness({
      setUp: async () => ({ ok: true, serverId: "waiting-1", workspace: "personal" }),
    });
    firstRun.show();
    expect(await call("setUpHere", "Lou Local")).toEqual({ ok: true });
    expect(setUps).toEqual(["waiting-1"]);
    expect(settings.get().setupDone).toBe(false);
    await call("endFirstRun");
    expect(said).toEqual(["cover new", "afresh waiting-1 /personal", "uncover"]);
    expect(settings.get().setupDone).toBe(true);
  });

  it("opens an install set up before (its data kept) at its start", async () => {
    const { firstRun, said, call } = harness({
      setUp: async () => ({ ok: true, serverId: "local", workspace: null }),
    });
    firstRun.show();
    expect(await call("setUpHere", "Lou Local")).toEqual({ ok: true });
    await call("endFirstRun");
    expect(said).toEqual(["cover new", "afresh local /", "uncover"]);
  });

  it("covers the window of the server on this computer when its set-up is unfinished", () => {
    const { firstRun, store, said } = harness();
    const server = store.add("http://127.0.0.1:4780", "This computer", { handoff: 1, inset: 1 });
    firstRun.show();
    expect(said).toEqual([`cover ${server.id}`]);
  });

  it("is not shown over a window another of the app's pages covers, and is shown at the next asking", () => {
    let id = "";
    const { firstRun, settings, store, said } = harness({ covered: () => id });
    const server = store.add("http://127.0.0.1:4780", "This computer", { handoff: 1, inset: 1 });
    id = server.id;
    firstRun.show();
    expect(said).toEqual([`front ${server.id}`, "uncover"]);
    expect(settings.get().setupDone).toBe(false);
    id = "";
    firstRun.show();
    expect(said.at(-1)).toBe(`cover ${server.id}`);
  });

  it("gives away no id of a server already there: a server added over its window gets one of its own", async () => {
    const { firstRun, store, adds, call } = harness({ add: async () => ({ ok: false, error: "no" }) });
    store.add("http://127.0.0.1:4780", "This computer", { handoff: 1, inset: 1 });
    firstRun.show();
    await call("connectServer", "https://q.example");
    expect(adds).toEqual([undefined]);
  });

  it("lets a set-up a closed run began finish, but shows nothing of it", async () => {
    const done = held<SetUp>();
    const { firstRun, settings, said, covers, call } = harness({ setUp: () => done.promise });
    firstRun.show();
    const setting = call("setUpHere", "Lou Local");
    covers[0]?.closed();
    done.settle({ ok: true, serverId: "waiting-1", workspace: "personal" });
    expect(await setting).toMatchObject({ ok: false });
    expect(said).toEqual(["cover new", "uncover"]);
    expect(settings.get().setupDone).toBe(true);
  });

  it("never lets a closed run's late work end a newer run", async () => {
    const added = held<AddResult>();
    const { firstRun, said, covers, call } = harness({ add: () => added.promise });
    firstRun.show();
    const adding = call("connectServer", "https://q.example");
    covers[0]?.closed();
    firstRun.show();
    added.settle({
      ok: true,
      server: { id: "s", name: "q", origin: "https://q.example", transport: "secure", local: false },
    });
    await adding;
    // One uncover: the first run's, when its window closed. The newer one is still shown.
    expect(said).toEqual(["cover new", "uncover", "cover new"]);
  });
});
