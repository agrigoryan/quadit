// What a run says in words: what started it, why a queued one waits, and
// why one did not start or failed with what to do about it. Read by a run's
// line (run-row.tsx), the desktop app's summary, and the comment box's line
// that says what addressing an agent would do (detail/run-outlook.tsx).

import { isKey, t, tMaybe } from "@/lib/i18n";
import { ago, exact } from "@/lib/time";
import type { Member } from "@/types/core";
import type { Run, RunState, WaitsFor } from "@/types/runs";

/** What a run's line shows as its state: the run's own, or, for one done whose agent asked a question since, that it waits for an answer. */
export type ShownState = RunState | "awaiting";

/** The word for a run's state. */
export const stateWord = (shown: ShownState) => t(`agents.run.${shown}`);

/** A program by its title ("Claude Code"); "its program" when none is known. */
export const programName = (program: string | undefined) =>
  program ? tMaybe(`run.program.${program}`, program) : t("agents.run.itsProgram");

/** What started a run, naming who: "Ann commented", "An agent mentioned it". */
export function runTitle(run: Run, askedBy: Member | undefined): string {
  if (run.continues_run) return t("agents.run.cause.goesOn");
  const key = `agents.run.cause.${run.cause_type ?? ""}`;
  if (!isKey(key)) return t("agents.run.cause.other");
  const who = run.by_agent ? t("agents.run.anAgent") : (askedBy?.name ?? t("agents.run.someone"));
  return t(key, { who });
}

/**
 * Why a queued run waits, as a sentence. `person` names whom it is for,
 * null when that is the reader; `program` is the agent's.
 */
export function waitsWords(waits: WaitsFor, person: string | null, program: string, now: number): string {
  const computer = waits.computer || t("agents.run.theComputer");
  switch (waits.reason) {
    case "":
      return t("agents.waits.next", { computer });
    case "no_computer":
    case "no_folder":
      return person === null ? t(`agents.waits.${waits.reason}.mine`) : t(`agents.waits.${waits.reason}`, { person });
    case "offline":
      return waits.seen_at
        ? t("agents.waits.offlineSeen", { computer, time: ago(waits.seen_at, now) })
        : t("agents.waits.offline", { computer });
    case "account_held":
      return t("agents.waits.account_held", { computer, program, time: exact(waits.until ?? 0) });
    default: {
      // A reason a newer server gives that this app has no words for says nothing.
      const key = `agents.waits.${String(waits.reason)}`;
      return isKey(key) ? t(key, { computer, program }) : "";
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
  const todo =
    run.reason === "usage_limit" && !run.resets_at
      ? "agents.run.todo.usage_limitUnknown"
      : `agents.run.todo.${run.reason}`;
  const words = {
    agent: agent ? `@${agent.handle}` : t("common.agent"),
    computer: run.machine_name || t("agents.run.theComputer"),
    program: programName(run.program || agent?.program),
    time: run.resets_at ? exact(run.resets_at) : "",
    n: run.attempt,
  };
  return { why: t(why, words), todo: isKey(todo) ? t(todo, words) : "" };
}
