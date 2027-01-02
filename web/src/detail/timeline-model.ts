// Builds a task's timeline, the conversation on it: its raw events become
// short lines, its comments messages, its agents' runs blocks and its
// questions cards, each at the place it was asked, all in the feed's order.
// A run sits after what it was given when it started, its reply in its
// block, and goes on under what was said as it worked (detail/run-parts.ts);
// and a new session a person asked for is a divider where they asked it. Changes one actor makes within a
// minute share a line. Things taken away (a comment deleted, a file or link
// removed) are quiet lines, so the record has no holes. A long history is
// read newest first: it starts at the first event read.

import { t } from "@/lib/i18n";
import type { Dict } from "@/data/store";
import type { Attachment, Message, Decision, FeedEvent, Relation, TaskLink } from "@/types/core";
import { isOpenRun, type Run } from "@/types/runs";
import type { Handoff, HandoffOutcome } from "@/types/chats";
import { goingOn, knewOf, type RunGoesOnItem, type RunPart, saidMeanwhile } from "@/detail/run-parts";
import { type Known, knownRows, type StoredRows } from "@/detail/timeline-known";
import {
  answersPhrase,
  askedPhrase,
  changePhrases,
  commentDeletedPhrase,
  fileRemovedPhrase,
  type FilePlace,
  filesPhrase,
  linkPhrase,
  linkRemovedPhrase,
  pickedPhrase,
  relatedPhrase,
  relationPhrase,
  relationRemovedPhrase,
} from "@/detail/timeline-phrases";
import type { Changes } from "@/tasks/properties/property";

export interface LineItem {
  kind: "line";
  id: string;
  at: number;
  actorId: string;
  phrases: string[];
  /** Words the actor wrote: shown under the line. */
  note?: string;
  /** Something was taken away: drawn fainter than the rest. */
  quiet?: boolean;
}

interface Thread {
  comment: Message;
  replies: Message[];
}

interface CommentItem extends Thread {
  kind: "comment";
  id: string;
  at: number;
}

export interface RunBlockItem {
  kind: "run";
  id: string;
  at: number;
  run: Run;
  /** The agent's reply, which the run posted when it ended, with its thread. */
  reply?: Thread;
  /** Its reply is on a question it asked, which was asked back about: the question's card says it. */
  repliedOn?: { decision: Decision; comment: Message };
  /** The parts it goes on in, under what was said as it worked: each an item of its own there. */
  more: RunPart[];
  /** The part its reply is in, 0 for where it begins. */
  ends: number;
  /** The run began a new session of its agent's program: the one before it in the conversation had another. */
  newSession: boolean;
  /** The run is made with another provider than the one before it in the conversation: this one. */
  turnedTo?: string;
}

interface QuestionItem {
  kind: "question";
  id: string;
  at: number;
  decision: Decision;
}

/**
 * A person asked that an agent's session on a task start afresh from here
 * (session.fresh), or reset the context of a chat, for whichever agent
 * answers there (chat.reset: no agentId).
 */
export interface FreshItem {
  kind: "fresh";
  id: string;
  at: number;
  actorId: string;
  agentId?: string;
}

/** What a chat was told of a task it handed off (handoff.updated): one sentence, the task a link. */
export interface OutcomeItem {
  kind: "outcome";
  id: string;
  at: number;
  /** The handed-off task's id. */
  taskId: string;
  outcome: HandoffOutcome;
}

export type TimelineItem =
  LineItem | CommentItem | RunBlockItem | RunGoesOnItem | QuestionItem | FreshItem | OutcomeItem;

/** What a task's timeline is made from. */
export interface TimelineSources {
  /** The task's history, oldest first: its newest events, and those earlier ones read. */
  events: FeedEvent[];
  /**
   * Earlier events remain unread: the timeline starts at the first event
   * read, and what came before it (its comments, runs and questions too)
   * waits behind "Show earlier", so no stretch shows without its lines;
   * but for what reaches into what was read (a run still open or ended
   * since, a thread with a reply since, a question still waiting for its
   * answer), which shows at the start.
   */
  earlier?: boolean;
  /** The live comments, drawn as messages. */
  comments: Dict<Message>;
  /** Every row, to name what is gone. */
  stored: StoredRows;
  /** The task's runs. */
  runs: Run[];
  /** The task's live questions. */
  decisions: Decision[];
  /** The runs the reader saw at work: what they did stays under the messages it was drawn under. */
  watched?: ReadonlySet<string>;
}

const MERGE_WINDOW = 60_000;

interface Base {
  at: number;
  seq: number;
  actorId: string;
}

/** A thing drawn on its own, which no line joins across: a message, a run's block, a question's card. */
type Card =
  | { kind: "comment"; at: number; seq: number; thread: Thread }
  /** `tie` orders runs at one place (one comment asked two agents): by when each was made, then by id. */
  | { kind: "run"; at: number; seq: number; tie: string; item: RunBlockItem }
  | { kind: "question"; at: number; seq: number; decision: Decision }
  | { kind: "fresh"; at: number; seq: number; actorId: string; agentId?: string }
  | { kind: "outcome"; at: number; seq: number; taskId: string; outcome: HandoffOutcome };

type RunCard = Extract<Card, { kind: "run" }>;

/** A step on the way to an item: field changes and files are merged before they are put into words. */
type Atom =
  | (Base & { kind: "changes"; changes: Changes; data: FeedEvent["data"] })
  | (Base & { kind: "line"; phrases: string[]; note?: string; joins: boolean; quiet?: boolean })
  | (Base & { kind: "files"; place: FilePlace; names: string[] })
  | Card;

const isCard = (atom: Atom): atom is Card =>
  atom.kind === "comment" ||
  atom.kind === "run" ||
  atom.kind === "question" ||
  atom.kind === "fresh" ||
  atom.kind === "outcome";

const row = <T>(ev: FeedEvent) => ev.data.row as T | undefined;

/** Whether an event is a chat's context being reset: every agent's session there starts afresh after it. */
const resetsContext = (ev: FeedEvent) => ev.type === "chat.updated" && !!ev.data.changes?.context_from_seq;

/** Whose timeline it is: the task's (or the chat's) id, which its own events name, and its thread's, which its rows carry. */
export interface TimelineOwner {
  id: string;
  thread_id: string;
}

/** Where a file was put, if that is something the timeline says: on the task, a question or one of its options. */
function placeOf(a: Attachment, owner: TimelineOwner, known: Known): FilePlace | null {
  if (a.option_id) return { on: "option", id: a.option_id, name: known.options[a.option_id] ?? "" };
  if (a.decision_id) return { on: "decision", id: a.decision_id, name: known.questions[a.decision_id] ?? "" };
  // A comment's files are drawn with the comment.
  if (a.message_id) return null;
  return a.thread_id === owner.thread_id ? { on: "task", id: owner.id, name: "" } : null;
}

/** How long after a question is asked its asker's files still count as part of asking it. */
const WITH_THE_QUESTION_MS = 60_000;

/**
 * True for a file the asker put on a question or an option while asking. The
 * question's card shows those, so the timeline does not repeat them; a file
 * added later, or by someone else, is news and gets its line.
 */
function cameWithTheQuestion(ev: FeedEvent, place: FilePlace, known: Known): boolean {
  if (place.on === "task") return false;
  const asked = known.asked[place.id];
  return !!asked && asked.by === ev.actor_id && ev.at >= asked.at && ev.at - asked.at < WITH_THE_QUESTION_MS;
}

function atomsOf(
  ev: FeedEvent,
  owner: TimelineOwner,
  known: Known,
  withDecision: Set<string>,
  questions: Map<string, Decision>,
): Atom[] {
  const taskId = owner.id;
  const base: Base = { at: ev.at, seq: ev.seq, actorId: ev.actor_id };
  const line = (phrase: string | null, opts: { note?: string; joins?: boolean; quiet?: boolean } = {}): Atom[] =>
    phrase
      ? [
          {
            kind: "line",
            ...base,
            phrases: [phrase],
            note: opts.note || undefined,
            joins: opts.joins ?? false,
            quiet: opts.quiet,
          },
        ]
      : [];
  const files = (list: Attachment[]): Atom[] =>
    list.flatMap((a): Atom[] => {
      const place = placeOf(a, owner, known);
      if (!place || cameWithTheQuestion(ev, place, known)) return [];
      return [{ kind: "files", ...base, place, names: [a.file?.name ?? t("timeline.aFile")] }];
    });

  switch (ev.type) {
    case "task.created":
      return ev.entity_id === taskId ? line(t("timeline.created")) : [];
    case "task.updated":
    case "task.deleted": {
      if (ev.entity_id !== taskId || !ev.data.changes) return [];
      const changes = { ...ev.data.changes };
      // A question already says who it is asked of; do not say it twice.
      if (withDecision.has(ev.change_id)) {
        delete changes.waiting_on_id;
        delete changes.waiting_on_note;
      }
      return [{ kind: "changes", ...base, changes, data: ev.data }];
    }
    case "chat.updated":
      if (resetsContext(ev)) return [{ kind: "fresh", at: ev.at, seq: ev.seq, actorId: ev.actor_id }];
      return line(answersPhrase(ev.data.changes?.agent_id));
    case "task.related":
      // The relation's own event belongs to the task at the other end; this one is ours.
      return ev.entity_id === taskId
        ? line(relatedPhrase(ev.data), { joins: true, quiet: ev.data.removed === true })
        : [];
    case "decision.opened": {
      // A question still there is its card, at this place: the card says who asked, and shows its files.
      const live = questions.get(ev.entity_id);
      if (live) return [{ kind: "question", at: ev.at, seq: ev.seq, decision: live }];
      const d = row<Decision>(ev);
      // Files sent with the question come inside its event.
      return d ? [...line(askedPhrase(d)), ...files(ev.data.attachments ?? [])] : [];
    }
    case "decision.picked": {
      const d = row<Decision>(ev);
      return d ? line(pickedPhrase(d), { note: d.outcome_note }) : [];
    }
    case "decision.unclear": {
      const d = row<Decision>(ev);
      return d ? line(t("timeline.unclear", { question: d.question }), { note: d.unclear_note }) : [];
    }
    case "decision.deleted": {
      const question = known.questions[ev.entity_id];
      return line(question ? t("timeline.questionDeleted", { question }) : t("timeline.questionDeletedAny"), {
        quiet: true,
      });
    }
    case "attachment.created": {
      const a = row<Attachment>(ev);
      return a ? files([a]) : [];
    }
    case "attachment.deleted": {
      const a = known.attachments[ev.entity_id];
      // A file that went with its comment is not told apart from the comment.
      if (a?.message_id && known.comments[a.message_id]?.deleted_at) return [];
      return line(fileRemovedPhrase(a, a ? placeOf(a, owner, known) : null), { joins: true, quiet: true });
    }
    case "message.deleted":
      return line(commentDeletedPhrase(known.comments[ev.entity_id], ev.actor_id), { quiet: true });
    case "relation.created": {
      const r = row<Relation>(ev);
      return r ? line(relationPhrase(r, taskId), { joins: true }) : [];
    }
    case "relation.deleted":
      return line(relationRemovedPhrase(known.relations[ev.entity_id], taskId), { joins: true, quiet: true });
    case "link.created": {
      const l = row<TaskLink>(ev);
      return l ? line(linkPhrase(l), { joins: true }) : [];
    }
    case "link.deleted":
      return line(linkRemovedPhrase(known.links[ev.entity_id]), { joins: true, quiet: true });
    case "handoff.updated": {
      // Told only when it carries the facts: an outcome cleared silently says nothing.
      const outcome = ev.data.outcome as HandoffOutcome | undefined;
      const handoff = row<Handoff>(ev);
      return outcome?.outcome && handoff
        ? [{ kind: "outcome", at: ev.at, seq: ev.seq, taskId: handoff.task_id, outcome }]
        : [];
    }
    case "session.fresh":
      return ev.data.agent_id
        ? [{ kind: "fresh", at: ev.at, seq: ev.seq, actorId: ev.actor_id, agentId: ev.data.agent_id }]
        : [];
    default:
      return [];
  }
}

/** Later changes to a field replace earlier ones; a field put back as it was drops out. */
function mergeChanges(into: Changes, more: Changes): Changes {
  const out = { ...into };
  for (const [field, change] of Object.entries(more)) {
    const first = out[field];
    out[field] = first ? { from: first.from, to: change.to } : change;
    const merged = out[field];
    if (first && JSON.stringify(merged.from ?? null) === JSON.stringify(merged.to ?? null)) delete out[field];
  }
  return out;
}

/**
 * The task's own comments as threads: each top-level comment with its
 * replies, oldest first; not those on one of its questions (the question's
 * card shows them). `comments` holds live ones only.
 */
function threads(threadId: string, comments: Dict<Message>): Thread[] {
  const mine = Object.values(comments)
    .filter((c) => c.thread_id === threadId && !c.decision_id && !c.block_id)
    .sort((a, b) => a.created_at - b.created_at || (a.id < b.id ? -1 : 1));
  const live = new Set(mine.map((c) => c.id));
  const replies: Dict<Message[]> = {};
  const tops: Message[] = [];
  for (const c of mine) {
    // A reply whose parent was deleted stands on its own.
    if (c.parent_id && live.has(c.parent_id)) (replies[c.parent_id] ??= []).push(c);
    else tops.push(c);
  }
  return tops.map((comment) => ({ comment, replies: replies[comment.id] ?? [] }));
}

/**
 * What runs replied on the questions still there, by run. A question no
 * longer needed shows none of its options, so what was said on one of them
 * is not on its card: the run says it itself.
 */
function repliesOnQuestions(
  threadId: string,
  comments: Dict<Message>,
  questions: Map<string, Decision>,
): Map<string, { decision: Decision; comment: Message }> {
  const out = new Map<string, { decision: Decision; comment: Message }>();
  for (const comment of Object.values(comments)) {
    const decision = comment.decision_id ? questions.get(comment.decision_id) : undefined;
    if (comment.thread_id !== threadId || !comment.run_id || !decision) continue;
    if (!comment.option_id || decision.state !== "not_needed") out.set(comment.run_id, { decision, comment });
  }
  return out;
}

/** Folds runs together: field changes into one set, files put in the same place into one list. */
function fold(atoms: Atom[]): Atom[] {
  const out: Atom[] = [];
  for (const atom of atoms) {
    const prev = out[out.length - 1];
    if (!prev || isCard(prev) || isCard(atom)) {
      out.push(atom);
      continue;
    }
    const near = prev.actorId === atom.actorId && atom.at - prev.at < MERGE_WINDOW;
    if (near && atom.kind === "changes" && prev.kind === "changes") {
      out[out.length - 1] = {
        ...prev,
        changes: mergeChanges(prev.changes, atom.changes),
        data: { ...prev.data, ...atom.data },
      };
    } else if (
      near &&
      atom.kind === "files" &&
      prev.kind === "files" &&
      prev.place.on === atom.place.on &&
      prev.place.id === atom.place.id
    ) {
      out[out.length - 1] = { ...prev, names: [...prev.names, ...atom.names] };
    } else {
      out.push(atom);
    }
  }
  return out;
}

/** A place in the feed and its time: an event's, or a comment's that the history read does not reach. */
interface Point {
  at: number;
  seq: number;
}

/**
 * Where something without a place of its own goes: just after the last
 * known place at or before `at` (feed places are in the order of time).
 * `points` are the history's events and the comments it does not reach.
 */
function seqAt(points: Point[], at: number): number {
  let seq = 0;
  for (const point of points) if (point.at <= at && point.seq > seq) seq = point.seq;
  return seq;
}

/** The places, after `seq`, of the comments `author` wrote (the first of a thread, or a reply) that `counts` takes. */
function saidAfter(
  author: string | undefined,
  seq: number,
  atoms: Atom[],
  counts: (said: Message) => boolean,
): number[] {
  return atoms.flatMap((atom) =>
    atom.kind === "comment" &&
    atom.seq > seq &&
    [atom.thread.comment, ...atom.thread.replies].some((said) => said.author_id === author && counts(said))
      ? [atom.seq]
      : [],
  );
}

/**
 * The task's runs as blocks. A run sits just after what asked it: the
 * comment, the assignment or the answer whose feed position is its cause,
 * whether or not the history read reaches it (a comment past the first
 * events read keeps its place too). Started, it sits after all its person
 * had written by then: it was given that together. One with no cause (it goes on from
 * another), and a retry, which a person asked when they pressed Retry,
 * sit where they were made. A new session is told only between runs
 * whose programs took the prompt: a run not yet accepted has no session;
 * nor after a new session a person asked for, whose divider says so.
 */
function runCards(
  events: FeedEvent[],
  points: Point[],
  runs: Run[],
  replies: Map<string, Thread>,
  atoms: Atom[],
): RunCard[] {
  const made = new Map<string, number>();
  /** Where a new session was asked, by session. */
  const freshAt = new Map<string, number[]>();
  /** Where a chat's context was reset, for all its sessions. */
  const resets: number[] = [];
  for (const ev of events) {
    if (ev.type === "run.created") made.set(ev.entity_id, ev.seq);
    if (resetsContext(ev)) resets.push(ev.seq);
    if (ev.type === "session.fresh") freshAt.set(ev.entity_id, [...(freshAt.get(ev.entity_id) ?? []), ev.seq]);
  }
  const lastGeneration = new Map<string, number>();
  const lastProgram = new Map<string, string>();
  /** Where the last run accepted in each session was asked. */
  const lastSeq = new Map<string, number>();
  return [...runs]
    .sort((a, b) => a.requested_at - b.requested_at || a.id.localeCompare(b.id))
    .map((run): RunCard => {
      const accepted = !!run.accepted_at;
      // A retry sits where it was asked again, not by the request it asks again.
      const cause = (run.retry_of ? undefined : run.cause_seq) ?? made.get(run.id) ?? seqAt(points, run.requested_at);
      const startedAt = run.claimed_at ?? 0;
      const seq = Math.max(cause, ...saidAfter(run.asked_by, cause, atoms, (said) => said.created_at <= startedAt));
      const since = lastSeq.get(run.session_id) ?? 0;
      const asked =
        accepted && [...resets, ...(freshAt.get(run.session_id) ?? [])].some((at) => at > since && at < seq + 0.5);
      const before = accepted && !asked ? lastGeneration.get(run.session_id) : undefined;
      // Each provider has a session of its own in the conversation.
      const provider = accepted ? lastProgram.get(run.session_id) : undefined;
      const turned = !!provider && !!run.program && provider !== run.program;
      if (accepted) {
        if (run.program) lastProgram.set(run.session_id, run.program);
        lastGeneration.set(run.session_id, run.generation);
        lastSeq.set(run.session_id, seq);
      }
      const tie = `${String(made.get(run.id) ?? Number.MAX_SAFE_INTEGER).padStart(16, "0")}:${run.id}`;
      const item: RunBlockItem = {
        kind: "run",
        id: `run-${run.id}`,
        at: run.requested_at,
        run,
        reply: replies.get(run.id),
        more: [],
        ends: 0,
        newSession: !turned && before !== undefined && before !== run.generation,
        ...(turned && { turnedTo: run.program }),
      };
      // Half a place on: after its cause, before whatever came next.
      return { kind: "run", at: run.requested_at, seq: seq + 0.5, tie, item };
    });
}

/**
 * Puts each run after all of the one before it in its session, which may
 * reach further down than where that one sits: to the last message it knew
 * of, its reply under it; or, seen at work, to the last written meanwhile.
 */
function putAfterTheRunBefore(cards: RunCard[], atoms: Atom[], watched?: ReadonlySet<string>) {
  /** How far down the runs of each session reach so far. */
  const reached = new Map<string, number>();
  for (const card of cards) {
    const { run } = card.item;
    card.seq = Math.max(card.seq, reached.get(run.session_id) ?? 0);
    const goesUnder = watched?.has(run.id) ? saidMeanwhile : knewOf;
    const under = atoms.flatMap((atom) =>
      atom.kind === "comment" &&
      atom.seq > card.seq &&
      [atom.thread.comment, ...atom.thread.replies].some((said) => goesUnder(said, run))
        ? [atom.seq]
        : [],
    );
    if (under.length > 0) reached.set(run.session_id, Math.max(...under) + 0.5);
  }
}

/** Whether a comment was written at or after a place in the feed; one not yet placed (just written here) was. */
const writtenSince = (comment: Message, start: number) => {
  const seq = (comment as Message & { created_seq?: number }).created_seq;
  return seq === undefined || seq >= start;
};

/** Whether anything in a thread was written at or after `start`: its first comment, or any reply. */
const threadSince = (thread: Thread | undefined, start: number) =>
  !!thread && [thread.comment, ...thread.replies].some((comment) => writtenSince(comment, start));

/**
 * Whether something that began before the first event read still shows:
 * a run still open, or one whose result or reply came at or after it (a
 * long run that ended since); a thread with a reply since; a question
 * still asked. However long ago it began, it is part of what was read.
 */
function reachesInto(atom: Atom, start: number): boolean {
  switch (atom.kind) {
    case "run":
      return isOpenRun(atom.item.run) || atom.item.run.updated_seq >= start || threadSince(atom.item.reply, start);
    case "comment":
      return threadSince(atom.thread, start);
    case "question":
      return atom.decision.state === "open";
    default:
      return false;
  }
}

export function buildTimeline(owner: TimelineOwner, sources: TimelineSources): TimelineItem[] {
  const taskId = owner.id;
  const { events, comments, stored, runs, decisions, earlier, watched } = sources;
  const withDecision = new Set(events.filter((ev) => ev.type.startsWith("decision.")).map((ev) => ev.change_id));
  const known = knownRows(events, stored);
  const questions = new Map(decisions.map((d) => [d.id, d]));
  const commentSeq: Dict<number> = {};
  const atoms: Atom[] = [];
  const asked = new Set<string>();
  for (const ev of events) {
    if (ev.type === "message.created") commentSeq[ev.entity_id] = ev.seq;
    if (ev.type === "decision.opened") asked.add(ev.entity_id);
    atoms.push(...atomsOf(ev, owner, known, withDecision, questions));
  }
  const points: Point[] = events.map(({ at, seq }) => ({ at, seq }));
  for (const comment of Object.values(comments)) {
    const seq = (comment as Message & { created_seq?: number }).created_seq;
    if (comment?.thread_id === owner.thread_id && seq !== undefined && !(comment.id in commentSeq))
      points.push({ at: comment.created_at, seq });
  }
  // A question asked outside the history read still has its card, where it was asked.
  for (const decision of decisions)
    if (!asked.has(decision.id))
      atoms.push({
        kind: "question",
        at: decision.created_at,
        seq: seqAt(points, decision.created_at) + 0.5,
        decision,
      });

  // A run's reply goes with its run's block; a reply whose run is not known stands as a message.
  const runIds = new Set(runs.map((run) => run.id));
  const replies = new Map<string, Thread>();
  for (const thread of threads(owner.thread_id, comments)) {
    const runId = thread.comment.run_id;
    if (runId && runIds.has(runId) && !replies.has(runId)) {
      replies.set(runId, thread);
      continue;
    }
    // A comment just written has no place in the feed yet: it goes last, where it will stay.
    const stored = (thread.comment as Message & { created_seq?: number }).created_seq;
    const seq = commentSeq[thread.comment.id] ?? stored ?? Number.MAX_SAFE_INTEGER;
    atoms.push({ kind: "comment", at: thread.comment.created_at, seq, thread });
  }
  const cards = runCards(events, points, runs, replies, atoms);
  const onQuestions = repliesOnQuestions(owner.thread_id, comments, questions);
  for (const { item } of cards) item.repliedOn = onQuestions.get(item.run.id);
  putAfterTheRunBefore(cards, atoms, watched);
  atoms.push(...cards);
  const tieOf = (atom: Atom) => (atom.kind === "run" ? atom.tie : "");
  const start = earlier ? (events[0]?.seq ?? 0) : 0;
  const shown = start > 0 ? atoms.filter((atom) => atom.seq >= start || reachesInto(atom, start)) : atoms;
  shown.sort((a, b) => a.seq - b.seq || a.at - b.at || tieOf(a).localeCompare(tieOf(b)));

  const items: TimelineItem[] = [];
  /** Ids of the lines that later phrases may join. */
  const joinable = new Set<string>();
  for (const atom of fold(shown)) {
    if (atom.kind === "comment") {
      items.push({ kind: "comment", id: atom.thread.comment.id, at: atom.at, ...atom.thread });
      continue;
    }
    if (atom.kind === "run") {
      items.push(atom.item);
      continue;
    }
    if (atom.kind === "question") {
      items.push({ kind: "question", id: `question-${atom.decision.id}`, at: atom.at, decision: atom.decision });
      continue;
    }
    if (atom.kind === "fresh") {
      items.push({ kind: "fresh", id: `fresh-${atom.seq}`, at: atom.at, actorId: atom.actorId, agentId: atom.agentId });
      continue;
    }
    if (atom.kind === "outcome") {
      items.push({
        kind: "outcome",
        id: `outcome-${atom.seq}`,
        at: atom.at,
        taskId: atom.taskId,
        outcome: atom.outcome,
      });
      continue;
    }
    const phrases =
      atom.kind === "changes"
        ? changePhrases(atom.changes, atom.actorId, atom.data, taskId)
        : atom.kind === "files"
          ? [filesPhrase(atom.place, atom.names)]
          : atom.phrases;
    if (phrases.length === 0) continue;
    const joins = atom.kind !== "line" || atom.joins;
    const quiet = atom.kind === "line" && !!atom.quiet;
    const prev = items[items.length - 1];
    if (
      joins &&
      prev?.kind === "line" &&
      joinable.has(prev.id) &&
      prev.actorId === atom.actorId &&
      !!prev.quiet === quiet &&
      atom.at - prev.at < MERGE_WINDOW
    ) {
      prev.phrases.push(...phrases);
      continue;
    }
    // One event can give a line and the files that came with it.
    const id = atom.kind === "files" ? `ev-${atom.seq}-${atom.place.id}` : `ev-${atom.seq}`;
    if (joins) joinable.add(id);
    items.push({
      kind: "line",
      id,
      at: atom.at,
      actorId: atom.actorId,
      phrases: [...phrases],
      note: atom.kind === "line" ? atom.note : undefined,
      quiet: quiet || undefined,
    });
  }
  return goingOn(items, watched);
}

/** An earlier wording of a comment, and when it was replaced. */
export interface Earlier {
  body: string;
  until: number;
}

/** What each edited comment said before, oldest first, by comment id. */
export function commentHistory(events: FeedEvent[]): Dict<Earlier[]> {
  const out: Dict<Earlier[]> = {};
  for (const ev of events) {
    const body = ev.type === "message.updated" ? ev.data.changes?.body : undefined;
    if (body && typeof body.from === "string") (out[ev.entity_id] ??= []).push({ body: body.from, until: ev.at });
  }
  return out;
}
