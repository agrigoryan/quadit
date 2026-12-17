// Runs' transcripts as the server gives them, for tests of what reads them
// (data/run-items.ts and what shows it): a `fetch` that answers a run's
// items read with what the test says, by the address asked, and gives each
// stream request a body the test writes to.
//
//   const server = fakeTranscripts();
//   server.read("/api/v1/w/acme/runs/r1/items?after=0", page([...]));
//   server.read("/api/v1/w/acme/runs/r2/items/stream?after=0", 404);
//   ...
//   server.streams[0]?.send("items", page([...]));

import { vi } from "vitest";
import type { TranscriptItem, TranscriptPage } from "@/types/transcript";

/** One stream request: what it asked for, a way to write to it, and whether the app gave it up. */
export interface FakeStream {
  url: string;
  /** Writes raw text to the stream. */
  write(text: string): void;
  /** Writes one message: its name and its data as JSON. */
  send(name: string, data?: unknown): void;
  /** Ends the stream as a dropped connection does. */
  end(): void;
  aborted: boolean;
}

/** A page of the read or of the stream, its head rev the newest of its items unless said. */
export const page = (items: TranscriptItem[], over: Partial<TranscriptPage> = {}): TranscriptPage => ({
  items,
  rev: Math.max(0, ...items.map((i) => i.rev)),
  more: false,
  ended: true,
  ...over,
});

export function fakeTranscripts() {
  const answers = new Map<string, unknown>();
  const streams: FakeStream[] = [];
  const requests: string[] = [];
  vi.stubGlobal("fetch", (url: string, init: RequestInit = {}) => {
    requests.push(url);
    const answer = answers.get(url);
    if (url.includes("/items/stream")) {
      if (typeof answer === "number") return Promise.resolve(new Response(null, { status: answer }));
      let controller: ReadableStreamDefaultController<Uint8Array> | undefined;
      const body = new ReadableStream<Uint8Array>({ start: (c) => void (controller = c) });
      const stream: FakeStream = {
        url,
        aborted: false,
        write: (text) => controller?.enqueue(new TextEncoder().encode(text)),
        send: (name, data) =>
          stream.write(`event: ${name}\ndata: ${data === undefined ? "" : JSON.stringify(data)}\n\n`),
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
      return Promise.resolve(new Response(body, { status: 200 }));
    }
    if (answer === undefined) return Promise.reject(new TypeError("Failed to fetch"));
    if (typeof answer === "number")
      return Promise.resolve({ status: answer, text: () => Promise.resolve('{"error":{"message":"nope"}}') });
    return Promise.resolve({ status: 200, text: () => Promise.resolve(JSON.stringify(answer)) });
  });
  return {
    streams,
    requests,
    /** Says what a read or a stream at this address answers: a page, or a status it is refused with. */
    read: (url: string, answer: TranscriptPage | number) => void answers.set(url, answer),
  };
}
