// @vitest-environment jsdom
// What sending a comment would do for the agents it addresses
// (detail/run-outlook.tsx): which agents a comment is for, as the server
// decides it, and the line under the comment box that says, in words, what
// the server answers for each.

import { render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearStore, loadBootstrap, useStore } from "@/data/store";
import { editDraft, EMPTY_DRAFT } from "@/detail/comment-actions";
import { Composer } from "@/detail/composer";
import { addressedAgents } from "@/detail/run-outlook";
import { type FakeServer, fakeServer } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Member, Task, User, Workspace } from "@/types/core";
import type { Outlook } from "@/types/runs";
import { TooltipProvider } from "@/ui/tooltip";

const me = { user_id: "u1", role: "member", name: "Me", kind: "person", handle: "me" } as Member;
const ana = { user_id: "u2", role: "member", name: "Ana Lee", kind: "person", handle: "ana" } as Member;
const claude = { user_id: "a1", role: "member", name: "Claude", kind: "agent", handle: "claude" } as Member;
const codex = {
  user_id: "a2",
  role: "member",
  name: "Codex",
  kind: "agent",
  handle: "codex",
  program: "codex",
} as Member;
const asleep = { user_id: "a3", role: "member", name: "Off", kind: "agent", handle: "off", suspended_at: 1 } as Member;
const members = [me, ana, claude, codex, asleep];
const task = { id: "t1", key: "SVA-1", title: "Paint the fence", project_id: "p1", status_id: "s1" } as Task;

const handles = (body: string, on: Partial<Task> = {}, handTo: string | null = null) =>
  addressedAgents(body, { ...task, ...on }, handTo, members, me.user_id).map((m) => m.handle);

describe("whom a comment is for", () => {
  it("is the agents it mentions, by their whole handle", () => {
    expect(handles("@claude please look")).toEqual(["claude"]);
    expect(handles("@claude and @codex")).toEqual(["claude", "codex"]);
    expect(handles("write to me@claude.ai, or @claud")).toEqual([]);
  });

  it("is, when it names no one but me, whom the task is with: its assignee and whoever it waits on", () => {
    expect(handles("Looks good", { assignee_id: "a1", waiting_on_id: "a2" })).toEqual(["claude", "codex"]);
    expect(handles("Looks good, says @me", { assignee_id: "a1" })).toEqual(["claude"]);
    expect(handles("@ana what do you think?", { assignee_id: "a1" })).toEqual([]);
  });

  it("is whom I hand the task to, and never a suspended agent", () => {
    expect(handles("Over to you", {}, "a2")).toEqual(["codex"]);
    expect(handles("@off wake up", { assignee_id: "a3" })).toEqual([]);
  });
});

describe("the line under the comment box", () => {
  let server: FakeServer;
  const outlook = (handle: string, answer: Outlook) =>
    server.get(`/api/v1/w/acme/tasks/SVA-1/run-outlook?agent=@${handle}`, answer);

  beforeEach(() => {
    editDraft(task.id, () => EMPTY_DRAFT);
    clearStore();
    loadBootstrap("acme", {
      seq: 1,
      me,
      user: { id: "u1" } as User,
      workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
      projects: [{ id: "p1", key: "SVA", name: "Samurai vs Aliens", rank: "a" }],
      members,
      tasks: [task],
    });
    useStore.setState({ stream: "live" });
    server = fakeServer();
  });

  afterEach(() => vi.unstubAllGlobals());

  function write(body: string) {
    editDraft(task.id, (d) => ({ ...d, body }));
    render(
      <WithQuery>
        <TooltipProvider>
          <Composer task={task} />
        </TooltipProvider>
      </WithQuery>,
    );
  }

  it("says the agent starts, and on which computer", async () => {
    outlook("claude", { outlook: "starts", computer: "Studio" });
    write("@claude go");
    expect(await screen.findByText("@claude starts on Studio when you send this.")).toBeInTheDocument();
  });

  it("says why the agent won't start yet, in my terms", async () => {
    outlook("claude", { outlook: "no_computer" });
    outlook("codex", { outlook: "not_signed_in", computer: "Studio" });
    write("@claude and @codex, go");
    expect(
      await screen.findByText("@claude won't start yet. You have no computer set up to run agents."),
    ).toBeInTheDocument();
    expect(await screen.findByText("@codex won't start yet. Codex is not signed in on Studio.")).toBeInTheDocument();
  });

  it("says the agent reads it in its open run, or that it starts nothing", async () => {
    outlook("claude", { outlook: "queued" });
    outlook("codex", { outlook: "none" });
    write("@claude @codex");
    expect(
      await screen.findByText("@claude has a run open here. It reads this in that run or the next."),
    ).toBeInTheDocument();
    expect(await screen.findByText("@codex cannot see this project, so this starts nothing.")).toBeInTheDocument();
  });

  it("says a closed task starts nothing, and an agent with no program neither", async () => {
    outlook("claude", { outlook: "task_closed" });
    outlook("codex", { outlook: "no_program" });
    write("@claude @codex");
    expect(await screen.findByText("This task is closed, so @claude won't start.")).toBeInTheDocument();
    expect(await screen.findByText("@codex has no program chosen, so this starts nothing.")).toBeInTheDocument();
  });

  it("asks nothing while nothing written addresses an agent", async () => {
    write("@ana have a look");
    await new Promise((r) => setTimeout(r, 10));
    expect(server.count(/run-outlook/)).toBe(0);
  });
});
