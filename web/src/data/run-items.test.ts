// @vitest-environment jsdom
// A run's transcript (data/run-items.ts): an ended run's read once, page by
// page, going on from each page's last item; an open run's followed through
// its stream, items replaced by ordinal unless older, opened again after a
// break from the rev it had, with longer waits after breaks in a row; a run
// that ends while its stream is away read to its end; a server without the
// read showing nothing, and one that loses it saying so; a page it cannot
// go on from read again; access ended or changed; and the entry going with
// the last thing that shows it.

import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { noteReachable, onUnauthorized } from "@/data/api";
import { onTranscriptGrew, retryTranscript, type TranscriptWant, useTranscript } from "@/data/run-items";
import { clearStore, loadBootstrap } from "@/data/store";
import type { Member, User, Workspace } from "@/types/core";
import { fakeTranscripts, page } from "@/test/fake-transcript";
import type { TranscriptItem } from "@/types/transcript";

const BASE = "/api/v1/w/acme/runs/r1/items";

const item = (ordinal: number, over: Partial<TranscriptItem> = {}): TranscriptItem => ({
  ordinal,
  rev: ordinal,
  kind: "text",
  state: "ok",
  body: `words ${ordinal}`,
  ...over,
});

function show(want: TranscriptWant) {
  return renderHook(({ w }: { w: TranscriptWant }) => useTranscript("r1", w), { initialProps: { w: want } });
}

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [],
    members: [],
    tasks: [],
  });
});

afterEach(async () => {
  cleanup();
  // Lets the entries of the hooks just unmounted go.
  await new Promise((r) => setTimeout(r, 0));
  vi.unstubAllGlobals();
});

describe("useTranscript", () => {
  it("reads nothing until asked, then an ended run's whole transcript, page after page", async () => {
    const { read, requests } = fakeTranscripts();
    read(`${BASE}?after=0`, page([item(1), item(2)], { more: true, ended: true }));
    read(`${BASE}?after=2`, page([item(3)], { rev: 3, usage: { input_tokens: 10 } }));
    const hook = show("none");
    expect(hook.result.current.state).toBe("idle");
    expect(requests).toEqual([]);

    hook.rerender({ w: "once" });
    await waitFor(() => expect(hook.result.current.ended).toBe(true));
    expect(hook.result.current).toMatchObject({ state: "ready", rev: 3, usage: { input_tokens: 10 } });
    expect(hook.result.current.items.map((i) => i.ordinal)).toEqual([1, 2, 3]);

    // Read once: asked again, it is not read again.
    hook.rerender({ w: "none" });
    hook.rerender({ w: "once" });
    expect(requests).toHaveLength(2);
  });

  it("shows nothing, and no error, when the server has no such read", async () => {
    fakeTranscripts().read(`${BASE}?after=0`, 404);
    const hook = show("once");
    await waitFor(() => expect(hook.result.current.state).toBe("none"));
    expect(hook.result.current.error).toBe("");
  });

  it("says why a read failed, and reads again when asked", async () => {
    const { read } = fakeTranscripts();
    read(`${BASE}?after=0`, 500);
    const hook = show("once");
    await waitFor(() => expect(hook.result.current.state).toBe("failed"));
    expect(hook.result.current.error).toBe("nope");

    read(`${BASE}?after=0`, page([item(1)]));
    act(() => retryTranscript("r1"));
    await waitFor(() => expect(hook.result.current.state).toBe("ready"));
    expect(hook.result.current.items).toHaveLength(1);
  });

  it("follows an open run's stream: new items join, an item sent again replaces its own, and the end closes it", async () => {
    const { streams } = fakeTranscripts();
    const grown = vi.fn();
    const off = onTranscriptGrew(grown);
    const hook = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    expect(streams[0]?.url).toBe(`${BASE}/stream?after=0`);

    act(() =>
      streams[0]?.send(
        "items",
        page([item(1), item(2, { kind: "tool", state: "running", title: "go test" })], {
          ended: false,
        }),
      ),
    );
    await waitFor(() => expect(hook.result.current.items).toHaveLength(2));
    expect(hook.result.current).toMatchObject({ state: "ready", ended: false });

    act(() => streams[0]?.send("items", page([item(2, { kind: "tool", state: "ok", rev: 3 })], { ended: false })));
    await waitFor(() => expect(hook.result.current.items[1]?.state).toBe("ok"));
    expect(hook.result.current.rev).toBe(3);
    expect(grown).toHaveBeenCalledTimes(2);

    act(() => streams[0]?.send("end"));
    await waitFor(() => expect(hook.result.current.ended).toBe(true));
    expect(streams[0]?.aborted).toBe(true);
    off();
  });

  it("opens the stream again after a break, from the rev it had", async () => {
    const { streams } = fakeTranscripts();
    const hook = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    act(() => streams[0]?.send("items", page([item(1), item(2)], { ended: false })));
    await waitFor(() => expect(hook.result.current.rev).toBe(2));

    act(() => streams[0]?.end());
    await waitFor(() => expect(streams).toHaveLength(2), { timeout: 3000 });
    expect(streams[1]?.url).toBe(`${BASE}/stream?after=2`);
    expect(hook.result.current.items).toHaveLength(2);
  });

  it("follows nothing, quietly, when the server has no stream", async () => {
    const { read } = fakeTranscripts();
    read(`${BASE}/stream?after=0`, 404);
    read(`${BASE}?after=0`, 404);
    const hook = show("live");
    await waitFor(() => expect(hook.result.current.state).toBe("none"));
  });

  it("closes the stream once nothing shows the run, and starts afresh after", async () => {
    const { streams } = fakeTranscripts();
    const first = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    act(() => streams[0]?.send("items", page([item(1)], { ended: false })));
    await waitFor(() => expect(first.result.current.items).toHaveLength(1));

    // A second reader shares the entry and its stream.
    const second = show("live");
    expect(second.result.current.items).toHaveLength(1);
    second.unmount();
    await new Promise((r) => setTimeout(r, 0));
    expect(streams[0]?.aborted).toBe(false);

    first.unmount();
    await waitFor(() => expect(streams[0]?.aborted).toBe(true));
    const again = show("none");
    expect(again.result.current.items).toEqual([]);
  });

  it("goes on from each page's last item while there is more, whatever the head says", async () => {
    const { read, requests } = fakeTranscripts();
    const twenty = (from: number) => Array.from({ length: 20 }, (_, i) => item(from + i));
    read(`${BASE}?after=0`, page(twenty(1), { rev: 60, more: true }));
    read(`${BASE}?after=20`, page(twenty(21), { rev: 60, more: true }));
    read(`${BASE}?after=40`, page(twenty(41), { rev: 60 }));
    const hook = show("once");
    await waitFor(() => expect(hook.result.current.ended).toBe(true));
    expect(requests).toEqual([`${BASE}?after=0`, `${BASE}?after=20`, `${BASE}?after=40`]);
    expect(hook.result.current.items).toHaveLength(60);
    expect(hook.result.current.rev).toBe(60);
  });

  it("calls a read failed that says there is more and brings nothing, after trying again", async () => {
    const { read, requests } = fakeTranscripts();
    read(`${BASE}?after=0`, page([], { rev: 9, more: true }));
    const hook = show("once");
    await waitFor(
      () => {
        noteReachable();
        expect(hook.result.current.state).toBe("failed");
      },
      { timeout: 3000 },
    );
    expect(hook.result.current.error).toBe("the server's answer could not be followed");
    expect(requests).toEqual([`${BASE}?after=0`, `${BASE}?after=0`, `${BASE}?after=0`]);
  });

  it("keeps the newer copy of an item when an older one comes after it", async () => {
    const { streams } = fakeTranscripts();
    const hook = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    act(() => streams[0]?.send("items", page([item(1, { rev: 5, state: "failed" })], { ended: false })));
    await waitFor(() => expect(hook.result.current.items[0]?.state).toBe("failed"));
    act(() => streams[0]?.send("items", page([item(1, { rev: 3, state: "running" })], { rev: 6, ended: false })));
    await waitFor(() => expect(hook.result.current.rev).toBe(6));
    expect(hook.result.current.items[0]).toMatchObject({ rev: 5, state: "failed" });
  });

  it("draws the pages a stream brings together once", async () => {
    const { streams } = fakeTranscripts();
    let draws = 0;
    const hook = renderHook(() => {
      draws++;
      return useTranscript("r1", "live");
    });
    await waitFor(() => expect(streams).toHaveLength(1));
    const before = draws;
    act(() => {
      streams[0]?.send("items", page([item(1)], { ended: false }));
      streams[0]?.send("items", page([item(2)], { ended: false }));
      streams[0]?.send("items", page([item(3)], { ended: false }));
    });
    await waitFor(() => expect(hook.result.current.items).toHaveLength(3));
    expect(draws - before).toBe(1);
  });

  it("reads a run that ended while its stream was away to its end, from where the stream left off", async () => {
    const { read, streams, requests } = fakeTranscripts();
    read(`${BASE}?after=2`, page([item(3)], { ended: true }));
    const hook = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    act(() => streams[0]?.send("items", page([item(1), item(2)], { ended: false })));
    await waitFor(() => expect(hook.result.current.rev).toBe(2));
    act(() => streams[0]?.end());
    // The run ends meanwhile: its block asks for it once.
    hook.rerender({ w: "once" });
    await waitFor(() => expect(hook.result.current.ended).toBe(true));
    expect(hook.result.current.items.map((i) => i.ordinal)).toEqual([1, 2, 3]);
    expect(requests).toContain(`${BASE}?after=2`);
    expect(streams).toHaveLength(1);
  });

  it("keeps what the stream brought just before the read of the run's end, drawn or not", async () => {
    // No frame comes before the read does.
    vi.stubGlobal("requestAnimationFrame", () => 1);
    vi.stubGlobal("cancelAnimationFrame", () => {});
    const { read, streams } = fakeTranscripts();
    read(`${BASE}?after=2`, page([], { rev: 2 }));
    const hook = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    act(() => streams[0]?.send("items", page([item(1), item(2)], { ended: false })));
    await new Promise((r) => setTimeout(r, 20));
    hook.rerender({ w: "once" });
    await waitFor(() => expect(hook.result.current.ended).toBe(true));
    expect(hook.result.current.items.map((i) => i.ordinal)).toEqual([1, 2]);
  });

  it("closes the stream when the run is no longer wanted live (its claim was lost)", async () => {
    const { streams } = fakeTranscripts();
    const hook = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    hook.rerender({ w: "none" });
    await waitFor(() => expect(streams[0]?.aborted).toBe(true));
  });

  it("waits longer after each stream that opens and drops at once", async () => {
    const { streams } = fakeTranscripts();
    show("live");
    for (let n = 1; n <= 3; n++) {
      await waitFor(() => expect(streams).toHaveLength(n));
      act(() => streams[n - 1]?.end());
      // The server is said to be back: the wait ends early, whatever its length.
      await waitFor(() => {
        noteReachable();
        expect(streams).toHaveLength(n + 1);
      });
    }
    // Three breaks in a row: the next wait is four seconds at least, not a second.
    act(() => streams[3]?.end());
    await new Promise((r) => setTimeout(r, 1200));
    expect(streams).toHaveLength(4);
  });

  it("goes on after a proxy's error on the stream, once the server answers again", async () => {
    const { read, streams } = fakeTranscripts();
    read(`${BASE}/stream?after=0`, 502);
    read(`${BASE}?after=0`, page([item(1)], { ended: false }));
    const hook = show("live");
    await waitFor(
      () => {
        noteReachable();
        expect(streams.filter((s) => s.url === `${BASE}/stream?after=1`)).toHaveLength(1);
      },
      { timeout: 3000 },
    );
    expect(hook.result.current).toMatchObject({ state: "ready", rev: 1 });
  });

  it("says a transcript it had read is lost when the server no longer finds it", async () => {
    const { read } = fakeTranscripts();
    read(`${BASE}?after=0`, page([item(1)], { more: true }));
    read(`${BASE}?after=1`, 404);
    const hook = show("once");
    await waitFor(() => expect(hook.result.current.state).toBe("failed"));
    expect(hook.result.current.error).toBe("nope");
    expect(hook.result.current.items).toHaveLength(1);
  });

  it("sends a refused stream's person to sign in the way every read does", async () => {
    const unauthorized = vi.fn();
    onUnauthorized(unauthorized);
    const { read } = fakeTranscripts();
    read(`${BASE}/stream?after=0`, 401);
    read(`${BASE}?after=0`, 401);
    const hook = show("live");
    await waitFor(() => expect(hook.result.current.state).toBe("failed"));
    expect(unauthorized).toHaveBeenCalled();
    onUnauthorized(() => {});
  });

  it("opens the stream again from the last good page after one it cannot read", async () => {
    const { streams } = fakeTranscripts();
    const hook = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    act(() => streams[0]?.send("items", page([item(1), item(2)], { ended: false })));
    await waitFor(() => expect(hook.result.current.rev).toBe(2));
    act(() => streams[0]?.write("event: items\ndata: {not a page\n\n"));
    await waitFor(() => {
      noteReachable();
      expect(streams).toHaveLength(2);
    });
    expect(streams[0]?.aborted).toBe(true);
    expect(streams[1]?.url).toBe(`${BASE}/stream?after=2`);
  });

  it("shows nothing more and does not come back once access ended", async () => {
    const { streams } = fakeTranscripts();
    const hook = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    act(() => streams[0]?.send("items", page([item(1)], { ended: false })));
    await waitFor(() => expect(hook.result.current.items).toHaveLength(1));
    act(() => streams[0]?.send("gone", {}));
    await waitFor(() => expect(hook.result.current.state).toBe("none"));
    expect(hook.result.current.items).toEqual([]);
    noteReachable();
    await new Promise((r) => setTimeout(r, 50));
    expect(streams).toHaveLength(1);
  });

  it("reads again from the start when what the person may read changed", async () => {
    const { streams } = fakeTranscripts();
    const hook = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    act(() => streams[0]?.send("items", page([item(1), item(2)], { ended: false })));
    await waitFor(() => expect(hook.result.current.rev).toBe(2));
    act(() => streams[0]?.send("reset", {}));
    await waitFor(() => expect(streams).toHaveLength(2));
    expect(streams[1]?.url).toBe(`${BASE}/stream?after=0`);
    expect(hook.result.current.items).toEqual([]);
  });
});
