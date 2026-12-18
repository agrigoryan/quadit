// @vitest-environment jsdom
// The comment box of a task (detail/composer.tsx): the same paperclip, @ and
// send arrow as a page's comment box, beside its own "hand to"; @ starts a
// mention where the cursor is, and the arrow or Cmd/Ctrl+Enter sends. Its
// menu starts an agent's session on the task afresh, when one has
// run there and none of it is open.

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { taskOwner } from "@/data/threads";
import userEvent from "@testing-library/user-event";
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearStore, loadBootstrap, mergeRows } from "@/data/store";
import type { Run } from "@/types/runs";
import type { Member, Task, User, Workspace } from "@/types/core";
import { editDraft, EMPTY_DRAFT } from "@/detail/comment-actions";
import { Composer } from "@/detail/composer";
import { WithQuery } from "@/test/query";
import { TooltipProvider } from "@/ui/tooltip";

const sent = vi.hoisted(() => vi.fn());
vi.mock("@/detail/comment-actions", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/detail/comment-actions")>()),
  createComment: sent,
}));

beforeAll(() => {
  // The mention list keeps its highlight in view; jsdom scrolls nothing.
  Element.prototype.scrollIntoView = vi.fn();
});

const me = { user_id: "u1", role: "member", name: "Me", kind: "person", handle: "me" } as Member;
const ana = { user_id: "u2", role: "member", name: "Ana Lee", kind: "person", handle: "ana" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada" } as Member;
const task = {
  id: "t1",
  thread_id: "th1",
  key: "SVA-1",
  title: "Paint the fence",
  project_id: "p1",
  status_id: "s1",
} as Task;

beforeEach(() => {
  sent.mockClear();
  // A draft outlives its box, as it does when the panel closes.
  editDraft(task.id, () => EMPTY_DRAFT);
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Samurai vs Aliens", rank: "a" }],
    members: [me, ana, ada],
    tasks: [task],
  });
});

function show() {
  render(
    <WithQuery>
      <TooltipProvider>
        <Composer task={taskOwner(task)} />
      </TooltipProvider>
    </WithQuery>,
  );
  return screen.getByRole("textbox", { name: "New comment" });
}

describe("a task's comment box", () => {
  it("has the paperclip, @ and the send arrow beside the hand to", () => {
    show();
    expect(screen.getByRole("button", { name: "Then hand to…" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Attach files" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Mention a person, task or page" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
  });

  it("starts a mention where the cursor is with the @ button", async () => {
    const user = userEvent.setup();
    const box = show();
    await user.type(box, "Ask");
    await user.click(screen.getByRole("button", { name: "Mention a person, task or page" }));
    expect(box).toHaveValue("Ask @");
    expect(box).toHaveFocus();
    await user.click(await screen.findByRole("option", { name: /Ana Lee/ }));
    expect(box).toHaveValue("Ask @ana ");
  });

  it("sends with the arrow, and with Ctrl+Enter", async () => {
    const user = userEvent.setup();
    const box = show();
    await user.type(box, "Done");
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(sent).toHaveBeenLastCalledWith(expect.objectContaining({ on: { task }, body: "Done" }));
    expect(box).toHaveValue("");
    await user.type(box, "Again");
    await user.keyboard("{Control>}{Enter}{/Control}");
    expect(sent).toHaveBeenLastCalledWith(expect.objectContaining({ on: { task }, body: "Again" }));
  });
});

describe("a new session from the comment box", () => {
  const ran = (state: Run["state"]) =>
    ({ id: `r-${state}`, session_id: "v1", agent_id: "a1", thread_id: "th1", state, requested_at: 1 }) as Run;

  it("is offered for an agent that ran here with nothing open, and says what it does first", async () => {
    const post = vi.spyOn(api, "post").mockResolvedValue({ results: [{}] });
    mergeRows("runs", [ran("done")]);
    show();
    fireEvent.pointerDown(screen.getByRole("button", { name: "More options" }), { button: 0, ctrlKey: false });
    fireEvent.click(await screen.findByRole("menuitem", { name: "New session of @ada…" }));
    const dialog = await screen.findByRole("dialog", { name: "Start a new session of @ada?" });
    expect(within(dialog).getByText(/SVA-1 starts its program afresh/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Start new session" }));
    await waitFor(() =>
      expect(post.mock.calls.map(([, body]) => (body as { changes: unknown[] }).changes[0])).toMatchObject([
        { type: "session.fresh", args: { task: "t1", agent: "a1" } },
      ]),
    );
  });

  it("is not offered while the agent's run is open, nor before it ran here", () => {
    show();
    expect(screen.queryByRole("button", { name: "More options" })).toBeNull();
    mergeRows("runs", [ran("done"), ran("running")]);
    expect(screen.queryByRole("button", { name: "More options" })).toBeNull();
  });
});
