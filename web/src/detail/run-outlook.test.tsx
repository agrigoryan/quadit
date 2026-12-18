// @vitest-environment jsdom
// What sending a comment would do for the agents it addresses
// (detail/run-outlook.tsx): which agents a comment or a reply is for, as
// the server decides it, and the line under the comment box, and under a
// reply's box in a thread, that says in words what the server answers for
// each.

import { fireEvent, render, screen } from "@testing-library/react";
import { taskOwner } from "@/data/threads";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearStore, loadBootstrap, useStore } from "@/data/store";
import { editDraft, EMPTY_DRAFT } from "@/detail/comment-actions";
import { CommentCard } from "@/detail/comment-card";
import { Composer } from "@/detail/composer";
import { addressedAgents, outlookWords } from "@/detail/run-outlook";
import { type FakeServer, fakeServer } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Message, Member, Task, User, Workspace } from "@/types/core";
import type { Outlook } from "@/types/runs";
import { outlooks, waitsReasons } from "@/types/runs.gen";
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
const task = {
  id: "t1",
  thread_id: "th1",
  key: "SVA-1",
  title: "Paint the fence",
  project_id: "p1",
  status_id: "s1",
} as Task;

const handles = (
  body: string,
  on: Partial<Task> = {},
  handTo: string | null = null,
  thread: Message[] = [],
  mentionsMe?: (c: Pick<Message, "id">) => boolean | undefined,
) =>
  addressedAgents({
    body,
    task: taskOwner({ ...task, ...on }),
    handTo,
    thread,
    mentionsMe,
    members,
    me: me.user_id,
  }).map((m) => m.handle);

/** A comment of a thread, by its author. */
const said = (author: Member, body: string, more: Partial<Message> = {}) =>
  ({ id: `c-${author.handle}-${body.length}`, author_id: author.user_id, body, ...more }) as Message;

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

  it("is, for a reply that names no one else, whoever wrote earlier in its thread", () => {
    const thread = [said(ana, "Which frame?"), said(codex, "The third.", { run_id: "r1" })];
    expect(handles("Thanks", {}, null, thread)).toEqual(["codex"]);
    expect(handles("Thanks, @me", {}, null, thread)).toEqual(["codex"]);
  });

  it("is, for a reply that names someone else, only those in the thread who asked me there by mention", () => {
    const asked = [said(claude, "@me which frame?"), said(codex, "I would say the third.")];
    expect(handles("@ana the third", {}, null, asked)).toEqual(["claude"]);
    // A run's reply leaves no mention behind: it asked no one.
    const replied = [said(claude, "@me which frame?", { run_id: "r1" })];
    expect(handles("@ana the third", {}, null, replied)).toEqual([]);
  });

  it("goes by the mentions the server stored, through a handle renamed or reused since", () => {
    // Claude asked me as @may, my handle then; I am @me now.
    const renamed = [said(claude, "@may which frame?", { id: "c-old" })];
    expect(handles("@ana the third", {}, null, renamed, (c) => c.id === "c-old")).toEqual(["claude"]);
    // Codex wrote @me when that handle was someone else's: it did not ask me.
    const reused = [said(codex, "@me is it done?", { id: "c-reused" })];
    expect(handles("@ana the third", {}, null, reused, () => false)).toEqual([]);
    // Not known to the read (written since): its text is read.
    expect(handles("@ana the third", {}, null, reused, () => undefined)).toEqual(["codex"]);
  });
});

describe("the words for every outlook", () => {
  // Reasons only an agent's words meet never come to a person, and say nothing.
  const forAgents = ["no_asker", "run_cap", "no_progress"];
  it.each([...outlooks, ...waitsReasons, "no_program"] as const)("says what %s means", (outlook) => {
    expect(outlookWords({ outlook, computer: "Studio" }, claude, "SVA", 0)).toBeTruthy();
  });
  it.each(forAgents)("says nothing of %s", (outlook) => {
    expect(outlookWords({ outlook } as Outlook, claude, "SVA", 0)).toBe("");
  });
  it("says a chat starts in its folder's main checkout where a task would get its own worktree, as the chat's side says it", () => {
    const starts: Outlook = { outlook: "starts", computer: "Studio", mode: "worktree" };
    expect(outlookWords(starts, claude, "SVA", 0)).toBe(
      "@claude can start on Studio when you send this, in its own worktree.",
    );
    expect(outlookWords(starts, claude, "SVA", 0, true)).toBe(
      "@claude can start on Studio when you send this, in the main checkout of its folder.",
    );
    expect(outlookWords({ ...starts, mode: "in_place" }, claude, "SVA", 0, true)).toBe(
      "@claude can start on Studio when you send this.",
    );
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
          <Composer task={taskOwner(task)} />
        </TooltipProvider>
      </WithQuery>,
    );
  }

  it("says the agent starts, and on which computer", async () => {
    outlook("claude", { outlook: "starts", computer: "Studio" });
    write("@claude go");
    expect(await screen.findByText("@claude can start on Studio when you send this.")).toBeInTheDocument();
  });

  it("says the agent starts in its own worktree, where its computer's folder makes one a task", async () => {
    outlook("claude", { outlook: "starts", computer: "Studio", mode: "worktree" });
    write("@claude go");
    expect(
      await screen.findByText("@claude can start on Studio when you send this, in its own worktree."),
    ).toBeInTheDocument();
  });

  it("says the agent waits for the task that blocks this one, the key a link to it", async () => {
    outlook("claude", { outlook: "blocked", task: "SVA-11", cause: "open" });
    outlook("codex", { outlook: "blocked", cause: "not_merged" });
    editDraft(task.id, (d) => ({ ...d, body: "@claude @codex" }));
    render(
      <MemoryRouter>
        <WithQuery>
          <TooltipProvider>
            <Composer task={taskOwner(task)} />
          </TooltipProvider>
        </WithQuery>
      </MemoryRouter>,
    );
    const line = await screen.findByText(
      (_, el) =>
        el?.tagName === "SPAN" &&
        el.textContent ===
          "@claude won't start yet. Waits for SVA-11: it is still open. It can start once SVA-11 is closed and its work is merged.",
    );
    expect(line.querySelector("a")).toHaveTextContent("SVA-11");
    expect(
      await screen.findByText(
        (_, el) =>
          el?.tagName === "SPAN" && el.textContent === "@codex won't start yet. Waits for a task you cannot see.",
      ),
    ).toBeInTheDocument();
  });

  it("says why the agent won't start yet, in my terms", async () => {
    outlook("claude", { outlook: "no_computer" });
    outlook("codex", { outlook: "not_signed_in", computer: "Studio" });
    write("@claude and @codex, go");
    expect(
      await screen.findByText(
        "@claude won't start yet. You have no computer set up to run agents. On yours, run quadit runner add SVA FOLDER, then quadit runner serve.",
      ),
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

  it("says the same in a reply's box in a thread, for whom the reply is", async () => {
    outlook("claude", { outlook: "offline", offline: [{ name: "Studio" }, { name: "Den" }] });
    render(
      <MemoryRouter>
        <WithQuery>
          <TooltipProvider>
            <CommentCard
              on={{ task }}
              readOnly={false}
              comment={said(claude, "Which frame is the peak?", { id: "c1", thread_id: task.thread_id, created_at: 1 })}
              replies={[]}
              files={{}}
            />
          </TooltipProvider>
        </WithQuery>
      </MemoryRouter>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Reply" }));
    fireEvent.change(screen.getByRole("textbox", { name: "Reply…" }), { target: { value: "The third" } });
    expect(await screen.findByText("@claude won't start yet. Studio and Den are offline.")).toBeInTheDocument();
  });

  it("asks nothing while nothing written addresses an agent", async () => {
    write("@ana have a look");
    await new Promise((r) => setTimeout(r, 10));
    expect(server.count(/run-outlook/)).toBe(0);
  });
});
