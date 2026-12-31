// @vitest-environment jsdom
// The control a model and a reasoning level are chosen with (ui/model-picker.tsx).

import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentModel, ModelChoice } from "@/data/agent-models";
import { choiceNote, ModelPicker } from "@/ui/model-picker";
import { TooltipProvider } from "@/ui/tooltip";

const models: AgentModel[] = [
  { id: "big", same: "claude-big-9", name: "Big 9", default: true, levels: ["low", "medium", "high", "max"] },
  { id: "mid", name: "Mid 9", levels: ["low", "medium", "high"] },
  { id: "small", name: "Small 9" },
  { id: "big-8", name: "Big 8", older: true, levels: ["low", "high"] },
];
let wide = true;
const picked = vi.fn();

beforeEach(() => {
  wide = true;
  picked.mockReset();
  window.matchMedia = (media: string) =>
    ({ matches: wide, media, addEventListener() {}, removeEventListener() {} }) as unknown as MediaQueryList;
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Element.prototype.scrollIntoView ??= () => {};
  globalThis.CSS ??= {} as typeof CSS;
  CSS.escape ??= (s: string) => s;
});

const show = (choice: Partial<ModelChoice> = {}, base: Partial<ModelChoice> = { model: "mid", effort: "medium" }) =>
  render(
    <TooltipProvider>
      <ModelPicker
        models={models}
        base={base}
        own="Agent's default"
        model=""
        effort=""
        {...choice}
        look="row"
        onPick={picked}
      />
    </TooltipProvider>,
  );
const button = () => screen.getByRole("button", { name: /^Model: / });
const open = () => fireEvent.keyDown(button(), { key: "Enter" });
const row = (name: string) => screen.getByRole("menuitem", { name });
const rows = () => screen.getAllByRole("menuitem").map((el) => el.textContent?.trim());
const levels = () => screen.getAllByRole("menuitemradio").map((el) => el.textContent);

describe("ModelPicker", () => {
  it("names the model and its level, and lists the models at the level each would work at", () => {
    show();
    expect(button()).toHaveAccessibleName("Model: Mid 9 Medium");
    open();
    expect(rows()).toEqual([
      "Agent's default Mid 9 Medium",
      "Big 9 Medium",
      "Mid 9 Medium",
      "Small 9",
      "Older models…",
    ]);
  });

  it("takes a model with a click, the level going along as far as the model takes it", () => {
    show({ model: "claude-big-9", effort: "max" });
    expect(button()).toHaveAccessibleName("Model: Big 9 Max");
    open();
    fireEvent.click(row("Mid 9 High"));
    expect(picked).toHaveBeenLastCalledWith({ model: "mid", effort: "high" });
    open();
    fireEvent.click(row("Agent's default Mid 9 Medium"));
    expect(picked).toHaveBeenLastCalledWith({ model: "", effort: "" });
  });

  it("opens a model's levels beside it by the keyboard, and takes both at once", async () => {
    show();
    open();
    act(() => row("Big 9 Medium").focus());
    fireEvent.keyDown(row("Big 9 Medium"), { key: "ArrowRight" });
    expect(await screen.findByRole("menuitemradio", { name: "Max" })).toBeVisible();
    expect(levels()).toEqual(["Default Medium", "Low", "Medium", "High", "Max"]);
    fireEvent.click(screen.getByRole("menuitemradio", { name: "Max" }));
    expect(picked).toHaveBeenLastCalledWith({ model: "big", effort: "max" });
  });

  it("puts the levels in the list's place where there is no room beside it", () => {
    wide = false;
    show();
    open();
    fireEvent.click(row("Older models…"));
    expect(row("Big 8 Low")).toHaveFocus();
    fireEvent.click(row("Big 8 Low"));
    expect(row("Big 8")).toHaveFocus(); // the way back
    expect(levels()).toEqual(["Default Low", "Low", "High"]);
    fireEvent.click(row("Big 8"));
    expect(row("Big 8 Low")).toHaveFocus();
    fireEvent.click(row("Agent's default Mid 9 Medium Chosen"));
    fireEvent.click(screen.getByRole("menuitemradio", { name: "High" }));
    expect(picked).toHaveBeenLastCalledWith({ model: "", effort: "high" });
  });

  it("says what comes of a choice the agent's program does not take", () => {
    const base = { model: "mid", effort: "low" };
    const note = (model: string, effort: string) => choiceNote(models, base, { model, effort }, "Ann");
    expect(note("big", "max")).toBe("");
    expect(note("", "max")).toBe("Runs at High, the most this model takes");
    expect(note("small", "high")).toBe("This model has no reasoning levels");
    expect(note("gone", "")).toBe("Ann doesn't have this model, so its own is used");
    expect(choiceNote([], base, { model: "gone", effort: "max" }, "Ann")).toBe("");
  });
});
