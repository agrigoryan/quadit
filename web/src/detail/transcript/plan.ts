// A run's plan as its runner writes it (a `plan` item, one a run): the
// program's to-do list, one entry a line in the program's order, `[ ]`
// pending, `[~]` in progress, `[x]` done; a line that is none of these (the
// runner's "… and 3 more" among them) is a plain line, shown as it is. Its
// title says how many are done of how many ("2 of 3 done"). Entries are
// plain text: never read as Markdown or HTML.

import type { TranscriptItem } from "@/types/transcript";

export type PlanMark = "pending" | "doing" | "done";

export type PlanLine = { mark: PlanMark; text: string } | { mark: null; text: string };

const MARKS: Record<string, PlanMark> = { " ": "pending", "~": "doing", x: "done" };

/** The plan's body, line by line; blank lines are left out. */
export function planLines(body: string | undefined): PlanLine[] {
  const out: PlanLine[] = [];
  for (const line of (body ?? "").split(/\r?\n/)) {
    if (line.trim() === "") continue;
    const m = /^\[([ ~x])\] (.*)$/.exec(line);
    const mark = m ? MARKS[m[1] ?? ""] : undefined;
    out.push(m && mark ? { mark, text: m[2] ?? "" } : { mark: null, text: line });
  }
  return out;
}

/** How many entries are done of how many, as the title tells it ("2 of 3 done"); null when it does not, or tells more done than there are. */
export function planCount(title: string | undefined): { done: number; total: number } | null {
  const m = /^(\d+) of (\d+)\b/.exec(title ?? "");
  if (!m) return null;
  const done = Number(m[1]);
  const total = Number(m[2]);
  return done <= total ? { done, total } : null;
}

/** The run's plan: its one `plan` item at the top, the first if a runner sent more. */
export const planOf = (items: readonly TranscriptItem[]) =>
  items.find((item) => item.kind === "plan" && item.parent == null);

/** The entry in progress: the first `[~]` of the plan; "" when none is. */
export function doingNow(plan: TranscriptItem | undefined): string {
  if (!plan) return "";
  for (const line of planLines(plan.body)) if (line.mark === "doing") return line.text.trim();
  return "";
}
