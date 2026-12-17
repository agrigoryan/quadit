// @vitest-environment jsdom
// A run's transcript (data/run-items.ts): an ended run's read once, page by
// page; an open run's followed through its stream, items replaced by
// ordinal, opened again after a break from the rev it had; a server without
// the read showing nothing; and the entry going with the last thing that
// shows it.

import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { onTranscriptGrew, retryTranscript, type TranscriptWant, useTranscript } from "@/data/run-items";
import { clearStore, loadBootstrap } from "@/data/store";
import type { Member, User, Workspace } from "@/types/core";
import type { TranscriptItem, TranscriptPage } from "@/types/transcript";

const BASE = "/api/v1/w/acme/runs/r1/items";

const item = (ordinal: number, over: Partial<TranscriptItem> = {}): TranscriptItem => ({
  ordinal,
  rev: ordinal,
  kind: "text",
  state: "ok",
  body: `words ${ordinal}`,
  ...over,
});

const page = (items: TranscriptItem[], over: Partial<TranscriptPage> = {}): TranscriptPage => ({
  items,
  rev: Math.max(0, ...items.map((i) => i.rev)),
  more: false,
  ended: true,
  ...over,
});

/** A stream the test writes to. */
interface Stream {
  url: string;
  write(text: string): void;
  end(): void;
  aborted: boolean;
}

/** A fetch that answers reads by URL and gives each stream request a body the test writes. */
function server(reads: Record<string, unknown>) {
  const streams: Stream[] = [];
  const requests: string[] = [];
  vi.stubGlobal("fetch", (url: string, init: RequestInit = {}) => {
    requests.push(url);
    if (url.includes("/stream")) {
      let controller: ReadableStreamDefaultController<Uint8Array> | undefined;
      const body = new ReadableStream<Uint8Array>({ start: (c) => void (controller = c) });
      const stream: Stream = {
        url,
        aborted: false,
        write: (text) => controller?.enqueue(new TextEncoder().encode(text)),
        end: () => controller?.close(),
      };
      init.signal?.addEventListener("abort", () => {
        stream.aborted = true;
        try {
          controller?.error(new DOMException("aborted", "AbortError"));
        } catch {
          // Already closed.
        }
      });
      streams.push(stream);
      const status = reads[url];
      if (typeof status === "number") return Promise.resolve(new Response(null, { status }));
      return Promise.resolve(new Response(body, { status: 200 }));
    }
    const answer = reads[url];
    if (answer === undefined) return Promise.reject(new TypeError("Failed to fetch"));
    if (typeof answer === "number")
      return Promise.resolve({ status: answer, text: () => Promise.resolve('{"error":{"message":"nope"}}') });
    return Promise.resolve({ status: 200, text: () => Promise.resolve(JSON.stringify(answer)) });
  });
  return { streams, requests };
}

const sse = (name: string, body?: unknown) =>
  `event: ${name}\ndata: ${body === undefined ? "" : JSON.stringify(body)}\n\n`;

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
    const { requests } = server({
      [`${BASE}?after=0`]: page([item(1), item(2)], { more: true, ended: true }),
      [`${BASE}?after=2`]: page([item(3)], { rev: 3, usage: { input_tokens: 10 } }),
    });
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
    server({ [`${BASE}?after=0`]: 404 });
    const hook = show("once");
    await waitFor(() => expect(hook.result.current.state).toBe("none"));
    expect(hook.result.current.error).toBe("");
  });

  it("says why a read failed, and reads again when asked", async () => {
    const answers: Record<string, unknown> = { [`${BASE}?after=0`]: 500 };
    server(answers);
    const hook = show("once");
    await waitFor(() => expect(hook.result.current.state).toBe("failed"));
    expect(hook.result.current.error).toBe("nope");

    answers[`${BASE}?after=0`] = page([item(1)]);
    act(() => retryTranscript("r1"));
    await waitFor(() => expect(hook.result.current.state).toBe("ready"));
    expect(hook.result.current.items).toHaveLength(1);
  });

  it("follows an open run's stream: new items join, an item sent again replaces its own, and the end closes it", async () => {
    const { streams } = server({});
    const grown = vi.fn();
    const off = onTranscriptGrew(grown);
    const hook = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    expect(streams[0]?.url).toBe(`${BASE}/stream?after=0`);

    act(() =>
      streams[0]?.write(
        sse(
          "items",
          page([item(1), item(2, { kind: "tool", state: "running", title: "go test" })], {
            ended: false,
            stage: "working",
          }),
        ),
      ),
    );
    await waitFor(() => expect(hook.result.current.items).toHaveLength(2));
    expect(hook.result.current).toMatchObject({ state: "ready", stage: "working", ended: false });

    act(() =>
      streams[0]?.write(sse("items", page([item(2, { kind: "tool", state: "ok", rev: 3 })], { ended: false }))),
    );
    await waitFor(() => expect(hook.result.current.items[1]?.state).toBe("ok"));
    expect(hook.result.current.rev).toBe(3);
    expect(grown).toHaveBeenCalledTimes(2);

    act(() => streams[0]?.write(sse("end")));
    await waitFor(() => expect(hook.result.current.ended).toBe(true));
    expect(streams[0]?.aborted).toBe(true);
    off();
  });

  it("opens the stream again after a break, from the rev it had", async () => {
    const { streams } = server({});
    const hook = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    act(() => streams[0]?.write(sse("items", page([item(1), item(2)], { ended: false }))));
    await waitFor(() => expect(hook.result.current.rev).toBe(2));

    act(() => streams[0]?.end());
    await waitFor(() => expect(streams).toHaveLength(2), { timeout: 3000 });
    expect(streams[1]?.url).toBe(`${BASE}/stream?after=2`);
    expect(hook.result.current.items).toHaveLength(2);
  });

  it("follows nothing, quietly, when the server has no stream", async () => {
    server({ [`${BASE}/stream?after=0`]: 404 });
    const hook = show("live");
    await waitFor(() => expect(hook.result.current.state).toBe("none"));
  });

  it("closes the stream once nothing shows the run, and starts afresh after", async () => {
    const { streams } = server({});
    const first = show("live");
    await waitFor(() => expect(streams).toHaveLength(1));
    act(() => streams[0]?.write(sse("items", page([item(1)], { ended: false }))));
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
});
