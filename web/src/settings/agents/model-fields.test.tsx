// @vitest-environment jsdom
// An agent's model and reasoning level (settings/agents/model-fields.tsx):
// the choices are what its program offers, what was saved stays chosen, and
// a model can be typed when no list is known or the list leaves it out.

import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useEffect, useState } from "react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { queryClient } from "@/data/query";
import { clearStore, loadBootstrap } from "@/data/store";
import { type AgentDraft, AgentRunFields, draftOf } from "@/settings/agents/agent-form";
import { type FakeServer, fakeServer } from "@/test/fake-server";
import { useFieldErrors } from "@/ui/form";
import { TooltipProvider } from "@/ui/tooltip";
import type { Member, User, Workspace } from "@/types/core";

const me = { user_id: "u1", role: "admin", name: "Ann", kind: "person", handle: "ann" } as Member;
const claude = {
  program: "claude",
  models: [
    { id: "opus", same: "claude-opus-9", name: "Opus 9", default: true, levels: ["low", "high", "max"] },
    { id: "haiku", name: "Haiku 9" },
    { id: "claude-opus-8", name: "Opus 8", older: true, levels: ["low", "high"] },
  ],
};
let server: FakeServer;
let now: AgentDraft;

beforeEach(() => {
  // A wide window, with a mouse: jsdom has none.
  window.matchMedia = (media: string) =>
    ({ matches: true, media, addEventListener() {}, removeEventListener() {} }) as unknown as MediaQueryList;
  server = fakeServer();
  server.get("/api/v1/w/acme/agents/accounts", []);
});
afterEach(cleanup);

function Form({ first }: { first: AgentDraft }) {
  const [draft, setDraft] = useState(first);
  const errors = useFieldErrors([]);
  useEffect(() => {
    now = draft;
  }, [draft]);
  return <AgentRunFields draft={draft} set={(p) => setDraft((d) => ({ ...d, ...p }))} errors={errors} />;
}

function show(over: Partial<AgentDraft>, programs: unknown[] = [claude, { program: "codex", models: [] }]) {
  server.get("/api/v1/w/acme/agents/host", { programs });
  clearStore();
  queryClient.clear();
  loadBootstrap("acme", {
    me,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    members: [me],
  } as never);
  render(
    <QueryClientProvider client={queryClient}>
      <TooltipProvider>
        <Form first={{ ...draftOf(undefined), program: "claude", ...over }} />
      </TooltipProvider>
    </QueryClientProvider>,
  );
}

const model = () => screen.getByLabelText<HTMLButtonElement>("Model");
const read = () => waitFor(() => expect(model().disabled).toBe(false));
/** Opens the picker and takes the row of this name. */
const pick = async (name: string) => {
  fireEvent.keyDown(model(), { key: "Enter" });
  fireEvent.click(await screen.findByRole("menuitem", { name }));
};

describe("ModelFields", () => {
  it("offers the program's models at a level of its own", async () => {
    show({ effort: "max" });
    await read();
    expect(model()).toHaveAccessibleName("Model: Opus 9 Max");
    await pick("Older models…");
    fireEvent.click(await screen.findByRole("menuitem", { name: "Opus 8 High" }));
    expect([now.model, now.effort]).toEqual(["claude-opus-8", "high"]);
    await pick("Haiku 9");
    expect([now.model, now.effort]).toEqual(["haiku", ""]);
  });

  it("names no default for an account of its own, whose default may be another", async () => {
    show({ accountId: "a1", effort: "max" });
    await read();
    expect(model()).toHaveAccessibleName("Model: Default Max");
  });

  it("knows a model by its other name, and keeps one that is not in the list", async () => {
    show({ model: "claude-opus-9", effort: "ultra" });
    await read();
    expect(model()).toHaveAccessibleName("Model: Opus 9 Max");
    expect(screen.getByText("This model has no level Ultra, so it runs at Max")).toBeVisible();
    expect([now.model, now.effort]).toEqual(["claude-opus-9", "ultra"]);
    cleanup();
    show({ model: "opus-3", effort: "high" });
    await read();
    expect(model()).toHaveAccessibleName("Model: opus-3 High");
  });

  it("lets a model be named that the list leaves out, and goes back to the list", async () => {
    show({});
    await read();
    await pick("Another model…");
    fireEvent.change(await screen.findByLabelText("The model's name"), { target: { value: "opus-next" } });
    expect(now.model).toBe("opus-next");
    await pick("Default Opus 9");
    expect(now.model).toBe("");
    expect(screen.queryByLabelText("The model's name")).toBeNull();
  });

  it("offers the usual levels while the program gave no list; another program starts with its default", async () => {
    show({ model: "opus", effort: "max" });
    await read();
    fireEvent.change(screen.getByLabelText("Program"), { target: { value: "codex" } });
    expect([now.model, now.effort]).toEqual(["", ""]);
    fireEvent.keyDown(model(), { key: "Enter" });
    fireEvent.keyDown(await screen.findByRole("menuitem", { name: "Default Chosen" }), { key: "ArrowRight" });
    await screen.findByRole("menuitemradio", { name: "High" });
    expect(screen.getAllByRole("menuitemradio").map((el) => el.textContent)).toEqual([
      "Default",
      "Low",
      "Medium",
      "High",
    ]);
  });
});
