// What the decision log reads from the store: every decision joined to its
// task and project, the filters over them, and the standing preferences.
// Nothing here asks the server; the store is kept live by the feed.

import { useMemo } from "react";
import { t } from "@/lib/i18n";
import { useChatNames } from "@/data/chat-name";
import { useLookupEvenIfGone, useMe, useRows } from "@/data/selectors";
import { isChat, isTrashed, taskOrChatAmong, type TaskOrChat } from "@/data/threads";
import { type DecisionStanding, standingOf } from "@/decisions/data";
import type { Dict } from "@/data/store";
import type { Decision, DecisionOption, Outcome, Project } from "@/types/core";
import type { Preference } from "@/types/plan";

export interface Entry {
  decision: Decision;
  /** The task it is on, or the chat it was asked in: a chat's opens the chat, and says the chat, not a task's key. */
  task: TaskOrChat;
  project: Project | undefined;
  /** When it was answered, or asked if it is still open: what the log is ordered by. */
  at: number;
  /** Whether it waits on me, waits on someone else, or is settled. */
  standing: DecisionStanding;
  /** Everything the search box looks through, lower-cased. */
  text: string;
}

/** What the log shows: everything, or where questions stand for me. */
export type StateFilter = "all" | DecisionStanding;
export const STATES: StateFilter[] = ["all", "yours", "others", "settled"];
/** The groups of the log, in the order shown. */
export const STANDINGS: DecisionStanding[] = ["yours", "others", "settled"];

export interface Filters {
  q: string;
  state: StateFilter;
  /** A project id, a user id, or "" for any. */
  project: string;
  asked: string;
  by: string;
}

export const noFilters: Filters = { q: "", state: "all", project: "", asked: "", by: "" };

export const isFiltered = (f: Filters) => f.q.trim() !== "" || f.state !== "all" || !!f.project || !!f.asked || !!f.by;

/**
 * Every live decision on a task not in the trash (an archived one included:
 * the log is history): those waiting on me first, then those waiting on
 * others, then the settled; newest first in each.
 */
export function useEntries(): Entry[] {
  const decisions = useRows("decisions");
  const me = useMe().user_id;
  const tasks = useLookupEvenIfGone("tasks");
  const chats = useLookupEvenIfGone("chats");
  const chatName = useChatNames();
  // A task's project is named even when it is archived.
  const projects = useLookupEvenIfGone("projects");
  return useMemo(() => {
    const out: Entry[] = [];
    for (const decision of decisions) {
      const owner = taskOrChatAmong(tasks, chats, decision.thread_id);
      if (!owner || isTrashed(owner)) continue;
      const task = owner.row;
      const words = [
        decision.question,
        decision.details,
        decision.outcome_note,
        decision.unclear_note,
        decision.recommendation,
        task.key,
        isChat(owner) ? chatName(owner.row) : owner.row.title,
        ...(decision.options ?? []).flatMap((o) => [o.label, o.description]),
      ];
      out.push({
        decision,
        task: owner,
        project: projects[task.project_id ?? ""],
        at: decision.decided_at ?? decision.created_at,
        standing: standingOf(decision, me),
        text: words.filter(Boolean).join("\n").toLowerCase(),
      });
    }
    const order = (e: Entry) => STANDINGS.indexOf(e.standing);
    return out.sort((a, b) => order(a) - order(b) || b.at - a.at);
  }, [decisions, tasks, chats, chatName, projects, me]);
}

/**
 * Who answered a question: picked an option, or sent it back. Not whoever
 * closed one as no longer needed, which `decided_by` also names.
 */
export const answeredBy = (d: Decision): string | undefined =>
  d.state === "picked" || d.state === "sent_back" ? d.decided_by : undefined;

/** Whether an entry passes the filters; `skip` leaves one filter out (to count what it would show). */
export function matches(entry: Entry, f: Filters, skip?: keyof Filters): boolean {
  const d = entry.decision;
  if (skip !== "state" && f.state !== "all" && entry.standing !== f.state) return false;
  if (skip !== "project" && f.project && entry.task.row.project_id !== f.project) return false;
  if (skip !== "asked" && f.asked && d.asked_id !== f.asked) return false;
  if (skip !== "by" && f.by && answeredBy(d) !== f.by) return false;
  if (skip !== "q") {
    for (const word of f.q.toLowerCase().split(/\s+/)) {
      if (word && !entry.text.includes(word)) return false;
    }
  }
  return true;
}

/** How many entries each value of one field has, among those the other filters let through. */
export function countBy(entries: Entry[], f: Filters, field: "state" | "project" | "asked" | "by"): Dict<number> {
  const out: Dict<number> = {};
  const keyOf = (e: Entry) =>
    field === "state"
      ? e.standing
      : field === "project"
        ? e.task.row.project_id
        : field === "asked"
          ? e.decision.asked_id
          : answeredBy(e.decision);
  for (const entry of entries) {
    if (!matches(entry, f, field)) continue;
    const key = keyOf(entry);
    if (key) out[key] = (out[key] ?? 0) + 1;
    out.all = (out.all ?? 0) + 1;
  }
  return out;
}

export const optionsOf = (decision: Decision): DecisionOption[] => decision.options ?? [];

export function pickedOption(decision: Decision): DecisionOption | undefined {
  return optionsOf(decision).find((o) => o.id === decision.picked_option_id);
}

/** The outcome of an answered decision, also for rows written before outcomes were kept. */
export function outcomeOf(decision: Decision): Outcome {
  if (decision.outcome) return decision.outcome;
  const sentBack = decision.state === "sent_back";
  if (decision.kind === "approval") return sentBack ? "declined" : "approved";
  return sentBack ? "none" : "as_is";
}

/** The answer as a short phrase: the option picked, "Approved", "None of the options". */
function answerText(decision: Decision): string {
  const outcome = outcomeOf(decision);
  if (outcome === "approved" || outcome === "declined") return t(`decision.outcome.${outcome}`);
  return pickedOption(decision)?.label ?? t("prefs.prefill.none");
}

/** A rule to start a preference from: the question, its answer and the note, as one line. */
export function prefillRule(decision: Decision): string {
  const question = decision.question.trim();
  const answer = answerText(decision).replace(/[.\s]+$/, "");
  const note = decision.outcome_note?.trim();
  return note ? t("prefs.prefill.note", { question, answer, note }) : t("prefs.prefill", { question, answer });
}

export interface Preferences {
  active: Preference[];
  retired: Preference[];
  /** The live preference made from each decision, by decision id. */
  byDecision: Dict<Preference>;
}

/** Standing preferences, newest first; the retired ones apart. */
export function usePreferences(): Preferences {
  const rows = useRows("preferences");
  return useMemo(() => {
    const all = [...rows].sort((a, b) => b.created_at - a.created_at);
    const byDecision: Dict<Preference> = {};
    for (const p of all) if (p.decision_id && !p.retired_at) byDecision[p.decision_id] ??= p;
    return { active: all.filter((p) => !p.retired_at), retired: all.filter((p) => p.retired_at), byDecision };
  }, [rows]);
}
