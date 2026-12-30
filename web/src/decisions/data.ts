// What the decision views read from the store: a task's decisions, the
// files on each question and option, the comments of each option, and
// what the signed-in person may do.

import { useEffect, useMemo, useRef, useState } from "react";
import { useCan } from "@/data/access";
import { isImage } from "@/data/files";
import { useMe, useMember, useRows } from "@/data/selectors";
import { isChat, useThreadTaskOrChat } from "@/data/threads";
import type { Message, Decision, DecisionOption, FileRow, Member } from "@/types/core";

const byRank = (a: { rank: string }, b: { rank: string }) => (a.rank < b.rank ? -1 : a.rank > b.rank ? 1 : 0);

/** Whether a question is settled: answered with a pick, or no longer needed. One sent back still waits on its asker. */
const settled = (d: Decision) => d.state === "picked" || d.state === "not_needed";

/** A task's (or a chat's) decisions, by its thread: those not settled (open, or sent back) first, each group in the order asked. */
export function useTaskDecisions(threadId: string): Decision[] {
  const decisions = useRows("decisions");
  return useMemo(
    () =>
      decisions
        .filter((d) => d.thread_id === threadId)
        .sort((a, b) => Number(settled(a)) - Number(settled(b)) || byRank(a, b)),
    [decisions, threadId],
  );
}

export const optionsOf = (decision: Decision): DecisionOption[] => decision.options ?? [];

/** What a file shows of a change: how it was, or how it is now. */
export type FileRole = "before" | "after";

/** A file on an option, with what its attachment says: who put it there, and its part in a before/after pair. */
export interface OptionFile extends FileRow {
  attachmentId: string;
  role?: FileRole;
  attachedBy: string;
  attachedAt: number;
  /** On the "after" picture of a pair: the "before" it is shown against. */
  before?: OptionFile;
}

/** Each option's files, in order, by option id. */
export type OptionFiles = Record<string, OptionFile[]>;

export function useOptionFiles(decision: Decision): OptionFiles {
  const attachments = useRows("attachments");
  const options = decision.options;
  return useMemo(() => {
    const out: OptionFiles = {};
    const ids = new Set((options ?? []).map((o) => o.id));
    const rows = attachments.filter((a) => !!a.option_id && ids.has(a.option_id) && a.file).sort(byRank);
    for (const a of rows) {
      const role = a.role === "before" || a.role === "after" ? a.role : undefined;
      (out[a.option_id ?? ""] ??= []).push({
        ...(a.file as FileRow),
        attachmentId: a.id,
        role,
        attachedBy: a.created_by,
        attachedAt: a.created_at,
      });
    }
    return out;
  }, [attachments, options]);
}

/** The files on the question itself, in order. */
export function useQuestionFiles(decision: Decision): OptionFile[] {
  const attachments = useRows("attachments");
  const id = decision.id;
  return useMemo(
    () =>
      attachments
        .filter((a) => a.decision_id === id && !a.option_id && !a.message_id && a.file)
        .sort(byRank)
        .map((a) => ({
          ...(a.file as FileRow),
          attachmentId: a.id,
          attachedBy: a.created_by,
          attachedAt: a.created_at,
        })),
    [attachments, id],
  );
}

/**
 * Joins an option's "before" and "after" pictures into pairs, first with
 * first: each pair becomes one entry (the "after", carrying its "before")
 * where the earlier of the two stood. Anything unmatched stays as it is.
 */
export function pairUp(files: OptionFile[]): OptionFile[] {
  const befores = files.filter((f) => f.role === "before" && isImage(f));
  const afters = files.filter((f) => f.role === "after" && isImage(f));
  const pairs = Math.min(befores.length, afters.length);
  if (pairs === 0) return files;
  const out: OptionFile[] = [];
  const placed = new Set<number>();
  for (const f of files) {
    const at = f.role === "before" ? befores.indexOf(f) : f.role === "after" ? afters.indexOf(f) : -1;
    if (at < 0 || at >= pairs) out.push(f);
    else if (!placed.has(at)) {
      placed.add(at);
      out.push({ ...(afters[at] as OptionFile), before: befores[at] });
    }
  }
  return out;
}

/** Pictures this small are sprite art: scale them up with hard pixel edges. */
export const isSmallArt = (width: number | undefined, height: number | undefined) =>
  !!width && !!height && Math.max(width, height) <= 256;

/** The shape every card of one decision gives its media (width over height), from the first file there is. */
export function mediaAspect(files: FileRow[]): number {
  const first = files.find((f) => f.width && f.height);
  if (!first?.width || !first.height) return 4 / 3;
  return Math.min(16 / 9, Math.max(3 / 4, first.width / first.height));
}

/** What a decision's comments are on: one of its options, or the decision as a whole. */
export type DecisionAnchor = { option: string } | { decision: string };

/** The comments on one option, or on a decision as a whole (on none of its options), oldest first. */
export function useThread(on: DecisionAnchor): Message[] {
  const comments = useRows("messages");
  const option = "option" in on ? on.option : "";
  const decision = "decision" in on ? on.decision : "";
  return useMemo(
    () =>
      comments
        .filter((c) => (option ? c.option_id === option : !!decision && c.decision_id === decision && !c.option_id))
        .sort((a, b) => a.created_at - b.created_at),
    [comments, option, decision],
  );
}

/**
 * The thread of an open question that has something in it, to be shown
 * without asking: the option commented on last, and whether the question
 * as a whole was. Once settled it is history, and folded.
 */
export function useOpenThreads(decision: Decision): { option: string | null; question: boolean } {
  const comments = useRows("messages");
  return useMemo(() => {
    if (decision.state !== "open") return { option: null, question: false };
    const said = comments.filter((c) => c.decision_id === decision.id);
    const lastOnOption = said
      .filter((c) => c.option_id)
      .reduce<Message | undefined>((last, c) => (last && last.created_at > c.created_at ? last : c), undefined);
    return { option: lastOnOption?.option_id ?? null, question: said.some((c) => !c.option_id) };
  }, [comments, decision.id, decision.state]);
}

/**
 * Who answers what is asked back about a question, as the server decides
 * it (hearsAnswer): whoever asked it, or, for an agent's question in a
 * chat, the agent that answers there now.
 */
export function useAnswerer(decision: Decision): Member | undefined {
  const owner = useThreadTaskOrChat(decision.thread_id);
  const asker = useMember(decision.created_by);
  const chatAgent = useMember(owner && isChat(owner) ? owner.row.agent_id : undefined);
  return asker?.kind === "agent" && chatAgent ? chatAgent : asker;
}

/** What the signed-in person may do with a decision. */
export interface Viewer {
  isAsker: boolean;
  /** The question is open and was asked of me: it is my move. */
  mine: boolean;
  canAnswer: boolean;
  /** The question is open and I asked it: I may still reword it. */
  canEdit: boolean;
  canDelete: boolean;
  /** I asked, an answer is in, and I may say it does not settle the question. */
  canReopen: boolean;
  /** I may comment on it: the task is not in the trash and I may change it. */
  canComment: boolean;
  /**
   * I may say it is no longer needed: it is open or sent back, and I asked
   * it, was asked it, or run the workspace (the server's rule for
   * decision.close).
   */
  canClose: boolean;
}

export function useViewer(decision: Decision): Viewer {
  const me = useMe();
  const can = useCan();
  const task = useThreadTaskOrChat(decision.thread_id);
  // Every answer, edit and comment is a change to the task: none on a task in the trash, none by a read-only member.
  const write = !!task && can.editTask(task.row);
  const open = decision.state === "open";
  const isAsker = decision.created_by === me.user_id;
  // An agent answers only what was asked of it; a person may answer anything they did not ask, except an
  // approval for a change asked of someone else, which is theirs to give (the server's mayAnswer).
  const askedOther = !!decision.asked_id && decision.asked_id !== me.user_id;
  const forChange = decision.kind === "approval" && !!decision.action;
  const barred = (me.kind === "agent" || forChange) && askedOther;
  const unsettled = open || decision.state === "sent_back";
  const mayClose = isAsker || decision.asked_id === me.user_id || can.administer;
  return {
    isAsker,
    mine: open && decision.asked_id === me.user_id,
    canAnswer: write && open && !isAsker && !barred,
    canEdit: write && open && isAsker,
    canDelete: write && open && can.editMadeBy(decision.created_by, task?.row.project_id),
    canReopen: write && !open && isAsker,
    canComment: write,
    canClose: write && unsettled && mayClose,
  };
}

/** Where a question stands for a person: waiting on them, waiting on someone else, or settled. */
export type DecisionStanding = "yours" | "others" | "settled";

/**
 * Where a question stands for `meId`. An open one waits on whom it was
 * asked of; one sent back waits on whoever asked it (to ask again or carry
 * on), never on the one who sent it back; one picked or no longer needed
 * is settled.
 */
export function standingOf(
  decision: Pick<Decision, "state" | "asked_id" | "created_by">,
  meId: string,
): DecisionStanding {
  if (decision.state === "open") return decision.asked_id === meId ? "yours" : "others";
  if (decision.state === "sent_back") return decision.created_by === meId ? "yours" : "others";
  return "settled";
}

/** How someone is named in a sentence: a person by name, an agent by handle. */
export function nameOf(member: Member | undefined, fallback: string): string {
  if (!member) return fallback;
  return member.kind === "agent" ? `@${member.handle}` : member.name;
}

export function useMemberName(userId: string | undefined, fallback: string): string {
  return nameOf(useMember(userId), fallback);
}

/**
 * Gives the focus back to whatever had it when an overlay opened, once the
 * overlay is gone. Call it in the overlay's own component.
 */
export function useReturnFocus() {
  // Read while rendering: by the time effects run, the overlay has taken the focus.
  const [opener] = useState(() => (document.activeElement instanceof HTMLElement ? document.activeElement : null));
  const leaving = useRef(0);
  useEffect(() => {
    // Mounted again at once (as React does in development): it has not left.
    clearTimeout(leaving.current);
    return () => {
      leaving.current = window.setTimeout(() => {
        if (opener?.isConnected) opener.focus();
      }, 0);
    };
  }, [opener]);
}
