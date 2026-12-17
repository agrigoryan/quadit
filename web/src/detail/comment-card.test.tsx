// @vitest-environment jsdom
// A comment in the timeline (detail/comment-card.tsx): a run's reply shown
// on its own, whose run is older than the copy keeps, says so beside its
// author and what that is when asked; inside its run's block it needs no
// mark. A comment that waits for an agent's run says for whom, with Edit
// and Delete, until a run takes it.

import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { queryClient } from "@/data/query";
import { clearStore, loadBootstrap } from "@/data/store";
import { taskKeys } from "@/data/task-detail";
import { CommentCard } from "@/detail/comment-card";
import { WithQuery } from "@/test/query";
import type { Comment, Member, Task, User, Workspace } from "@/types/core";
import { TooltipProvider } from "@/ui/tooltip";

const ann = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member;
const claude = { user_id: "a1", handle: "claude", name: "Claude", kind: "agent", role: "member" } as Member;
const task = { id: "t1", key: "SVA-1", project_id: "p1", status_id: "s1", title: "Boss" } as Task;

function show(over: Partial<Comment>, inRun = false) {
  const comment: Comment = {
    id: "c1",
    task_id: "t1",
    subject_type: "task",
    subject_id: "t1",
    kind: "comment",
    author_id: "a1",
    body: "I changed the boss's health.",
    created_at: 1,
    ...over,
  } as Comment;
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

/** The task as read, with what each comment waits for. */
const queued = (queuedFor: Record<string, string[]>) =>
  queryClient.setQueryData(taskKeys.detail("acme", "t1"), {
    events: [],
    mentionedIn: [],
    mentions: [],
    waitsFor: {},
    queuedFor,
    retryable: new Set(),
  });

describe("a queued message", () => {
  it("says whom it waits for, with Edit and Delete for its author", async () => {
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    queued({ c1: ["@claude", "@ink"] });
    show({ author_id: "u1", body: "And red." });
    expect(screen.getByText("Queued for @claude and @ink")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    expect(screen.getByRole("textbox", { name: "Edit your comment" })).toHaveValue("And red.");
    expect(screen.queryByText(/Queued for/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    await vi.waitFor(() =>
      expect(post.mock.calls.map(([, body]) => (body as { changes: unknown[] }).changes[0])).toMatchObject([
        { type: "comment.delete", args: { id: "c1" } },
      ]),
    );
  });

  it("says so when a run took it, as it was, before the edit was saved, and sends the edit as a new message", async () => {
    const post = vi
      .spyOn(api, "post")
      .mockResolvedValueOnce({
        results: [{ warnings: ["taken: @claude had taken this comment, as it was, before this edit"] }],
      })
      .mockResolvedValue({ results: [{}] });
    queued({ c1: ["@claude"] });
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
        { type: "comment.update", args: { id: "c1", body: "And blue." } },
        { type: "comment.create", args: { task: "t1", body: "And blue." } },
      ]),
    );
    expect(screen.queryByText(/took this message as it was/)).toBeNull();
  });

  it("says nothing of an edit the server took with no warning", async () => {
    vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    queued({ c1: ["@claude"] });
    show({ author_id: "u1", body: "And red." });
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.change(screen.getByRole("textbox", { name: "Edit your comment" }), { target: { value: "And blue." } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await vi.waitFor(() => expect(api.post).toHaveBeenCalledOnce());
    await new Promise((r) => setTimeout(r, 0));
    expect(screen.queryByText(/took this message as it was/)).toBeNull();
  });

  it("says nothing once no agent waits for it, and offers someone else's no Edit", () => {
    queued({});
    show({ author_id: "u1", body: "Taken." });
    expect(screen.queryByText(/Queued for/)).toBeNull();
    cleanup();
    queued({ c1: ["@claude"] });
    show({ author_id: "a1", body: "Not mine." });
    expect(screen.getByText("Queued for @claude")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
    // The owner may still delete it.
    expect(screen.getByRole("button", { name: "Delete" })).toBeInTheDocument();
  });
});

describe("a run's reply", () => {
  it("says it is a run's reply, and what that is when asked", async () => {
    show({ run_id: "r1" });
    expect(screen.queryByRole("button", { name: "Run's reply" })).toBeNull();
    fireEvent.focus(screen.getByText("Run's reply"));
    expect((await screen.findAllByText("What @claude said last when its run ended.")).length).toBeGreaterThan(0);
  });

  it("needs no mark inside its run's block", () => {
    show({ run_id: "r1" }, true);
    expect(screen.getByText("I changed the boss's health.")).toBeInTheDocument();
    expect(screen.queryByText("Run's reply")).toBeNull();
  });

  it("is not said of any other comment", () => {
    show({});
    expect(screen.queryByText("Run's reply")).toBeNull();
  });
});

describe("an image in a comment", () => {
  const body = "Look: ![the boss](https://example.com/boss.png) ![ours](/f/0190a/boss.png)";

  it("loads nothing from elsewhere in an agent's comment or a run's reply: a link with its words", () => {
    for (const run_id of [undefined, "r1"]) {
      cleanup();
      show({ body, run_id });
      expect(screen.getByRole("link", { name: "the boss" })).toHaveAttribute("href", "https://example.com/boss.png");
      expect(document.querySelector('img[src="https://example.com/boss.png"]')).toBeNull();
      expect(document.querySelector('img[alt="ours"]')).toHaveAttribute("src", `${location.origin}/f/0190a/boss.png`);
    }
  });

  it("shows a person's as written", () => {
    show({ body, author_id: "u1" });
    expect(document.querySelector('img[src="https://example.com/boss.png"]')).not.toBeNull();
  });
});
