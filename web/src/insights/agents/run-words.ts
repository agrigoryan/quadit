// What a run says in words: what started it, why a queued one waits, and
// why one did not start or failed with what to do about it. Read by a run's
// line (run-row.tsx), the desktop app's summary, and the comment box's line
// that says what addressing an agent would do (detail/run-outlook.tsx).

import { isKey, joinPhrases, t, tMaybe } from "@/lib/i18n";
import { ago, exact } from "@/lib/time";
import type { Member } from "@/types/core";
import type { ComputerSeen, Run, RunState, WaitsFor } from "@/types/runs";
import { baseWords } from "@/insights/agents/worktree-words";

/** What a run's line shows as its state: the run's own, or, for one done whose agent asked a question since, that it waits for an answer. */
export type ShownState = RunState | "awaiting";

/** The word for a run's state. */
export const stateWord = (shown: ShownState) => t(`agents.run.${shown}`);

/** A program by its title ("Claude Code"); "its program" when none is known. */
export const programName = (program: string | undefined) =>
  program ? tMaybe(`run.program.${program}`, program) : t("agents.run.itsProgram");

/** What started a run, naming who: "Ann commented", "An agent mentioned it", "Ann asked again". */
export function runTitle(run: Run, askedBy: Member | undefined): string {
  if (run.continues_run) return t("agents.run.cause.goesOn");
  if (run.retry_of) return t("agents.run.cause.retry", { who: askedBy?.name ?? t("agents.run.someone") });
  const key = `agents.run.cause.${run.cause_type ?? ""}`;
  if (!isKey(key)) return t("agents.run.cause.other");
  const who = run.by_agent ? t("agents.run.anAgent") : (askedBy?.name ?? t("agents.run.someone"));
  return t(key, { who });
}

/** Whom and what a sentence about a run names. */
export interface RunAbout {
  /** The person it is for, null when that is the reader. */
  person: string | null;
  /** Its agent, as "@handle". */
  agent: string;
  /** Its agent's program, by its title. */
  program: string;
  /** Its task's project, by its key. */
  project: string;
  /** Read inside the desktop app, which sets this computer up itself: no command is told then. */
  inApp?: boolean;
  /** blocked, not_merged: the base branch the blocker's work is to be merged into, as its worktree says. */
  base?: string;
}

/** A computer that is offline, and when it was last seen when it ever was: "Studio (last seen 2h)". */
const seenWords = (computer: ComputerSeen, now: number) =>
  computer.seen_at
    ? t("agents.waits.lastSeen", { computer: computer.name, time: ago(computer.seen_at, now) })
    : computer.name;

/** Why a queued run waits, as a sentence, naming what `about` gives. */
export function waitsWords(waits: WaitsFor, about: RunAbout, now: number): string {
  const computer = waits.computer || t("agents.run.theComputer");
  const { person, agent, program, project } = about;
  switch (waits.reason) {
    case "":
      return t("agents.waits.next", { computer });
    case "no_computer":
    case "no_folder":
      return person === null
        ? t(`agents.waits.${waits.reason}.${about.inApp ? "mineInApp" : "mine"}`, { project })
        : t(`agents.waits.${waits.reason}`, { person });
    case "offline": {
      const offline: readonly ComputerSeen[] = waits.offline?.length ? waits.offline : [{ name: computer }];
      if (offline.length > 1)
        return t("agents.waits.offlineMany", { computers: joinPhrases(offline.map((c) => seenWords(c, now))) });
      const [one = { name: computer }] = offline;
      return one.seen_at
        ? t("agents.waits.offlineSeen", { computer: one.name, time: ago(one.seen_at, now) })
        : t("agents.waits.offline", { computer: one.name });
    }
    case "blocked":
      if (!waits.task) return t("agents.waits.blocked.hidden");
      return waits.cause === "not_merged"
        ? t("agents.waits.blocked.not_merged", { key: waits.task, computer, base: baseWords(about.base) })
        : t("agents.waits.blocked.open", { key: waits.task });
    case "account_held":
      return t("agents.waits.account_held", { computer, program, time: exact(waits.until ?? 0) });
    default: {
      // A reason a newer server gives that this app has no words for says nothing.
      const key = `agents.waits.${String(waits.reason)}`;
      return isKey(key) ? t(key, { computer, program, agent }) : "";
    }
  }
}

/**
 * Why a run did not start or failed, and what to do about it ("" when
 * there is nothing to do); null for a reason this app has no words for.
 */
export function reasonWords(run: Run, agent: Member | undefined): { why: string; todo: string } | null {
  const why = `agents.run.reason.${run.reason}`;
  if (!run.reason || !isKey(why)) return null;
  // A limit whose time is not known (an older row, a program that did not say) has words without one.
  const untimed = (run.reason === "usage_limit" || run.reason === "run_cap") && !run.resets_at;
  const todo = `agents.run.todo.${run.reason}${untimed ? "Unknown" : ""}`;
  const words = {
    agent: agent ? `@${agent.handle}` : t("common.agent"),
    computer: run.machine_name || t("agents.run.theComputer"),
    program: programName(run.program || agent?.program),
    time: run.resets_at ? exact(run.resets_at) : "",
    n: run.attempt,
  };
  return { why: t(why, words), todo: isKey(todo) ? t(todo, words) : "" };
}
