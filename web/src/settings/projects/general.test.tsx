// @vitest-environment jsdom
// A project's General settings (settings/projects/general.tsx): its icon,
// an emoji picked and saved with the rest; and how it estimates: the scale
// with its values, the extended scale, zero estimates and how a task
// without one counts, shown while estimates are on, each saved as it is
// changed.

import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, getState, loadBootstrap } from "@/data/store";
import type { Member, Project, ProjectSettings, User, Workspace } from "@/types/core";
import type { Source } from "@/types/sources";
import { ProjectGeneral } from "@/settings/projects/general";
import { WithQuery } from "@/test/query";
import { TooltipProvider } from "@/ui/tooltip";

type Sent = { type: string; args: Record<string, unknown> };
let sent: Sent[] = [];

beforeAll(() => {
  // The switches measure themselves; jsdom cannot.
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  // A picker scrolls to what is picked; jsdom cannot.
  Object.assign(Element.prototype, { scrollIntoView() {} });
});

beforeEach(() => {
  sent = [];
  vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
    const changes = (body as { changes: Sent[] }).changes;
    sent.push(...changes.map(({ type, args }) => ({ type, args })));
    return Promise.resolve({ results: changes.map(() => ({})) });
  });
  vi.spyOn(api, "get").mockReturnValue(new Promise(() => {}));
});

afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
});

function show(
  settings?: ProjectSettings,
  icon?: string,
  more: { members?: Member[]; project_sources?: Source[] } = {},
) {
  clearStore();
  const project = { id: "p1", key: "SVA", name: "Live", rank: "a", settings, icon } as Project;
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", role: "admin", name: "Me", kind: "person", handle: "me" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [project],
    ...more,
  });
  render(
    <MemoryRouter>
      <TooltipProvider>
        <ProjectGeneral project={project} admin rootOf={(key) => `/acme/settings/projects/${key}`} />
      </TooltipProvider>
    </MemoryRouter>,
    { wrapper: WithQuery },
  );
}

/** The settings the last change sent. */
const lastSettings = () => sent.at(-1)?.args.settings;

describe("the project's icon", () => {
  it("saves the emoji picked with the project's other fields", async () => {
    show();
    fireEvent.click(screen.getByRole("button", { name: "Icon" }));
    fireEvent.click(screen.getByRole("button", { name: "🚀" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent.at(-1)).toMatchObject({ type: "project.update", args: { icon: "🚀" } }));
  });

  it("sends only the fields changed, so an icon kept as it is is not sent again", async () => {
    show(undefined, "emoji:gone");
    fireEvent.change(screen.getByLabelText("Description"), { target: { value: "Lions" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(sent.at(-1)).toEqual({ type: "project.update", args: { id: "p1", description: "Lions" } }),
    );
  });

  it("offers to replace an icon that is not an emoji", () => {
    show(undefined, "ab");
    fireEvent.click(screen.getByRole("button", { name: "Icon" }));
    expect(screen.getByText(/“ab” is not an emoji/)).toBeTruthy();
  });
});

describe("the project's estimates", () => {
  it("shows nothing more while estimates are off, and names Fibonacci when they are turned on", async () => {
    show();
    expect(screen.queryByLabelText("Scale")).toBeNull();
    fireEvent.click(screen.getByRole("switch", { name: /^Estimates/ }));
    await waitFor(() => expect(lastSettings()).toEqual({ estimates: true, estimate_scale: "fibonacci" }));
    expect(getState().collections.projects.p1?.settings?.estimate_scale).toBe("fibonacci");
  });

  it("offers each scale with its values, any number read where none is named", () => {
    show({ estimates: true });
    const scale = screen.getByLabelText<HTMLSelectElement>("Scale");
    expect(scale.value).toBe("points");
    expect([...scale.options].map((o) => o.text)).toEqual([
      "Fibonacci: 1, 2, 3, 5, 8",
      "Exponential: 1, 2, 4, 8, 16",
      "Linear: 1, 2, 3, 4, 5",
      "T-shirt: XS, S, M, L, XL",
      "Any number",
    ]);
    expect(screen.queryByRole("switch", { name: /^Extended scale/ })).toBeNull();
  });

  it("saves the scale picked, and the extended scale with the values it adds", async () => {
    show({ estimates: true, estimate_scale: "fibonacci" });
    fireEvent.change(screen.getByLabelText("Scale"), { target: { value: "tshirt" } });
    await waitFor(() => expect(lastSettings()).toEqual({ estimates: true, estimate_scale: "tshirt" }));
    cleanup();
    show({ estimates: true, estimate_scale: "tshirt" });
    const extended = screen.getByRole("switch", { name: /^Extended scale/ });
    expect(extended).toHaveAccessibleName(/Adds XXL and XXXL\.$/);
    fireEvent.click(extended);
    await waitFor(() =>
      expect(lastSettings()).toEqual({ estimates: true, estimate_scale: "tshirt", estimate_extended: true }),
    );
  });

  it("saves zero estimates, and counts a task without an estimate as 1 point until that is turned off", async () => {
    show({ estimates: true, estimate_scale: "linear" });
    fireEvent.click(screen.getByRole("switch", { name: /^Zero estimates/ }));
    await waitFor(() => expect(lastSettings()).toMatchObject({ estimate_zero: true }));
    const counts = screen.getByRole("switch", { name: /^Count a task without an estimate as 1 point/ });
    expect(counts).toBeChecked();
    fireEvent.click(counts);
    await waitFor(() => expect(lastSettings()).toMatchObject({ estimate_ignore_unestimated: true }));
  });
});

describe("reviews before merging", () => {
  const agent = (id: string, name: string, program: string) =>
    ({ user_id: id, kind: "agent", name, handle: name.toLowerCase(), program }) as Member;
  const claude = agent("a1", "Claude", "claude");
  const codex = agent("a2", "Codex", "codex");

  it("are only when asked until the project says otherwise, and a small change has a size of its own", async () => {
    show({}, undefined, { members: [claude, codex] });
    const rule = screen.getByLabelText<HTMLSelectElement>("Review before merging");
    expect(rule.selectedOptions[0]?.textContent).toBe("When I ask");
    expect(screen.queryByLabelText("A small change is up to")).toBeNull();
    fireEvent.change(rule, { target: { value: "large" } });
    expect(lastSettings()).toEqual({ review: "large" });
    cleanup();
    show({ review: "large" }, undefined, { members: [claude, codex] });
    const small = screen.getByLabelText<HTMLSelectElement>("A small change is up to");
    expect(small.selectedOptions[0]?.textContent).toBe("20 lines");
    fireEvent.change(small, { target: { value: "50" } });
    await waitFor(() => expect(lastSettings()).toEqual({ review: "large", review_small: 50 }));
  });

  it("are done by the agent picked, else by one that is not the builder", () => {
    show({}, undefined, { members: [claude, codex] });
    fireEvent.click(screen.getByRole("button", { name: /Reviewer|A different agent/ }));
    fireEvent.click(screen.getByRole("option", { name: /Codex/ }));
    expect(lastSettings()).toEqual({ reviewer: "a2" });
  });

  it("say so when every agent runs the same program", () => {
    show({}, undefined, { members: [claude, agent("a3", "Second", "claude")] });
    expect(screen.getByText(/All your agents run Claude Code/)).toBeInTheDocument();
  });

  it("need branches: a project worked in place says where to change that", () => {
    show({}, undefined, { project_sources: [{ id: "s1", project_id: "p1", mode: "in_place" } as Source] });
    expect(screen.queryByLabelText("Review before merging")).toBeNull();
    expect(screen.getByRole("link", { name: "Source" })).toHaveAttribute("href", "/acme/settings/projects/SVA/source");
  });
});
