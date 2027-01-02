// @vitest-environment jsdom
// A comment in the timeline (detail/comment-card.tsx): a run's reply shown
// on its own, whose run is older than the copy keeps, says so beside its
// author and what that is when asked; inside its run's block it needs no
// mark. A comment that asks an agent says how far it got with it, with Edit
// and Delete until the agent took it.

import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { queryClient } from "@/data/query";
import { applyEvents, clearStore, loadBootstrap } from "@/data/store";
import { type MessageAsk, taskKeys } from "@/data/task-detail";
import { CommentCard } from "@/detail/comment-card";
import { WithQuery } from "@/test/query";
import type { Message, Member, Task, User, Workspace } from "@/types/core";
import { TooltipProvider } from "@/ui/tooltip";

const ann = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member;
const claude = { user_id: "a1", handle: "claude", name: "Claude", kind: "agent", role: "member" } as Member;
const task = { id: "t1", thread_id: "th1", key: "SVA-1", project_id: "p1", status_id: "s1", title: "Boss" } as Task;

function show(over: Partial<Message>, inRun = false) {
  const comment: Message = {
    id: "c1",
    thread_id: "th1",
    kind: "plain",
    author_id: "a1",
    body: "I changed the boss's health.",
    created_at: 1,
    ...over,
  } as Message;
  render(
    <MemoryRouter>
      <WithQuery>
        <TooltipProvider>
          <CommentCard on={{ task }} readOnly={false} comment={comment} replies={[]} files={{}} inRun={inRun} />
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: ann,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a" }],
    members: [ann, claude],
    tasks: [task],
  });
});

afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
});

/** The task as read, with how far each comment got with its agents. */
const asked = (asks: Record<string, MessageAsk[]>) =>
  queryClient.setQueryData(taskKeys.detail("acme", "t1"), {
    events: [],
    mentionedIn: [],
    mentions: [],
    waitsFor: {},
    asks,
    retryable: new Set(),
  });

const waits = (agent: string): MessageAsk => ({ agent, state: "waiting" });

describe("a message that asks an agent", () => {
  it("says whom it waits for, with Edit and Delete for its author", async () => {
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    asked({ c1: [waits("@claude"), waits("@ink")] });
    show({ author_id: "u1", body: "And red." });
    expect(screen.getByText("Waiting for @claude and @ink")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    expect(screen.getByRole("textbox", { name: "Edit your comment" })).toHaveValue("And red.");
    expect(screen.queryByText(/Waiting for/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    await vi.waitFor(() =>
      expect(post.mock.calls.map(([, body]) => (body as { changes: unknown[] }).changes[0])).toMatchObject([
        { type: "message.delete", args: { id: "c1" } },
      ]),
    );
  });

  it("says what the agent received as it works, and what is for its next run", () => {
    asked({ c1: [{ agent: "@claude", state: "received" }] });
    show({ author_id: "u1", body: "And red." });
    expect(screen.getByText("Received by @claude")).toBeInTheDocument();
    // Taken as it is: nothing to change in it now.
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
    cleanup();
    asked({
      c1: [
        { agent: "@claude", state: "received" },
        { agent: "@ink", state: "next_run" },
      ],
    });
    show({ author_id: "u1", body: "And red." });
    expect(screen.getByText("Received by @claude")).toBeInTheDocument();
    expect(screen.getByText("For @ink, once the work under way ends")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Edit" })).toBeInTheDocument();
  });

  it("goes on saying who received it once the run ended and nothing is told of it, and no longer who it waited for", async () => {
    const received: MessageAsk = { agent: "@claude", state: "received" };
    asked({ c1: [received, waits("@ink")] });
    show({ author_id: "u1", body: "And red." });
    act(() => void asked({}));
    await waitFor(() => expect(screen.queryByText(/Waiting for/)).toBeNull());
    expect(screen.getByText("Received by @claude")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
  });

  it("says so when a run took it, as it was, before the edit was saved, and sends the edit as a new message", async () => {
    const post = vi
      .spyOn(api, "post")
      .mockResolvedValueOnce({
        results: [{ warnings: ["taken: @claude had taken this comment, as it was, before this edit"] }],
      })
      .mockResolvedValue({ results: [{}] });
    asked({ c1: [waits("@claude")] });
    show({ author_id: "u1", body: "And red." });
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.change(screen.getByRole("textbox", { name: "Edit your comment" }), { target: { value: "And blue." } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(
      await screen.findByText(
        "@claude took this message as it was, before your edit was saved: the edit doesn't reach them.",
      ),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Send as a new message" }));
    await vi.waitFor(() =>
      expect(post.mock.calls.map(([, body]) => (body as { changes: unknown[] }).changes[0])).toMatchObject([
        { type: "message.update", args: { id: "c1", body: "And blue." } },
        { type: "message.create", args: { task: "t1", body: "And blue." } },
      ]),
    );
    expect(screen.queryByText(/took this message as it was/)).toBeNull();
  });

  it("says it too of the message the work under way began with", async () => {
    vi.spyOn(api, "post").mockResolvedValue({
      results: [{ warnings: ["taken: @claude had taken this comment, as it was, before this edit"] }],
    });
    asked({});
    const row = { id: "r1", thread_id: "th1", agent_id: "a1", state: "running" };
    applyEvents([{ seq: 2, type: "run.created", entity_type: "run", entity_id: "r1", data: { row } } as never], true);
    show({ author_id: "u1", body: "And red." });
    fireEvent.keyDown(screen.getByRole("button", { name: "Comment options" }), { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitem", { name: "Edit" }));
    fireEvent.change(screen.getByRole("textbox", { name: "Edit your comment" }), { target: { value: "And blue." } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/^@claude took this message as it was/)).toBeInTheDocument();
  });

  it("says nothing of an edit the server took with no warning", async () => {
    vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    asked({ c1: [waits("@claude")] });
    show({ author_id: "u1", body: "And red." });
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.change(screen.getByRole("textbox", { name: "Edit your comment" }), { target: { value: "And blue." } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledOnce());
    await new Promise((r) => setTimeout(r, 0));
    expect(screen.queryByText(/took this message as it was/)).toBeNull();
  });

  it("says nothing once no agent waits for it, and offers someone else's no Edit", () => {
    asked({});
    show({ author_id: "u1", body: "Taken." });
    expect(screen.queryByText(/Waiting for/)).toBeNull();
    cleanup();
    asked({ c1: [waits("@claude")] });
    show({ author_id: "a1", body: "Not mine." });
    expect(screen.getByText("Waiting for @claude")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
    // The owner may still delete it.
    expect(screen.getByRole("button", { name: "Delete" })).toBeInTheDocument();
  });
});

describe("an image in a comment", () => {
  const body = "Look: ![the boss](https://example.com/boss.png)";

  it("loads nothing from elsewhere in an agent's comment or a run's reply: a link with its words", () => {
    for (const run_id of [undefined, "r1"]) {
      cleanup();
      show({ body, run_id });
      expect(screen.getByRole("link", { name: "the boss" })).toHaveAttribute("href", "https://example.com/boss.png");
      expect(document.querySelector('img[src="https://example.com/boss.png"]')).toBeNull();
    }
  });

  it("shows a person's as written", () => {
    show({ body, author_id: "u1" });
    expect(document.querySelector('img[src="https://example.com/boss.png"]')).not.toBeNull();
  });
});
