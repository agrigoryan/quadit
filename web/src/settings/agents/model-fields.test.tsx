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
      <Form first={{ ...draftOf(undefined), program: "claude", ...over }} />
    </QueryClientProvider>,
  );
}

const model = () => screen.getByLabelText<HTMLSelectElement>("Model");
const level = () => screen.getByLabelText<HTMLSelectElement>("Reasoning level");
const labels = (s: HTMLSelectElement) => [...s.options].map((o) => o.text);
const pick = (s: HTMLSelectElement, text: string) =>
  fireEvent.change(s, { target: { value: [...s.options].find((o) => o.text === text)?.value } });
const read = () => waitFor(() => expect(model().disabled).toBe(false));

describe("ModelFields", () => {
  it("offers the program's models, the older ones apart, and the levels of the chosen one", async () => {
    show({});
    await read();
    expect(labels(model())).toEqual(["Default (Opus 9)", "Opus 9", "Haiku 9", "Opus 8", "Another model…"]);
    expect(model().querySelector("optgroup")?.label).toBe("Older models");
    expect(labels(level())).toEqual(["Default", "Low", "High", "Max"]);
    pick(level(), "Max");
    pick(model(), "Opus 8");
    expect([now.model, now.effort]).toEqual(["claude-opus-8", "high"]);
    pick(model(), "Haiku 9");
    expect([now.model, now.effort]).toEqual(["haiku", ""]);
    expect(level().disabled).toBe(true);
    expect(labels(level())).toEqual(["Not available for this model"]);
  });

  it("names no default for an account of its own, whose default may be another", async () => {
    show({ accountId: "a1", effort: "max" });
    await read();
    expect(labels(model())[0]).toBe("Default");
    expect(labels(level())).toEqual(["Default", "Low", "High", "Max"]);
  });

  it("knows a model by its other name, and keeps one that is not in the list", async () => {
    show({ model: "claude-opus-9", effort: "ultra" });
    await read();
    expect(model().selectedOptions[0]?.text).toBe("Opus 9");
    expect(level().selectedOptions[0]?.text).toBe("Ultra (not available for this model)");
    expect(now.model).toBe("claude-opus-9");
    cleanup();
    show({ model: "opus-3", effort: "high" });
    await read();
    expect(model().selectedOptions[0]?.text).toBe("opus-3 (not in the list)");
    expect(level().value).toBe("high");
  });

  it("lets a model be typed that the list leaves out, and goes back to the list", async () => {
    show({});
    await read();
    pick(model(), "Another model…");
    fireEvent.change(screen.getByLabelText("Model"), { target: { value: "opus-next" } });
    expect(now.model).toBe("opus-next");
    fireEvent.click(screen.getByRole("button", { name: "Choose from the list" }));
    expect(now.model).toBe("");
    expect(model().selectedOptions[0]?.text).toBe("Default (Opus 9)");
  });

  it("is typed while the program gave no list; another program starts with its default", async () => {
    show({ model: "opus", effort: "max" });
    await read();
    pick(screen.getByLabelText("Program"), "Codex");
    expect([now.model, now.effort]).toEqual(["", ""]);
    expect(screen.getByLabelText("Model").tagName).toBe("INPUT");
    expect(labels(level())).toEqual(["Default", "Low", "Medium", "High"]);
  });
});
