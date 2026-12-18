// @vitest-environment jsdom
// A merge approval (decisions/merge-approval.tsx), a decision of its own
// kind (runners design v3.2, 2.7): what it merges, Merge or Don't merge to
// a person who may change the task, never to an agent; No longer needed to
// whom it was asked of; what the answer did, busy included; expired after a
// day; and the merge it queued, as it stands.

import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { DecisionBlock } from "@/decisions/decision-block";
import { type FakeServer, fakeServer, refuse } from "@/test/fake-server";
import { WithQuery } from "@/test/query";
import type { Decision, Member, Task, User, Workspace } from "@/types/core";
import type { Chat } from "@/types/chats";
import type { Operation } from "@/types/worktrees";
import { TooltipProvider } from "@/ui/tooltip";

const CHANGES = "/api/v1/w/acme/changes?events=1";
const now = Date.now();
const ann = { user_id: "u1", role: "admin", name: "Ann", kind: "person", handle: "ann" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada" } as Member;
const task = { id: "t1", thread_id: "th1", key: "SVA-12", project_id: "p1", status_id: "s1", title: "Boss" } as Task;
const chat = { id: "c1", thread_id: "thc", key: "C-1", project_id: "p1", title: "Plan", created_by: "u1" } as Chat;
let server: FakeServer;

const decision = (over: Partial<Decision> = {}): Decision => ({
  id: "d1",
  thread_id: "thc",
  kind: "merge",
  question: "",
  state: "open",
  asked_id: "u1",
  rank: "a",
  created_by: "a1",
  created_at: now - 60_000,
  updated_at: now - 60_000,
  updated_seq: 1,
  merge: { task_key: "SVA-12", branch: "quadit/SVA-12-boss", head: "0123456789abcdef", base: "main", may_push: true },
  ...over,
});

beforeEach(() => {
  server = fakeServer();
});

afterEach(() => cleanup());

function show(d: Decision, me: Member = ann, operations: Operation[] = []) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: me.user_id } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Game", rank: "a" }],
    members: [ann, ada],
    tasks: [task],
    chats: [chat],
    decisions: [d],
    operations,
  });
  render(
    <MemoryRouter>
      <TooltipProvider>
        <DecisionBlock decision={d} />
      </TooltipProvider>
    </MemoryRouter>,
    { wrapper: WithQuery },
  );
}

/** The changes sent, answered with `answer`. */
function changes(answer: unknown = { results: [{}] }) {
  const sent: unknown[] = [];
  server.post(CHANGES, (body: { changes: unknown[] }) => {
    sent.push(...body.changes);
    return answer;
  });
  return sent;
}

describe("a merge approval", () => {
  it("says what it merges, and answers yes as its own change", async () => {
    show(decision());
    expect(screen.getByRole("article", { name: "Merge SVA-12?" })).toBeInTheDocument();
    expect(
      screen.getByText(/^Merge quadit\/SVA-12-boss at 0123456789 into main and push main to origin$/),
    ).toBeInTheDocument();
    const sent = changes();
    fireEvent.click(screen.getByRole("button", { name: "Merge" }));
    await waitFor(() =>
      expect(sent).toEqual([
        expect.objectContaining({ type: "decision.merge.pick", args: { id: "d1", answer: "yes" } }),
      ]),
    );
  });

  it("says nothing of a merge of another project's task, as the server tells it, and offers no answer here", () => {
    show(decision({ merge: { task_key: "", branch: "", head: "", base: "", may_push: false } }));
    expect(screen.getByRole("article", { name: "Merge a task of another project?" })).toBeInTheDocument();
    expect(screen.queryByText(/^Merge .* into/)).toBeNull();
    expect(screen.queryByRole("button", { name: "Merge" })).toBeNull();
    expect(screen.getByText(/^A person who may change that task answers it/)).toBeInTheDocument();
  });

  it("answers no, and closes it as no longer needed", async () => {
    show(decision());
    const sent = changes();
    fireEvent.click(screen.getByRole("button", { name: "Don't merge" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "No longer needed" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "No longer needed" }));
    await waitFor(() =>
      expect(sent).toEqual([
        expect.objectContaining({ type: "decision.merge.pick", args: { id: "d1", answer: "no" } }),
        expect.objectContaining({ type: "decision.merge.close", args: { id: "d1" } }),
      ]),
    );
  });

  it("says why it cannot merge now when the tree is busy, an unresolved merge named", async () => {
    show(decision());
    server.post(CHANGES, refuse(409, "busy", "tree_busy", { reason: "merge_unresolved" }));
    fireEvent.click(screen.getByRole("button", { name: "Merge" }));
    expect(
      await screen.findByText(/^Not now: an earlier merge into this checkout was interrupted/),
    ).toBeInTheDocument();
  });

  it("offers an agent nothing to answer", () => {
    show(decision(), ada);
    expect(screen.queryByRole("button", { name: "Merge" })).toBeNull();
    expect(screen.queryByRole("button", { name: "No longer needed" })).toBeNull();
    expect(screen.getByText("A person who may change SVA-12 and read this chat answers it.")).toBeInTheDocument();
  });

  it("can no longer be answered a day after it was asked", () => {
    show(decision({ created_at: now - 25 * 3_600_000 }));
    expect(screen.getByText(/^Asked more than a day ago: it can no longer be answered/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Merge" })).toBeNull();
  });

  it("says what the answer did, and the merge it queued as it stands", () => {
    const d = decision({
      state: "picked",
      outcome: "approved",
      decided_by: "u1",
      decided_at: now,
      merge: { ...decision().merge!, answer: "queued", operation_id: "o1" },
    });
    show(d, ann, [
      {
        id: "o1",
        kind: "merge",
        origin: "approval",
        worktree_id: "w1",
        decision_id: "d1",
        state: "done",
        outcome: "merged_pushed",
        created_at: now,
        updated_seq: 2,
      },
    ]);
    expect(screen.getByText("Approved")).toBeInTheDocument();
    expect(screen.getByText("Approved: the merge is queued.")).toBeInTheDocument();
    expect(screen.getByText("Merged into main and pushed to origin")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Merge" })).toBeNull();
  });

  it("says a tuple that changed since it was asked", () => {
    show(
      decision({
        state: "picked",
        outcome: "approved",
        decided_by: "u1",
        merge: { ...decision().merge!, answer: "changed_since" },
      }),
    );
    expect(screen.getByText(/the work changed since it was asked: not merged/)).toBeInTheDocument();
  });
});
