// @vitest-environment jsdom
// The control a provider, a model and a reasoning level are chosen with.

import { QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { type AgentRuns, type ModelChoice, NOTHING_CHOSEN, type Provider, worksWith } from "@/data/agent-models";
import { queryClient } from "@/data/query";
import { clearStore, loadBootstrap } from "@/data/store";
import { choiceNote, ModelPicker } from "@/insights/agents/model-picker";
import { fakeServer } from "@/test/fake-server";
import type { Member, User, Workspace } from "@/types/core";
import { TooltipProvider } from "@/ui/tooltip";

const providers: Provider[] = [
  {
    program: "claude",
    waits: "",
    models: [
      { id: "big", same: "claude-big-9", name: "Big 9", default: true, levels: ["low", "medium", "high", "max"] },
      { id: "mid", name: "Mid 9", levels: ["low", "medium", "high"] },
      { id: "small", name: "Small 9" },
      { id: "big-8", name: "Big 8", older: true, levels: ["low", "high"] },
    ],
  },
  {
    program: "codex",
    waits: "",
    models: [{ id: "astra", name: "Astra", default: true, levels: ["low", "high"] }],
  },
  { program: "agy", waits: "signed_out", models: [] },
];
const agent: AgentRuns = { program: "claude", model: "mid", effort: "medium" };
const picked = vi.fn();
const other = vi.fn();

beforeEach(() => {
  picked.mockReset();
  other.mockReset();
  fakeServer().get("/api/v1/w/acme/agents/host", { programs: [] });
  clearStore();
  const me = { user_id: "u1", role: "member", name: "Ann", kind: "person", handle: "ann" } as Member;
  loadBootstrap("acme", {
    me,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    members: [me],
  } as never);
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Object.assign(Element.prototype, { scrollIntoView() {} });
});

const show = (choice: Partial<ModelChoice> = {}, more: { own?: string; outer?: ModelChoice } = {}) =>
  render(
    <QueryClientProvider client={queryClient}>
      <TooltipProvider>
        <ModelPicker
          providers={providers}
          agent={agent}
          own="Agent's default"
          choice={{ ...NOTHING_CHOSEN, ...choice }}
          look="row"
          onPick={picked}
          onOther={other}
          {...more}
        />
      </TooltipProvider>
    </QueryClientProvider>,
  );
const button = () => screen.getByRole("button", { name: /^Model: / });
const open = () => fireEvent.click(button());
const option = (name: string | RegExp) => screen.getByRole("option", { name });
const options = () => screen.getAllByRole("option").map((el) => el.textContent?.trim());
const levels = () =>
  within(screen.getByRole("group", { name: "Reasoning level" }))
    .getAllByRole("button")
    .map((el) => el.textContent);
const level = (name: string | RegExp) =>
  within(screen.getByRole("group", { name: "Reasoning level" })).getByRole("button", { name });
const turnTo = (provider: string) => fireEvent.click(screen.getByRole("button", { name: provider }));

describe("ModelPicker", () => {
  it("says what the work runs on, and opens on that provider's models and the model's levels", () => {
    show();
    expect(button()).toHaveAccessibleName("Model: Mid 9 Medium");
    open();
    expect(options()).toEqual(["Big 9", "Mid 9", "Small 9", "More models (1)", "Another model…"]);
    expect(within(option(/Mid 9/)).getByLabelText("Chosen")).toBeVisible();
    expect(levels()).toEqual(["Default", "Low", "Medium", "High"]);
    fireEvent.click(option("More models (1)"));
    expect(options()).toContain("Big 8");
  });

  it("takes a model and stays open for its level, which goes along as far as the model takes it", () => {
    show({ program: "claude", model: "claude-big-9", effort: "max" });
    expect(button()).toHaveAccessibleName("Model: Big 9 Max");
    open();
    fireEvent.click(option(/Mid 9/));
    expect(picked).toHaveBeenLastCalledWith({ program: "claude", model: "mid", effort: "high" });
    fireEvent.click(level("Low"));
    expect(picked).toHaveBeenLastCalledWith({ program: "claude", model: "claude-big-9", effort: "low" });
    expect(screen.queryByRole("option")).toBeNull();
  });

  it("looks at another provider without choosing it, until one of its models or levels is picked", () => {
    show();
    open();
    turnTo("Codex");
    expect(picked).not.toHaveBeenCalled();
    expect(options()).toEqual(["Astra", "Another model…"]);
    fireEvent.click(level("High"));
    expect(picked).toHaveBeenLastCalledWith({ program: "codex", model: "astra", effort: "high" });
  });

  it("chooses a level alone of the model the work is at anyway, which it then goes on following", () => {
    show();
    open();
    fireEvent.click(level("High"));
    expect(picked).toHaveBeenLastCalledWith({ program: "", model: "", effort: "high" });
  });

  it("goes back to the agent's own, and says what that is", () => {
    show({ program: "codex", model: "astra", effort: "high" });
    open();
    fireEvent.click(screen.getByRole("button", { name: /^Agent's default/ }));
    expect(picked).toHaveBeenLastCalledWith(NOTHING_CHOSEN);
  });

  it("has the provider's own model for an agent's setting, where nothing else stands behind it", () => {
    show({ program: "claude", model: "mid", effort: "" }, { own: undefined });
    open();
    turnTo("Codex");
    fireEvent.click(screen.getByRole("button", { name: /^Codex's default/ }));
    expect(picked).toHaveBeenLastCalledWith({ program: "codex", model: "", effort: "" });
  });

  it("finds a model of any provider, with the level named after it", () => {
    show();
    open();
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "codex high" } });
    expect(options()).toEqual(["Astra High"]);
    fireEvent.click(option(/^Astra/));
    expect(picked).toHaveBeenLastCalledWith({ program: "codex", model: "astra", effort: "high" });
  });

  it("says what keeps a provider's work waiting, and lets it be chosen still", () => {
    show();
    open();
    turnTo("Antigravity");
    expect(screen.getByText(/Antigravity is not signed in/)).toBeVisible();
    fireEvent.click(option("Another model…"));
    expect(other).toHaveBeenCalledWith("agy");
  });
});

describe("a provider with no list of its models", () => {
  it("is chosen with its own default", () => {
    show();
    open();
    turnTo("Antigravity");
    fireEvent.click(option("Antigravity's default"));
    expect(picked).toHaveBeenLastCalledWith({ program: "agy", model: "", effort: "" });
  });
});

describe("worksWith", () => {
  it("takes the nearest choice, and of another provider nothing but that", () => {
    const chat = { program: "claude", model: "big", effort: "max" } as const;
    expect(worksWith(providers, agent, NOTHING_CHOSEN, chat)).toEqual(chat);
    expect(worksWith(providers, agent, { program: "codex", model: "", effort: "" }, chat)).toEqual({
      program: "codex",
      model: "",
      effort: "",
    });
    expect(worksWith(providers, agent, { ...NOTHING_CHOSEN, effort: "max" })).toEqual({
      program: "claude",
      model: "mid",
      effort: "high",
    });
  });
});

describe("choiceNote", () => {
  const note = (choice: Partial<ModelChoice>) => {
    const whole = { ...NOTHING_CHOSEN, ...choice };
    return choiceNote(providers, worksWith(providers, agent, whole), whole);
  };
  it("says what comes of a choice the provider does not take", () => {
    expect(note({ program: "claude", model: "big", effort: "max" })).toBe("");
    expect(note({ effort: "max" })).toBe("This model has no level Max, so it runs at High");
    expect(note({ program: "claude", model: "small", effort: "high" })).toBe(
      "This model has no level High, so it runs at its default",
    );
    expect(note({ program: "claude", model: "gone" })).toMatch(/^Claude Code/);
    expect(note({ program: "agy", model: "gone", effort: "max" })).toBe("");
  });
});
