import { describe, expect, it } from "vitest";
import { standingOf, timesOf } from "@/chats/schedule-words";
import { browserZone, todayIn } from "@/lib/time";
import type { Schedule } from "@/types/chats";

const zone = browserZone();

describe("when a schedule posts, in words", () => {
  it("says each kind, and the time zone only where it is not the reader's", () => {
    expect(timesOf({ kind: "every", minutes: 120, zone: "Asia/Tokyo" })).toBe("Every 2 hours");
    expect(timesOf({ kind: "every", minutes: 45, zone })).toBe("Every 45 minutes");
    expect(timesOf({ kind: "daily", time: "09:00", zone })).toBe("Every day at 09:00");
    expect(timesOf({ kind: "daily", time: "09:00", days: ["mon", "fri"], zone })).toBe("Mon, Fri at 09:00");
    expect(timesOf({ kind: "monthly", day: 31, time: "09:00", zone: "Asia/Tokyo" })).toBe(
      "Every month on day 31 at 09:00 (Asia/Tokyo)",
    );
  });
});

describe("how a schedule stands", () => {
  const now = 1_800_000_000_000;
  const at = (over: Partial<Schedule>) => ({ next_at: now + 60_000, ...over }) as Schedule;

  it("says why nothing is posted: no agent chosen, one that cannot answer, paused after failures", () => {
    expect(standingOf(at({}), true, now).bad).toBe(false);
    expect(standingOf(at({}), false, now).text).toMatch(/pick the agent/);
    expect(standingOf(at({ next_at: now - 3_600_000 }), true, now).text).toMatch(/^Late/);
    expect(standingOf(at({ next_at: 0, paused_at: 1 }), false, now).text).toBe("Paused");
    expect(standingOf(at({ next_at: 0, paused_at: 1, paused_for: "failed" }), true, now).bad).toBe(true);
  });
});

describe("the day in a time zone", () => {
  it("is the day on its clocks, not on the reader's", () => {
    const now = new Date("2026-12-30T20:00:00Z");
    expect([todayIn("Asia/Tokyo", now), todayIn("America/Los_Angeles", now)]).toEqual(["2026-12-31", "2026-12-30"]);
  });
});
