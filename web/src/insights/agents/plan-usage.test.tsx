// @vitest-environment jsdom
// The plan usage at the foot of the sidebar (insights/agents/plan-usage.tsx).

import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import type { Plan } from "@/data/plans";
import { queryClient } from "@/data/query";
import { PlanUsage, ProviderPlan } from "@/insights/agents/plan-usage";
import { WithQuery } from "@/test/query";
import { TooltipProvider } from "@/ui/tooltip";

const WEEK = 7 * 24 * 60;
const plan = (over: Partial<Plan>): Plan => ({
  program: "claude",
  signed_in: true,
  limits: null,
  read_at: null,
  reading: false,
  ...over,
});

async function show(plans: Plan[], what = <PlanUsage collapsed={false} />) {
  const get = vi.spyOn(api, "get").mockResolvedValue({ plans });
  render(
    <WithQuery>
      <TooltipProvider>{what}</TooltipProvider>
    </WithQuery>,
  );
  await vi.waitFor(() => expect(get).toHaveBeenCalled());
}

afterEach(() => {
  cleanup();
  queryClient.clear();
  vi.restoreAllMocks();
});

describe("the plan usage", () => {
  it("names each provider's most used limit, and lists every one behind it", async () => {
    await show([
      plan({
        program: "agy",
        read_at: Date.now(),
        limits: [
          { of: "Gemini Models", minutes: WEEK, used: 2 },
          { of: "Gemini Models", minutes: 300, used: 8.1 },
        ],
      }),
      plan({ read_at: Date.now(), limits: [{ minutes: WEEK, used: 29 }] }),
      plan({ program: "codex", signed_in: false }),
    ]);
    const line = await screen.findByRole("button", { name: /^Plan usage/ });
    expect(line.textContent).toBe("Plan usageClaude Code29%wkAntigravity8%5h");
    await userEvent.click(line);
    const section = (name: string) => within(screen.getByRole("region", { name }));
    expect(section("Antigravity").getAllByRole("listitem")).toHaveLength(2);
    expect(section("Codex").getByText("Not signed in")).toBeTruthy();
  });

  it("says how old the numbers are once they are", async () => {
    await show([plan({ read_at: Date.now() - 40 * 60_000, limits: [{ minutes: WEEK, used: 29 }] })]);
    await userEvent.click(await screen.findByRole("button", { name: /^Plan usage/ }));
    expect(screen.getByText("40m ago")).toBeTruthy();
  });

  it("shows nothing while no number is known", async () => {
    await show([plan({ reading: true }), plan({ program: "codex", signed_in: false })]);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("tells where a provider is chosen the nearest limit of each thing its plan counts apart", async () => {
    const limits = [
      { of: "Gemini Models", minutes: WEEK, used: 2 },
      { of: "Gemini Models", minutes: 300, used: 8 },
      { of: "Claude and GPT models", minutes: WEEK, used: 40 },
    ];
    await show([plan({ program: "agy", read_at: Date.now(), limits })], <ProviderPlan program="agy" />);
    const rows = (await screen.findAllByRole("listitem")).map((row) => row.textContent);
    expect(rows).toEqual(["Week · Claude and GPT models40%", "5 hours · Gemini Models8%"]);
  });
});
