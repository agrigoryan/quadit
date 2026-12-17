// A run's transcript: what its agent's program did, item by item, read from
// the server apart from the workspace's copy (items never ride in the feed,
// and the store never holds them). An open run's comes through its own
// stream from the first paint; an ended run's is read once, when a page asks
// for it. Each run read here has one entry, shared by everything on screen
// that shows the run, and dropped, its stream closed, once nothing shows it
// any longer: when the task's page closes.
//
// The read and the stream give the same thing: pages of the items made or
// changed after a rev, with the run's head rev, its usage and stage. While a
// page says `more`, the next is asked from the rev of its last item; a page
// without `more` brings everything up to the head. An item sent again
// replaces the one with its ordinal unless the one held is newer, so a
// stream that comes back after a break asks for what came after the rev it
// had and loses nothing.
//
// The stream is followed for as long as something on screen wants the run
// live (its block while it is claimed or running, the side box), on screen
// or not, and closed the moment nothing does; a run that ended meanwhile is
// then read to its end from where the stream left off.

import { useCallback, useEffect, useSyncExternalStore } from "react";
import { api, calledOff, NetworkError, whenReachable, workspacePath } from "@/data/api";
import { type EventStream, openServerEvents } from "@/data/event-stream";
import { isNotFound, readError, retryUnreachable } from "@/data/query";
import { useStore } from "@/data/store";
import { t } from "@/lib/i18n";
import type { RunUsage } from "@/types/runs";
import type { RunStage, TranscriptItem, TranscriptPage } from "@/types/transcript";

const STAGES: readonly string[] = ["preparing", "resuming", "starting", "working"] satisfies RunStage[];

/** A stage the page knows, or undefined: absent, "" or a word it does not know is not told, and the last told stays. */
const stageIn = (stage?: string) => (stage && STAGES.includes(stage) ? (stage as RunStage) : undefined);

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
  /** Where the next read starts: everything up to this rev is held. */
  rev: number;
  usage?: RunUsage;
  stage?: RunStage;
  /** The run has ended and everything it wrote has been read. */
  ended: boolean;
  /** Everything written up to the last head heard is held: no page of an earlier part is on its way. */
  caughtUp: boolean;
  /** Why the read failed, when it did. */
  error: string;
}

/**
 * What a page wants of a run's transcript: to follow it as it is written
 * (`live`, for an open run), to read it once (`once`, for an ended run
 * opened or scrolled to), or nothing yet (`none`).
 */
export type TranscriptWant = "live" | "once" | "none";

const EMPTY: Transcript = { state: "idle", items: [], rev: 0, ended: false, caughtUp: false, error: "" };

/** A stream open this long was a good one, whatever ended it: the next break starts waiting afresh. */
const STABLE_MS = 30_000;
/** Pages that say there is more and bring nothing, in a row, before the read is called failed. */
const STUCK_TRIES = 3;

interface Entry {
  slug: string;
  runId: string;
  shown: Transcript;
  byOrdinal: Map<number, TranscriptItem>;
  /** The server has given a page of this run: a 404 now is a loss, not a server without transcripts. */
  answered: boolean;
  /** Components showing it; at none it is dropped. */
  users: number;
  listeners: Set<() => void>;
  /** How many of those want it live, and how many read once. */
  live: number;
  once: number;
  stream?: EventStream;
  /** The read under way. */
  reading?: AbortController;
  /** The wait before the stream is opened again. */
  waiting?: AbortController;
  /** Wanted live while a read was under way: the stream opens when it ends. */
  followAfterRead?: boolean;
  /** Breaks of the stream in a row, for the wait before the next try. */
  attempt: number;
  /** Items a stream brought that are not drawn yet: drawn once a frame. */
  unseen: TranscriptItem[];
  frame?: () => void;
}

// Written only by the functions below: useTranscript's subscription makes and drops
// entries, and the reads and streams it starts fill them.
const entries = new Map<string, Entry>();
const grew = new Set<(runId: string, items: readonly TranscriptItem[]) => void>();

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
      answered: false,
      users: 0,
      listeners: new Set(),
      live: 0,
      once: 0,
      attempt: 0,
      unseen: [],
    };
    entries.set(key, entry);
  }
  return entry;
}

const alive = (entry: Entry) => entries.get(entryKey(entry.slug, entry.runId)) === entry;

/** Runs `draw` before the next frame, or soon where there are no frames. Returns its cancel. */
function nextFrame(draw: () => void): () => void {
  if (typeof requestAnimationFrame === "function") {
    const id = requestAnimationFrame(draw);
    return () => cancelAnimationFrame(id);
  }
  const id = setTimeout(draw, 16);
  return () => clearTimeout(id);
}

/** The items in order with `changed` put in: each replaces the one with its ordinal, or goes where its ordinal falls. */
function merged(items: readonly TranscriptItem[], changed: TranscriptItem[]): TranscriptItem[] {
  const out = [...items];
  for (const item of changed) {
    let lo = 0;
    let hi = out.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if ((out[mid] as TranscriptItem).ordinal < item.ordinal) lo = mid + 1;
      else hi = mid;
    }
    if (out[lo]?.ordinal === item.ordinal) out[lo] = item;
    else out.splice(lo, 0, item);
  }
  return out;
}

/** Draws what the stream brought since the last frame. */
function flush(entry: Entry) {
  entry.frame?.();
  entry.frame = undefined;
  if (entry.unseen.length === 0) return;
  const changed = entry.unseen;
  entry.unseen = [];
  entry.shown = { ...entry.shown, items: merged(entry.shown.items, changed) };
  for (const listener of [...entry.listeners]) listener();
  for (const listener of [...grew]) listener(entry.runId, changed);
}

function publish(entry: Entry, shown: Partial<Transcript>) {
  flush(entry);
  entry.shown = { ...entry.shown, ...shown };
  for (const listener of [...entry.listeners]) listener();
}

/** A page the transcript cannot go on from: not a page, or one that says there is more and brings nothing. */
class BadPage extends Error {}

/**
 * Takes in a page of the read or of the stream. Items of the stream are
 * drawn at the next frame, however many pages came before it; those of a
 * read at once.
 */
function take(entry: Entry, page: TranscriptPage, live: boolean) {
  if (!page || !Array.isArray(page.items) || typeof page.rev !== "number") throw new BadPage("not a page");
  const last = page.items[page.items.length - 1];
  if (page.more && !last) throw new BadPage("an empty page with more after it");
  entry.answered = true;
  const changed: TranscriptItem[] = [];
  for (const item of page.items) {
    const held = entry.byOrdinal.get(item.ordinal);
    // A copy older than the one held (a page read before a stream brought the newer one) changes nothing.
    if (held && held.rev > item.rev) continue;
    entry.byOrdinal.set(item.ordinal, item);
    changed.push(item);
  }
  const rev = Math.max(entry.shown.rev, page.more && last ? last.rev : page.rev);
  const shown: Partial<Transcript> = {
    state: "ready",
    rev,
    usage: page.usage ?? entry.shown.usage,
    stage: stageIn(page.stage) ?? entry.shown.stage,
    ended: entry.shown.ended || (page.ended && !page.more),
    caughtUp: !page.more,
    error: "",
  };
  if (live) {
    entry.unseen.push(...changed);
    entry.shown = { ...entry.shown, ...shown };
    entry.frame ??= nextFrame(() => {
      entry.frame = undefined;
      flush(entry);
    });
    if (changed.length === 0) for (const listener of [...entry.listeners]) listener();
  } else {
    publish(entry, { ...shown, items: changed.length ? merged(entry.shown.items, changed) : entry.shown.items });
  }
}

/**
 * Reads what the run wrote after what is held, page after page, until a
 * page without more. A server that cannot be reached is waited for: a few
 * times for a read once, for as long as it takes while the run is followed.
 */
async function readAll(entry: Entry) {
  if (entry.reading || !alive(entry)) return;
  const reading = new AbortController();
  entry.reading = reading;
  const current = () => entry.reading === reading && !reading.signal.aborted && alive(entry);
  if (entry.shown.state !== "ready") publish(entry, { state: "loading", error: "" });
  try {
    for (let failures = 0, stuck = 0; ;) {
      try {
        const page = await api.get<TranscriptPage>(itemsPath(entry, false), reading.signal);
        // Called off meanwhile (nothing shows the run, or a newer read began): what it brought is not this read's.
        if (!current()) return;
        take(entry, page, false);
        failures = 0;
        stuck = 0;
        if (!page.more) return;
      } catch (err) {
        if (calledOff(err, reading.signal) || !current()) return;
        if (err instanceof BadPage) {
          if (++stuck >= STUCK_TRIES) return publish(entry, { state: "failed", error: t("transcript.readStuck") });
        } else if (!(err instanceof NetworkError && entry.live > 0) && !retryUnreachable(failures, err)) {
          // A server without the read, or with no transcript for this run, has nothing to show: said by nothing.
          // One that had shown it and no longer does has lost it: said.
          return publish(
            entry,
            isNotFound(err) && !entry.answered ? { state: "none" } : { state: "failed", error: readError(err) },
          );
        }
        await whenReachable(failures++, reading.signal).catch(() => {});
        if (!current()) return;
      }
    }
  } finally {
    if (entry.reading === reading) {
      entry.reading = undefined;
      if (entry.followAfterRead) {
        entry.followAfterRead = false;
        follow(entry);
      }
    }
  }
}

/** Waits, longer after each break in a row, then follows the stream again: while it is still wanted live. */
function again(entry: Entry) {
  const { state, ended } = entry.shown;
  if (!alive(entry) || ended || entry.live === 0 || entry.stream || entry.waiting) return;
  if (state === "failed" || state === "none") return;
  const waiting = new AbortController();
  entry.waiting = waiting;
  whenReachable(entry.attempt++, waiting.signal).then(
    () => {
      if (entry.waiting !== waiting) return;
      entry.waiting = undefined;
      follow(entry);
    },
    () => {},
  );
}

/** Follows the run's stream from what is held until the run ends, opening it again after a break. */
function follow(entry: Entry) {
  if (entry.stream || entry.reading || entry.waiting || entry.shown.ended || entry.live === 0 || !alive(entry)) return;
  if (entry.shown.state !== "ready") publish(entry, { state: "loading", error: "" });
  let opened = 0;
  let useful = false;
  const stream = openServerEvents(itemsPath(entry, true), {
    onOpen() {
      opened = Date.now();
      if (entry.shown.state !== "ready") publish(entry, { state: "ready" });
    },
    onMessages(messages) {
      for (const { name, data } of messages) {
        if (entry.stream !== stream) return;
        if (name === "items") {
          try {
            take(entry, JSON.parse(data) as TranscriptPage, true);
            useful = true;
          } catch {
            // Not a page it can go on from: opened again from the last good one, so nothing is skipped.
            stream.close();
            entry.stream = undefined;
            return again(entry);
          }
        } else if (name === "end") {
          stream.close();
          entry.stream = undefined;
          return publish(entry, { ended: true });
        } else if (name === "gone") {
          // The person may no longer read the run: nothing more of it shows, and it is not asked for again.
          stream.close();
          entry.stream = undefined;
          entry.byOrdinal.clear();
          entry.unseen = [];
          return publish(entry, { ...EMPTY, state: "none" });
        } else if (name === "reset") {
          // What the person may read changed: read it again from the start.
          stream.close();
          entry.stream = undefined;
          entry.byOrdinal.clear();
          entry.unseen = [];
          entry.answered = false;
          publish(entry, { ...EMPTY, state: "loading" });
          return start(entry);
        }
        // "beat" and anything newer carry nothing to show.
      }
    },
    onClose(status) {
      if (entry.stream !== stream) return;
      entry.stream = undefined;
      if (!alive(entry) || entry.shown.ended) return;
      if (useful || (opened && Date.now() - opened >= STABLE_MS)) entry.attempt = 0;
      if (status === null) return again(entry);
      // Refused (signed out, no longer allowed, gone) or a proxy's error: the read says which, the way every read does.
      void readAll(entry).then(() => again(entry));
    },
  });
  entry.stream = stream;
}

/** Starts what the components showing the run want of it, if it is not under way. */
function start(entry: Entry) {
  const { state, ended } = entry.shown;
  if (ended || state === "none" || state === "failed") return;
  if (entry.live > 0) {
    if (entry.reading) entry.followAfterRead = true;
    else follow(entry);
  } else if (entry.once > 0 && !entry.stream && !entry.reading) void readAll(entry);
}

/** Nothing wants the run live any more: the stream closes, and a run that ended is read to its end. */
function unfollow(entry: Entry) {
  entry.stream?.close();
  entry.stream = undefined;
  entry.waiting?.abort();
  entry.waiting = undefined;
}

function drop(entry: Entry) {
  if (entry.users > 0 || !alive(entry)) return;
  entries.delete(entryKey(entry.slug, entry.runId));
  unfollow(entry);
  entry.reading?.abort();
  entry.frame?.();
}

/**
 * A run's transcript, read as `want` says. The entry lives while any
 * component shows the run and goes with the last one.
 */
export function useTranscript(runId: string, want: TranscriptWant): Transcript {
  const slug = useStore((s) => s.slug);
  const subscribe = useCallback(
    (listener: () => void) => {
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
    [slug, runId],
  );
  const shown = useSyncExternalStore(subscribe, () => entries.get(entryKey(slug, runId))?.shown ?? EMPTY);
  useEffect(() => {
    if (want === "none") return;
    const entry = entryFor(slug, runId);
    entry[want]++;
    start(entry);
    return () => {
      entry[want]--;
      if (entry.live === 0) unfollow(entry);
      // Asked once meanwhile: read from where the stream left off.
      if (alive(entry)) setTimeout(() => entry.users > 0 && start(entry), 0);
    };
  }, [slug, runId, want]);
  return shown;
}

/** Reads a transcript whose read failed again, as the components showing it want it now. */
export function retryTranscript(runId: string) {
  const entry = entries.get(entryKey(useStore.getState().slug, runId));
  if (!entry || entry.shown.state !== "failed") return;
  entry.attempt = 0;
  publish(entry, { state: "idle", error: "" });
  start(entry);
}

/** Hear when a followed run's stream brings items, with the items it brought (not when a read of an ended run does). */
export function onTranscriptGrew(listener: (runId: string, items: readonly TranscriptItem[]) => void): () => void {
  grew.add(listener);
  return () => grew.delete(listener);
}
