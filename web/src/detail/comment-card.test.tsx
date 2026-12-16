// @vitest-environment jsdom
// A comment in the timeline (detail/comment-card.tsx): a run's reply, what
// its program said last, says so beside its author, says what it is when
// asked, and leads to the run's line in the task's runs.

import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { CommentCard } from "@/detail/comment-card";
import { TaskWork } from "@/insights/task-work";
import { WithQuery } from "@/test/query";
import type { Comment, Member, Task, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";
import { TooltipProvider } from "@/ui/tooltip";

const ann = { user_id: "u1", handle: "ann", name: "Ann", kind: "person", role: "owner" } as Member;
const claude = { user_id: "a1", handle: "claude", name: "Claude", kind: "agent", role: "member" } as Member;
const task = { id: "t1", key: "SVA-1", project_id: "p1", status_id: "s1", title: "Boss" } as Task;
const run: Run = {
  id: "r1",
  conversation_id: "c1",
  agent_id: "a1",
  task_id: "t1",
  project_id: "p1",
  state: "done",
  reason: "",
  cause_type: "assigned",
  by_agent: false,
  asked_by: "u1",
  generation: 1,
  attempt: 1,
  changes: 2,
  program: "codex",
  requested_at: 1,
  ended_at: 2,
  updated_seq: 1,
};

function load(runs: Run[] = []) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: ann,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a" }],
    members: [ann, claude],
    tasks: [task],
    runs,
  });
}

function show(over: Partial<Comment>) {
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
          <div data-task-panel>
            <TaskWork task={task} />
            <CommentCard on={{ task }} readOnly={false} comment={comment} replies={[]} files={{}} />
          </div>
        </TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );
}

/** Where the page was scrolled to: jsdom scrolls nothing. */
const scrolledTo = vi.fn();

beforeEach(() => {
  scrolledTo.mockClear();
  Element.prototype.scrollIntoView = function (this: Element) {
    scrolledTo(this);
  };
  load([run]);
});

describe("a run's reply", () => {
  it("says it is the run's reply, and what that is, naming the program", async () => {
    show({ run_id: "r1" });
    fireEvent.focus(screen.getByRole("button", { name: "Run's reply" }));
    expect(
      (await screen.findAllByText("What Codex said last when @claude's run ended. Shows the run.")).length,
    ).toBeGreaterThan(0);
  });

  it("leads to its run's line, opened", () => {
    show({ run_id: "r1" });
    fireEvent.click(screen.getByRole("button", { name: "Run's reply" }));
    const line = screen.getByRole("button", { name: "Hide the run: Ann assigned it" });
    expect(line).toHaveFocus();
    expect(scrolledTo).toHaveBeenCalledWith(line);
  });

  it("only says what it is once the run is no longer in the copy", async () => {
    load();
    show({ run_id: "r1" });
    expect(screen.queryByRole("button", { name: "Run's reply" })).toBeNull();
    fireEvent.focus(screen.getByText("Run's reply"));
    expect((await screen.findAllByText("What @claude said last when its run ended.")).length).toBeGreaterThan(0);
  });

  it("is not said of any other comment", () => {
    show({});
    expect(screen.queryByText("Run's reply")).toBeNull();
  });
});
