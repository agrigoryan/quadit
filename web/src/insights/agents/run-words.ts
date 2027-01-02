// What a run says in words: what started it, why a queued one waits, and
// why one did not start or failed with what to do about it. Read by a run's
// line (run-row.tsx), the desktop app's summary, and the comment box's line
// that says what addressing an agent would do (detail/run-outlook.tsx).

import { isKey, t, tMaybe } from "@/lib/i18n";
import { exact } from "@/lib/time";
import type { Member } from "@/types/core";
import type { Run, WaitsFor } from "@/types/runs";
import type { ShownState } from "@/insights/agents/run-state";
import { baseWords } from "@/insights/agents/worktree-words";

/** The word for where a run is. */
export const stateWord = (shown: ShownState) => t(`run.state.${shown}`);

/** A program by its title ("Claude Code"); "its program" when none is known. */
export const programName = (program: string | undefined) =>
  program ? tMaybe(`run.program.${program}`, program) : t("agents.run.itsProgram");

/** What started a run, naming who: "Ann commented", "An agent mentioned it", "Ann asked again". */
export function runTitle(run: Run, askedBy: Member | undefined): string {
  if (run.review_id) return t("reviews.run");
  if (run.continues_run || run.restarts) return t("agents.run.cause.goesOn");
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
  /** blocked, not_merged: the base branch the blocker's work is to be merged into, as its worktree says. */
  base?: string;
}

/** Why a queued run waits, as a sentence, naming what `about` gives. */
export function waitsWords(waits: WaitsFor, about: RunAbout, _now: number): string {
  const { person, agent, program, project } = about;
  switch (waits.reason) {
    case "":
      return t("agents.waits.next");
    case "blocked": {
      if (!waits.task) return t("agents.waits.blocked.hidden");
      const cause = waits.cause && waits.cause !== "open" ? waits.cause : "open";
      return t(`agents.waits.blocked.${cause}`, { key: waits.task, base: baseWords(about.base) });
    }
    case "account_held":
      return t("agents.waits.account_held", { program, time: exact(waits.until ?? 0) });
    case "busy":
      return waits.busy
        ? t("agents.waits.busyCount", { running: String(waits.busy.running), parallel: String(waits.busy.parallel) })
        : t("agents.waits.busy");
    case "workspace_busy":
      return waits.busy
        ? t("agents.waits.workspace_busyCount", {
            running: String(waits.busy.running),
            parallel: String(waits.busy.parallel),
          })
        : t("agents.waits.workspace_busy");
    default: {
      // A reason a newer server gives that this app has no words for says nothing.
      const key = `agents.waits.${String(waits.reason)}`;
      return isKey(key)
        ? t(key, { program, agent, project: project || t("agents.waits.theProject"), person: person ?? "" })
        : "";
    }
  }
}

/**
 * Why a run did not start or failed, and what to do about it ("" when
 * there is nothing to do); null for a reason this app has no words for.
 */
export function reasonWords(run: Run, agent: Member | undefined): { why: string; todo: string } | null {
  // An agent with an API key of its own signs in nowhere: its key was refused.
  const reason = run.reason === "not_signed_in" && agent?.account_id ? "key_refused" : run.reason;
  const why = `agents.run.reason.${reason}`;
  if (!reason || !isKey(why)) return null;
  // A limit whose time is not known (an older row, a program that did not say) has words without one.
  const untimed = run.reason === "usage_limit" && !run.resets_at;
  const todo = `agents.run.todo.${reason}${untimed ? "Unknown" : ""}`;
  const words = {
    agent: agent ? `@${agent.handle}` : t("common.agent"),
    program: programName(run.program || agent?.program),
    time: run.resets_at ? exact(run.resets_at) : "",
  };
  return { why: t(why, words), todo: isKey(todo) ? t(todo, words) : "" };
}
