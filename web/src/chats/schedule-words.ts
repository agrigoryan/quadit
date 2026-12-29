// When a schedule posts and how it stands, in words.

import { browserZone, exact, formatDay, weekdayName } from "@/lib/time";
import { t } from "@/lib/i18n";
import type { Schedule, Timing } from "@/types/chats";

/** The days of the week as the server names them, Monday first. */
export const WEEKDAYS = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"];

/** A day of the week by its name for the server, as the reader's language says it: 1 January 2024 was a Monday. */
export const dayName = (day: string) => weekdayName(`2024-01-0${WEEKDAYS.indexOf(day) + 1}`);

function every(minutes: number): string {
  return minutes % 60 === 0
    ? t("chats.schedule.everyHours", { n: minutes / 60 })
    : t("chats.schedule.everyMinutes", { n: minutes });
}

/** "Every day at 09:00", with the time zone where it is not the reader's own. */
export function timesOf(timing: Timing): string {
  const time = timing.time ?? "";
  let words: string;
  switch (timing.kind) {
    case "every":
      return every(timing.minutes ?? 0);
    case "daily":
      words = timing.days?.length
        ? t("chats.schedule.onDays", { days: timing.days.map(dayName).join(", "), time })
        : t("chats.schedule.everyDay", { time });
      break;
    case "monthly":
      words = t("chats.schedule.monthly", { day: timing.day ?? 1, time });
      break;
    default:
      words = t("chats.schedule.once", { day: timing.date ? formatDay(timing.date) : "", time });
  }
  return timing.zone && timing.zone !== browserZone() ? `${words} (${timing.zone.replace(/_/g, " ")})` : words;
}

/** How long past its time a schedule counts as held up: the server's clock looks for due ones less often than that. */
const LATE_MS = 2 * 60_000;

/** What comes next of a schedule, or why nothing does; `bad` for what a person should see to. */
export function standingOf(schedule: Schedule, hasAgent: boolean, now: number): { text: string; bad: boolean } {
  if (schedule.paused_for === "failed") return { text: t("chats.schedule.pausedFailed"), bad: true };
  if (schedule.paused_at) return { text: t("chats.schedule.paused"), bad: false };
  const next = schedule.next_at ?? 0;
  if (!hasAgent) return { text: t("chats.schedule.noAgent"), bad: true };
  if (next < now - LATE_MS) return { text: t("chats.schedule.heldUp"), bad: true };
  return { text: t("chats.schedule.next", { when: exact(next) }), bad: false };
}
