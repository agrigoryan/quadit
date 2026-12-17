// @vitest-environment jsdom
// A comment in the timeline (detail/comment-card.tsx): a run's reply shown
// on its own, whose run is older than the copy keeps, says so beside its
// author and what that is when asked; inside its run's block it needs no
// mark.

import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { beforeEach, describe, expect, it } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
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
