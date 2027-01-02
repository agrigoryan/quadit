// @vitest-environment jsdom
// An agent's provider, model and reasoning level (settings/agents/model-fields.tsx):
// the choices are what the provider offers, what was saved stays chosen, and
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
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  Object.assign(Element.prototype, { scrollIntoView() {} });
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
/** Waits for the lists to be read, and the button to say `name`. */
const reads = (name: string) => waitFor(() => expect(model()).toHaveAccessibleName(`Model: ${name}`));
const open = () => fireEvent.click(model());
const option = (name: string | RegExp) => screen.findByRole("option", { name });

describe("ModelFields", () => {
  it("offers the provider's models, at a level of its own", async () => {
    show({ effort: "max" });
    await reads("Opus 9 Max");
    open();
    fireEvent.click(await option("More models (1)"));
    fireEvent.click(await option("Opus 8"));
    expect([now.model, now.effort]).toEqual(["claude-opus-8", "high"]);
    fireEvent.click(await option("Haiku 9"));
    expect([now.model, now.effort]).toEqual(["haiku", ""]);
  });

  it("names no default for an account of its own, whose default may be another", async () => {
    show({ accountId: "a1", effort: "max" });
    await reads("Claude Code Max");
  });

  it("knows a model by its other name, and keeps one that is not in the list", async () => {
    show({ model: "claude-opus-9", effort: "ultra" });
    await reads("Opus 9 Max");
    expect(screen.getByText("This model has no level Ultra, so it runs at Max")).toBeVisible();
    expect([now.model, now.effort]).toEqual(["claude-opus-9", "ultra"]);
    cleanup();
    show({ model: "opus-3", effort: "high" });
    await reads("opus-3 High");
  });

  it("lets a model be named that the list leaves out, and goes back to the list", async () => {
    show({});
    await reads("Opus 9");
    open();
    fireEvent.click(await option("Another model…"));
    fireEvent.change(await screen.findByLabelText("The model's name"), { target: { value: "opus-next" } });
    expect(now.model).toBe("opus-next");
    open();
    fireEvent.click(await screen.findByRole("button", { name: /^Claude Code's default/ }));
    expect(now.model).toBe("");
    expect(screen.queryByLabelText("The model's name")).toBeNull();
  });

  it("goes to another provider with a level of it, and leaves the account of the one before behind", async () => {
    show({ model: "opus", effort: "max", accountId: "a1" });
    await reads("Opus 9 Max");
    open();
    fireEvent.click(screen.getByRole("button", { name: "Codex" }));
    expect(screen.getByText("No list of its models yet")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: /^Codex's default/ }));
    expect(now).toMatchObject({ program: "codex", model: "", effort: "", accountId: "" });
  });
});
