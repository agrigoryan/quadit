// A run's work and its reply, by the parts it goes on in (detail/run-parts.ts):
// what each part shows of its transcript, and which says the reply, so that
// words stay where they were said and none are said twice. The run's block on
// a task's page and its turn in a chat both read it from here.

import { type RefObject, useEffect, useMemo, useState } from "react";
import { type TranscriptWant, useTranscript } from "@/data/run-items";
import type { RunPart } from "@/detail/run-parts";
import { splitAt } from "@/detail/transcript/parts";
import { useTranscriptShows } from "@/detail/transcript/shows";
import { brokeOffAt, type Entry, entriesOf } from "@/detail/transcript/stretches";
import { brokeOff } from "@/insights/agents/run-state";
import type { Message } from "@/types/core";
import { isOpenRun, type Run } from "@/types/runs";

/** How the reader has the work of each run: kept for the whole timeline, since a run may be several items of it. */
export interface Folds {
  /** The runs seen at work: their words stay where they were said, and their end folds nothing under the reader's eye. */
  watched: ReadonlySet<string>;
  /** What the reader chose, by run: open or folded. */
  chosen: Readonly<Record<string, boolean>>;
  choose: (runId: string, open: boolean) => void;
}

export function useFolds(runs: readonly Run[]): Folds {
  const [watched, setWatched] = useState<ReadonlySet<string>>(new Set());
  const [chosen, setChosen] = useState<Readonly<Record<string, boolean>>>({});
  const begun = runs.filter((run) => isOpenRun(run) && !watched.has(run.id));
  if (begun.length > 0) setWatched(new Set([...watched, ...begun.map((run) => run.id)]));
  return { watched, chosen, choose: (runId, open) => setChosen((now) => ({ ...now, [runId]: open })) };
}

/** True once the element has been on screen: an ended run's transcript is read when it is scrolled to. */
export function useSeen(ref: RefObject<HTMLElement | null>, wanted: boolean): boolean {
  const [seen, setSeen] = useState(false);
  useEffect(() => {
    const element = ref.current;
    if (!wanted || seen || !element || typeof IntersectionObserver === "undefined") return;
    const watch = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) setSeen(true);
    });
    watch.observe(element);
    return () => watch.disconnect();
  }, [ref, wanted, seen]);
  return seen;
}

/** Bytes past which a run's final message was cut for its reply (the server keeps 64 KiB of it). */
const REPLY_MOST = 64 * 1024;

/** The agent's words among a run's entries. */
type Words = Extract<Entry, { kind: "text" }>;

/** The last words of a run, its transcript's last text, for a run that ended with no reply. */
export const lastWords = (entries: readonly Entry[]) =>
  entries.findLast((entry): entry is Words => entry.kind === "text");

/**
 * The entries whose words the reply says, left out of the work so that they
 * are not said twice: the transcript's last words, when they are the reply's
 * once trimmed, or the reply is their start because it was cut, or (`whole`
 * false: the end of the transcript is still on its way) they are the
 * reply's start; or, in a run that answered more than once as it heard
 * messages, each of its answers, which the server joins into one reply with
 * a blank line between. None when the reply says something else.
 */
export function saidByReply(entries: readonly Entry[], reply: string, whole = true): ReadonlySet<Entry> {
  const last = lastWords(entries);
  const words = last?.item.body?.trim();
  if (!last || !words) return new Set();
  let left = reply.trim();
  if (
    left === words ||
    (!whole && left.startsWith(words)) ||
    (left && words.startsWith(left) && new TextEncoder().encode(words).length > REPLY_MOST)
  )
    return new Set([last]);
  const answers = new Set<Entry>();
  for (const entry of entries.toReversed()) {
    const answer = entry.kind === "text" ? entry.item.body?.trim() : "";
    if (!answer) continue;
    if (left === answer) return answers.add(entry);
    if (!left.endsWith(`\n\n${answer}`)) continue;
    answers.add(entry);
    left = left.slice(0, -answer.length).trimEnd();
  }
  return new Set();
}

/**
 * Where a watched run's reply is while the end of its transcript is still on
 * its way: what is left of it (`rest`) after the answers it joins that stand
 * above, whole; and the words that have begun to say that rest, if any.
 */
function soFar(entries: readonly Entry[], reply: string): { answer?: Entry; rest: string } {
  let rest = reply;
  const last = lastWords(entries);
  for (const entry of entries) {
    if (entry.kind !== "text") continue;
    const words = entry.item.body?.trim();
    if (!words) continue;
    if (entry.item.state !== "running" && rest.startsWith(`${words}\n\n`)) rest = rest.slice(words.length).trim();
    else if (entry === last && rest.startsWith(words)) return { answer: entry, rest };
  }
  return { rest };
}

interface Parted {
  run: Run;
  /** The reply it made, whose words the transcript's last ones are not said twice beside. */
  reply: Message | undefined;
  /** The reply is on a question, whose card says all of it: none of it is said here. */
  onQuestion: boolean;
  more: readonly RunPart[];
  ends: number;
  /** The reader saw it at work. */
  watched: boolean;
  /** The reader has its work open. */
  expanded: boolean;
  /** With no reply, its last words are said after its work, as a reply is, not among it. */
  lastApart: boolean;
}

/** A run's work and what it came to, by its parts: each part reads its own of it. `seen`: it has been on screen. */
export function useRunWork(
  { run, reply, onQuestion, more, ends, watched, expanded, lastApart }: Parted,
  seen: boolean,
) {
  const shows = useTranscriptShows();
  const ended = !isOpenRun(run);
  const live = run.state === "claimed" || run.state === "running";
  // Followed while it works; an ended one is read when opened or scrolled to, for what it did and its last words:
  // those with no reply are said under a message, which may be read with its first line out of sight.
  const wanted = expanded || seen || (!reply && ends > 0);
  const want: TranscriptWant = live ? "live" : ended && wanted ? "once" : "none";
  const transcript = useTranscript(run.id, want);
  const whole = transcript.ended;
  // Known once all of it is read: until then, what failed may have been got past.
  const broke = whole && brokeOff(run);
  const parts = useMemo(() => {
    const times = more.slice(0, ends).map((part) => part.since);
    const ending = { ended: ended || whole, brokeOff: broke ? brokeOffAt(transcript.items) : undefined };
    return splitAt(transcript.items, times).map((items) => entriesOf(items, shows, ending));
  }, [transcript.items, more, ends, shows, ended, whole, broke]);

  const stands = watched && expanded && !onQuestion;
  const { drawn, words } = useMemo(() => {
    const all = parts.flat();
    const last = ended ? lastWords(all) : undefined;
    const partOf = (entry: Entry) => parts.findIndex((entries) => entries.includes(entry));
    const without = (gone: ReadonlySet<Entry>) => parts.map((entries) => entries.filter((entry) => !gone.has(entry)));
    if (!reply) {
      if (last && lastApart)
        return { drawn: without(new Set([last])), words: { part: partOf(last), body: last.item.body } };
      return { drawn: parts, words: { part: ends, body: ended && !last ? run.summary : undefined } };
    }
    const body = reply.body.trim();
    if (!ended) return { drawn: parts, words: { part: ends, body } };
    // What is said as the reply is not said twice.
    if (stands && !whole) {
      const { answer, rest } = soFar(all, body);
      return {
        drawn: without(new Set(answer && [answer])),
        words: { part: answer ? partOf(answer) : ends, body: rest },
      };
    }
    const said = saidByReply(all, body);
    const answer = last && said.has(last) ? last : undefined;
    const part = watched && answer ? partOf(answer) : ends;
    if (!stands || !answer || said.size === 1) return { drawn: without(said), words: { part, body } };
    // Watched, each answer stands where it was given, and the reply, which joins them, says only the last.
    return { drawn: without(new Set([answer])), words: { part, body: answer.item.body } };
  }, [parts, ended, whole, watched, stands, lastApart, reply, ends, run.summary]);
  /** Folding hides something: work, or that a reply of several answers was given in turns. */
  const folding = drawn.some((entries) => entries.length > 0) || (watched && parts.flat().length > 1);

  return { transcript, live, ended, drawn, words, folding };
}
