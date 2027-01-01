// @vitest-environment jsdom
// The burn-up (charts/burn-up.tsx), a cycle's or an epic's: scope, started
// and done, as lines and as a table, in tasks or in points.

import { render, screen } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { ChartDay } from "@/types/dashboard";
import { BurnUp, burnTable } from "@/insights/charts/burn-up";

const day = (date: string, scope: number, done: number, started: number): ChartDay => ({
  date,
  scope,
  done,
  started,
  points: scope * 2,
  points_done: done * 2,
  points_started: started * 2,
});

beforeAll(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

beforeEach(() => {
  // The dates below are of 2026: one of another year is written with its year.
  vi.useFakeTimers({ toFake: ["Date"], now: new Date(2026, 10, 27, 12) });
});
afterEach(() => void vi.useRealTimers());

describe("the burn-up", () => {
  const days = [day("2026-12-01", 4, 1, 2), day("2026-12-02", 5, 2, 2), day("2026-12-03", -1, 0, 0)];

  it("draws scope, started and done, and is named for what it charts", () => {
    render(<BurnUp title="Progress" days={days} unit="tasks" today="2026-12-02" />);
    expect(screen.getByRole("group", { name: /^Progress: on Dec 2, 2 done of 5 in scope/ })).toBeInTheDocument();
    expect(screen.getAllByRole("listitem").map((item) => item.textContent)).toEqual(["Scope", "Started", "Done"]);
  });

  it("reads as a table of the days that have come, in tasks or in points", () => {
    expect(burnTable(days, "tasks")).toEqual({
      head: ["Day", "Scope", "Started", "Done"],
      rows: [
        ["Dec 1", 4, 2, 1],
        ["Dec 2", 5, 2, 2],
      ],
    });
    expect(burnTable(days, "points").rows[1]).toEqual(["Dec 2", 10, 4, 4]);
  });

  it("says when nothing has started", () => {
    render(<BurnUp title="Progress" days={[day("2026-12-05", -1, 0, 0)]} unit="tasks" today="2026-12-01" />);
    expect(screen.getByRole("group", { name: "Progress: it has not started yet." })).toBeInTheDocument();
  });
});
