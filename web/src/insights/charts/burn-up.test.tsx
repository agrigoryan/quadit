// @vitest-environment jsdom
// The burn-up (charts/burn-up.tsx): a cycle's has scope and done; an
// epic's days also say what was under way, and it shows that as a third
// line and a third column.

import { render, screen } from "@testing-library/react";
import { beforeAll, describe, expect, it } from "vitest";
import type { ChartDay } from "@/types/dashboard";
import { BurnUp, burnTable } from "@/insights/charts/burn-up";

const day = (date: string, scope: number, done: number, started?: number): ChartDay => ({
  date,
  scope,
  done,
  points: scope * 2,
  points_done: done * 2,
  ...(started !== undefined && { started, points_started: started * 2 }),
});

beforeAll(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

describe("the burn-up", () => {
  it("draws scope and done for a cycle", () => {
    render(<BurnUp title="Burn-up" days={[day("2026-12-01", 4, 1)]} unit="tasks" today="2026-12-01" />);
    expect(screen.getAllByRole("listitem").map((item) => item.textContent)).toEqual(["Scope", "Done"]);
    expect(burnTable([day("2026-12-01", 4, 1)], "tasks").head).toEqual(["Day", "Scope", "Done"]);
  });

  it("adds what was started for an epic, in tasks or in points", () => {
    const days = [day("2026-12-01", 4, 1, 2), day("2026-12-02", 5, 2, 2), day("2026-12-03", -1, 0, 0)];
    render(<BurnUp title="Progress" days={days} unit="tasks" today="2026-12-02" />);
    expect(screen.getByRole("group", { name: /^Progress: on Dec 2, 2 done of 5 in scope/ })).toBeInTheDocument();
    expect(screen.getAllByRole("listitem").map((item) => item.textContent)).toEqual(["Scope", "Started", "Done"]);
    expect(burnTable(days, "tasks").rows).toEqual([
      ["Dec 1", 4, 2, 1],
      ["Dec 2", 5, 2, 2],
    ]);
    expect(burnTable(days, "points").rows[1]).toEqual(["Dec 2", 10, 4, 4]);
  });

  it("says when nothing has started", () => {
    render(<BurnUp title="Progress" days={[day("2026-12-05", -1, 0, 0)]} unit="tasks" today="2026-12-01" />);
    expect(screen.getByRole("group", { name: "Progress: it has not started yet." })).toBeInTheDocument();
  });
});
