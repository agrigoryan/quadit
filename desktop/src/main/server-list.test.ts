import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it, vi } from "vitest";
import type { Fetch } from "@/main/probe";
import { ServerStore } from "@/main/servers";

vi.mock("electron", () => ({ ipcMain: { handle() {} }, shell: {}, webContents: { getAllWebContents: () => [] } }));

const { AppPages } = await import("@/main/app-pages");
const { Requests } = await import("@/main/requests");
const { ServerChecks } = await import("@/main/server-checks");
const { LOCAL_NAME, ServerList } = await import("@/main/server-list");

const ORIGIN = "http://127.0.0.1:4780";

type Owner = { ok: true; workspace: string | null } | { ok: false; error: string };

/**
 * A server list whose server on this computer starts at once (or fails to,
 * with `startError`) and answers set-up with `owner`, one answer per call.
 */
function setUp(owner: Owner[], startError?: string, mayStop: (control: string) => boolean = () => true) {
  const store = new ServerStore(join(mkdtempSync(join(tmpdir(), "quadit-desktop-list-")), "servers.json"));
  const windowFetches = new Map<string, Fetch>();
  const shown: { serverId: string; path: string; inset?: number }[] = [];
  const ownerAsked: { fetch: Fetch; name: string }[] = [];
  const controlled: string[] = [];
  const stopsAsked: string[] = [];
  // The server it runs answers as this tree's server does.
  const fetcher: Fetch = async (url) =>
    new URL(url).pathname === "/api/v1/version"
      ? Response.json({ name: "quadit", version: "9.9.9", desktop: { handoff: 1, inset: 1 } })
      : new Response(null, { status: 404 });
  const windows = {
    show: () => {},
    idForWelcomeServer: (id: string | undefined) => id,
    // The page starts over: the app changed the window's session under it.
    // What the server speaks as its window is made, which takes its frame from it.
    showAfresh: (serverId: string, path: string) =>
      void shown.push({ serverId, path, inset: store.get(serverId)?.inset }),
    fetcher: (serverId: string) => {
      const fetch: Fetch = async () => new Response(null, { status: 404 });
      windowFetches.set(serverId, fetch);
      return fetch;
    },
    forget: async () => {},
    dismissBar: () => {},
    retryFrom: () => {},
  };
  let port: number | null = null;
  const local = {
    available: true,
    dataDir: "/data/server",
    logFile: "/data/server/server.log",
    origin: () => (port === null ? null : ORIGIN),
    state: () => ({ kind: "running" as const }),
    setUp: async () => {
      if (startError) throw new Error(startError);
      port = 4780;
      return ORIGIN;
    },
    setUpOwner: async (fetch: Fetch, name: string) => {
      ownerAsked.push({ fetch, name });
      return owner.shift() ?? { ok: false as const, error: "no answer" };
    },
    start: () => void controlled.push("start"),
    stop: async () => void controlled.push("stop"),
    restart: async () => void controlled.push("restart"),
  };
  const list = new ServerList(
    store,
    windows,
    new AppPages("file:///app/pages/", "/app/preload.js"),
    new Requests(
      () => false,
      () => {},
    ),
    {
      fetcher,
      checks: new ServerChecks(store, fetcher, () => {}),
      signIn: () => {},
      local,
      mayStop: async (control) => {
        stopsAsked.push(control);
        return mayStop(control);
      },
    },
  );
  return { list, store, shown, ownerAsked, windowFetches, controlled, stopsAsked };
}

describe("ServerList.control", () => {
  it("starts, stops and restarts the server on this computer as the person asks", async () => {
    const { list, controlled } = setUp([{ ok: true, workspace: "personal" }]);
    await list.setUpHere("Lou Local");
    await list.control("stop");
    await list.control("start");
    await list.control("restart");
    expect(controlled).toEqual(["stop", "start", "restart"]);
  });

  it("asks about the agents before stopping or restarting, not before starting, and does nothing when the person cancels", async () => {
    const { list, controlled, stopsAsked } = setUp([{ ok: true, workspace: "personal" }], undefined, () => false);
    await list.setUpHere("Lou Local");
    await list.control("stop");
    await list.control("restart");
    await list.control("start");
    expect(stopsAsked).toEqual(["stop", "restart"]);
    expect(controlled).toEqual(["start"]);
  });
});

describe("ServerList.remove", () => {
  it("asks about the agents before removing the server on this computer, and keeps it when the person cancels", async () => {
    let answer = false;
    const { list, store, controlled, stopsAsked } = setUp(
      [{ ok: true, workspace: "personal" }],
      undefined,
      () => answer,
    );
    await list.setUpHere("Lou Local");
    const id = list.localServer()?.id ?? "";
    await list.remove(id);
    expect(stopsAsked).toEqual(["remove"]);
    expect(controlled).toEqual([]);
    expect(store.get(id)).toBeDefined();
    answer = true;
    await list.remove(id);
    expect(controlled).toEqual(["stop"]);
    expect(store.get(id)).toBeUndefined();
  });
});

describe("ServerList.setUpHere", () => {
  it("adds the server on this computer and makes its owner through its window's own session, showing no window itself", async () => {
    const { list, store, shown, ownerAsked, windowFetches } = setUp([{ ok: true, workspace: "personal" }]);
    const done = await list.setUpHere("Lou Local");
    const server = store.byOrigin(ORIGIN);
    expect(done).toEqual({ ok: true, serverId: server?.id, workspace: "personal" });
    expect(server?.name).toBe(LOCAL_NAME);
    expect(list.localServer()?.id).toBe(server?.id);
    expect(ownerAsked).toEqual([{ fetch: windowFetches.get(server?.id ?? ""), name: "Lou Local" }]);
    // What it speaks was asked before anything is shown, so that its window takes its frame from it.
    expect(shown).toEqual([]);
    expect(server).toMatchObject({ handoff: 1, version: "9.9.9" });
  });

  it("says which workspace it made with the owner, and none when it signed in to an install set up before", async () => {
    const { list } = setUp([
      { ok: true, workspace: "personal" },
      { ok: true, workspace: null },
    ]);
    expect(await list.setUpHere("Lou Local")).toMatchObject({ workspace: "personal" });
    expect(await list.setUpHere("Lou Local")).toMatchObject({ workspace: null });
  });

  it("keeps the id it is given for a window made for it, but never one another server has", async () => {
    const { list, store } = setUp([{ ok: true, workspace: "personal" }]);
    const elsewhere = store.add("https://q.example", "Work", { handoff: 1, inset: 1 });
    const done = await list.setUpHere("Lou Local", elsewhere.id);
    expect(done).toMatchObject({ ok: true });
    expect(done.ok && done.serverId).not.toBe(elsewhere.id);
    expect(store.get(elsewhere.id)?.origin).toBe("https://q.example");
  });

  it("says why when it could not, without opening a window", async () => {
    const refused = setUp([{ ok: false, error: "The server on this computer answered: name is required." }]);
    expect(await refused.list.setUpHere("")).toEqual({
      ok: false,
      error: "The server on this computer answered: name is required.",
    });
    expect(refused.shown).toEqual([]);

    const unstartable = setUp([], "This build of the app has no Quadit server to run.");
    expect(await unstartable.list.setUpHere("Lou")).toEqual({
      ok: false,
      error: "This build of the app has no Quadit server to run.",
    });
    expect(unstartable.store.list()).toEqual([]);
    expect(unstartable.ownerAsked).toEqual([]);
  });
});
