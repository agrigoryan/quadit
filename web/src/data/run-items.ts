// A run's transcript: what its agent's program did, item by item, read from
// the server apart from the workspace's copy (items never ride in the feed,
// and the store never holds them). An open run's comes through its own
// stream from the first paint; an ended run's is read once, when a page asks
// for it. Each run read here has one entry, shared by everything on screen
// that shows the run, and dropped, its stream closed, once nothing shows it
// any longer: when the task's page closes.
//
// The read and the stream give the same thing: the items made or changed
// after a rev, the run's head rev, its usage and stage. An item sent again
// replaces the one with its ordinal, so a stream that comes back after a
// break asks for what came after the rev it had and loses nothing.

import { useEffect, useSyncExternalStore } from "react";
import { api, ApiError, calledOff, whenReachable, workspacePath } from "@/data/api";
import { type EventStream, openServerEvents } from "@/data/event-stream";
import { isNotFound, readError, retryUnreachable } from "@/data/query";
import { useStore } from "@/data/store";
import type { RunStage, RunUsage, TranscriptItem, TranscriptPage } from "@/types/transcript";

/**
 * Where a transcript is: not asked for yet (`idle`), on its way, read
 * (`ready`; a stream that follows the run stays ready), kept by no one
 * (`none`: the server has no transcript for the run, as before batch 2.1),
 * or a read that failed (`failed`, with `error`).
 */
export type TranscriptState = "idle" | "loading" | "ready" | "none" | "failed";

export interface Transcript {
  state: TranscriptState;
  /** The items by ordinal, which is the order they began in. */
  items: readonly TranscriptItem[];
  /** The rev of the newest write read. */
  rev: number;
  usage?: RunUsage;
  stage?: RunStage;
  /** The run has ended and everything it wrote has been read. */
  ended: boolean;
  /** Why the read failed, when it did. */
  error: string;
}

/**
 * What a page wants of a run's transcript: to follow it as it is written
 * (`live`, for an open run), to read it once (`once`, for an ended run
 * opened or scrolled to), or nothing yet (`none`). Wanting more never stops
 * what is under way: a stream that follows a run that ends reads to its end.
 */
export type TranscriptWant = "live" | "once" | "none";

const EMPTY: Transcript = { state: "idle", items: [], rev: 0, ended: false, error: "" };

interface Entry {
  slug: string;
  runId: string;
  shown: Transcript;
  byOrdinal: Map<number, TranscriptItem>;
  /** Components showing it; at none it is dropped. */
  users: number;
  listeners: Set<() => void>;
  /** The strongest want asked so far, for retry(). */
  want: TranscriptWant;
  stream?: EventStream;
  /** Ends the read, or the wait before opening the stream again, under way. */
  pending?: AbortController;
  /** Tries in a row that could not reach the server. */
  attempt: number;
}

// Written only by the functions below: useTranscript's subscription makes and drops
// entries, and the reads and streams it starts fill them.
const entries = new Map<string, Entry>();
const grew = new Set<() => void>();

const entryKey = (slug: string, runId: string) => `${slug}/${runId}`;
const itemsPath = (entry: Entry, stream: boolean) =>
  workspacePath(
    entry.slug,
    `/runs/${encodeURIComponent(entry.runId)}/items${stream ? "/stream" : ""}?after=${entry.shown.rev}`,
  );

function entryFor(slug: string, runId: string): Entry {
  const key = entryKey(slug, runId);
  let entry = entries.get(key);
  if (!entry) {
    entry = {
      slug,
      runId,
      shown: EMPTY,
      byOrdinal: new Map(),
      users: 0,
      listeners: new Set(),
      want: "none",
      attempt: 0,
    };
    entries.set(key, entry);
  }
  return entry;
}

const alive = (entry: Entry) => entries.get(entryKey(entry.slug, entry.runId)) === entry;

function publish(entry: Entry, shown: Partial<Transcript>) {
  entry.shown = { ...entry.shown, ...shown };
  for (const listener of [...entry.listeners]) listener();
}

/** Takes in a page of the read or of the stream. */
function take(entry: Entry, page: TranscriptPage, live: boolean) {
  for (const item of page.items) entry.byOrdinal.set(item.ordinal, item);
  const items = page.items.length
    ? [...entry.byOrdinal.values()].sort((a, b) => a.ordinal - b.ordinal)
    : entry.shown.items;
  publish(entry, {
    state: "ready",
    items,
    rev: Math.max(entry.shown.rev, page.rev),
    usage: page.usage ?? entry.shown.usage,
    stage: page.stage || entry.shown.stage,
    ended: entry.shown.ended || (page.ended && !page.more),
    error: "",
  });
  if (live && page.items.length) for (const listener of [...grew]) listener();
}

/** Reads what the run wrote after what is held, page after page. */
async function readAll(entry: Entry) {
  const pending = new AbortController();
  entry.pending = pending;
  if (entry.shown.state !== "ready") publish(entry, { state: "loading", error: "" });
  for (let failures = 0; ;) {
    try {
      const page = await api.get<TranscriptPage>(itemsPath(entry, false), pending.signal);
      failures = 0;
      take(entry, page, false);
      if (!page.more) break;
    } catch (err) {
      if (calledOff(err, pending.signal) || !alive(entry)) return;
      if (retryUnreachable(failures, err)) {
        await whenReachable(failures++, pending.signal).catch(() => {});
        if (pending.signal.aborted) return;
        continue;
      }
      // A server without the read, or with no transcript for this run, has nothing to show: said by nothing.
      publish(entry, isNotFound(err) ? { state: "none" } : { state: "failed", error: readError(err) });
      break;
    }
  }
  if (entry.pending === pending) entry.pending = undefined;
}

/** Follows the run's stream from what is held until the run ends, opening it again after a break. */
function follow(entry: Entry) {
  if (entry.stream || entry.shown.ended || !alive(entry)) return;
  entry.pending?.abort();
  entry.pending = undefined;
  if (entry.shown.state !== "ready") publish(entry, { state: "loading", error: "" });
  entry.stream = openServerEvents(itemsPath(entry, true), {
    onOpen() {
      entry.attempt = 0;
      if (entry.shown.state !== "ready") publish(entry, { state: "ready" });
    },
    onMessages(messages) {
      for (const { name, data } of messages) {
        if (name === "items") {
          try {
            take(entry, JSON.parse(data) as TranscriptPage, true);
          } catch {
            // Not a page: skip it.
          }
        } else if (name === "end") {
          publish(entry, { ended: true });
          entry.stream?.close();
          entry.stream = undefined;
          return;
        }
      }
    },
    onClose(status) {
      entry.stream = undefined;
      if (!alive(entry) || entry.shown.ended) return;
      if (status === 404) return publish(entry, { state: "none" });
      if (status !== null) return publish(entry, { state: "failed", error: readError(new ApiError(status, {})) });
      const waiting = new AbortController();
      entry.pending = waiting;
      whenReachable(entry.attempt++, waiting.signal).then(
        () => follow(entry),
        () => {},
      );
    },
  });
}

function ensure(entry: Entry, want: TranscriptWant) {
  if (want === "none") return;
  if (want === "live") entry.want = "live";
  else if (entry.want === "none") entry.want = "once";
  const { state, ended } = entry.shown;
  if (want === "live") follow(entry);
  else if (!entry.stream && !entry.pending && !ended && (state === "idle" || state === "loading")) void readAll(entry);
}

function drop(entry: Entry) {
  if (entry.users > 0 || !alive(entry)) return;
  entries.delete(entryKey(entry.slug, entry.runId));
  entry.stream?.close();
  entry.pending?.abort();
}

/**
 * A run's transcript, read as `want` says. The entry lives while any
 * component shows the run and goes with the last one.
 */
export function useTranscript(runId: string, want: TranscriptWant): Transcript {
  const slug = useStore((s) => s.slug);
  const shown = useSyncExternalStore(
    (listener) => {
      const entry = entryFor(slug, runId);
      entry.users++;
      entry.listeners.add(listener);
      return () => {
        entry.users--;
        entry.listeners.delete(listener);
        // Not at once: a component drawn again at once (a strict-mode check, a list put in a new order) keeps what was read.
        setTimeout(() => drop(entry), 0);
      };
    },
    () => entries.get(entryKey(slug, runId))?.shown ?? EMPTY,
  );
  useEffect(() => ensure(entryFor(slug, runId), want), [slug, runId, want]);
  return shown;
}

/** Reads a transcript whose read failed again, as it was wanted. */
export function retryTranscript(runId: string) {
  const entry = entries.get(entryKey(useStore.getState().slug, runId));
  if (!entry || entry.shown.state !== "failed") return;
  publish(entry, { state: "idle", error: "" });
  ensure(entry, entry.want);
}

/** Hear when a followed run's stream brings new items (not when a read of an ended run does). */
export function onTranscriptGrew(listener: () => void): () => void {
  grew.add(listener);
  return () => grew.delete(listener);
}
