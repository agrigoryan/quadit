// Reads server-sent events over fetch: the workspace's live stream
// (/events/stream) and a run's transcript (/runs/{id}/items/stream).
//
// The browser's own EventSource cannot tell a quiet stream from a dead one:
// a connection that dies without an error (a sleeping laptop, a proxy that
// lost its server) stays "open" for ever, and the server's heartbeats, being
// comments, are never shown to the page. Reading the bytes ourselves we see
// the heartbeats, and a stream silent for too long is closed and reported,
// as is one the server does not accept in time.
// We also see the status when the server refuses the stream (401, 403, 404)
// instead of a bare "error".
//
// This only reads one connection. Opening it again (from the last position
// applied) is the caller's business: data/sync.ts, data/run-items.ts.

import type { FeedEvent } from "@/types/core";

/** The server writes a heartbeat every 25 seconds. Two missed and a margin: the connection is dead. */
const QUIET_MS = 60_000;
/**
 * The server accepts a stream at once. A request it has not answered by now
 * went down a connection that is dead (a phone that slept, a tunnel that came
 * back without it), which the browser may take minutes to notice.
 */
const OPEN_MS = 15_000;

/** One message of a stream: its `event:` name ("" for none) and its `data:` lines joined. */
export interface ServerEvent {
  name: string;
  data: string;
}

export interface ServerEventHandlers {
  /** The server accepted the stream. */
  onOpen(): void;
  /** Messages, in order; those that arrive together are given together. Heartbeats are not messages. */
  onMessages(messages: ServerEvent[]): void;
  /**
   * The stream ended, went silent, or could not be opened. `status` is the
   * HTTP status when the server answered with a refusal, else null. Not
   * called after close().
   */
  onClose(status: number | null): void;
}

export interface EventStream {
  close(): void;
}

/** Opens one stream of server-sent events and reads it until it ends or is closed. */
export function openServerEvents(url: string, handlers: ServerEventHandlers): EventStream {
  const abort = new AbortController();
  let closed = false;
  let heard = Date.now();
  let watch: ReturnType<typeof setInterval> | undefined;
  const opening = setTimeout(() => end(null), OPEN_MS);

  const stop = () => {
    closed = true;
    clearTimeout(opening);
    clearInterval(watch);
    abort.abort();
  };
  const end = (status: number | null) => {
    if (closed) return;
    stop();
    handlers.onClose(status);
  };

  /** Handles the complete messages in `text`; returns what is left of an unfinished one. */
  const read = (text: string): string => {
    const messages: ServerEvent[] = [];
    let rest = text;
    for (let at = rest.indexOf("\n\n"); at >= 0; at = rest.indexOf("\n\n")) {
      const block = rest.slice(0, at);
      rest = rest.slice(at + 2);
      let name = "";
      let data = "";
      let said = false;
      for (const line of block.split("\n")) {
        if (line.startsWith("event:")) [name, said] = [line.slice(6).trim(), true];
        else if (line.startsWith("data:"))
          [data, said] = [(data ? `${data}\n` : "") + line.slice(5).replace(/^ /, ""), true];
        // "id:", "retry:" and comments (the heartbeat) carry nothing a reader needs.
      }
      if (said) messages.push({ name, data });
    }
    if (messages.length && !closed) handlers.onMessages(messages);
    return rest;
  };

  void (async () => {
    let res: Response;
    try {
      res = await fetch(url, {
        headers: { Accept: "text/event-stream" },
        credentials: "same-origin",
        cache: "no-store",
        signal: abort.signal,
      });
    } catch {
      return end(null);
    }
    clearTimeout(opening);
    // 204: the server will not stream to this session (one made to take a picture of a page).
    if (!res.ok || res.status === 204 || !res.body) return end(res.ok && res.status !== 204 ? null : res.status);
    if (closed) return;
    heard = Date.now();
    watch = setInterval(() => {
      if (Date.now() - heard > QUIET_MS) end(null);
    }, 10_000);
    handlers.onOpen();
    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let pending = "";
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done || closed) break;
        heard = Date.now();
        pending = read((pending + decoder.decode(value, { stream: true })).replace(/\r\n/g, "\n"));
      }
    } catch {
      // The connection dropped.
    }
    end(null);
  })();

  return {
    close() {
      if (!closed) stop();
    },
  };
}

export interface EventStreamHandlers {
  /** The server accepted the stream. */
  onOpen(): void;
  /** Feed events, in order. Those that arrive together are given together. */
  onEvents(events: FeedEvent[]): void;
  /** A named message: "reset" (start over) or "gone" (leave). */
  onSignal(name: string): void;
  /** As ServerEventHandlers.onClose. */
  onClose(status: number | null): void;
}

/**
 * Opens the workspace's live stream: its unnamed messages are feed events,
 * its named ones signals. What came before a signal is given before it, and
 * nothing is given once a handler has closed the stream.
 */
export function openEventStream(url: string, handlers: EventStreamHandlers): EventStream {
  let closed = false;
  const stream = openServerEvents(url, {
    onOpen: () => handlers.onOpen(),
    onClose: (status) => handlers.onClose(status),
    onMessages(messages) {
      const events: FeedEvent[] = [];
      for (const { name, data } of messages) {
        if (closed) return;
        if (name) {
          if (events.length) handlers.onEvents(events.splice(0));
          if (!closed) handlers.onSignal(name);
        } else if (data) {
          try {
            events.push(JSON.parse(data) as FeedEvent);
          } catch {
            // Not an event: skip it.
          }
        }
      }
      if (events.length && !closed) handlers.onEvents(events);
    },
  });
  return {
    close() {
      closed = true;
      stream.close();
    },
  };
}
