// What the page does when the desktop app asks (shell/desktop-requests.ts):
// each request is carried out through the page's own write paths, and a
// refusal comes back to the app in the server's words.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, getState, loadBootstrap, mergeRows } from "@/data/store";
import { clearUndo } from "@/data/undo";
import { answer } from "@/shell/desktop-requests";
import type { Member, User, Workspace } from "@/types/core";
import type { Run } from "@/types/runs";

type Sent = { type: string; args: Record<string, unknown> };
let changes: Sent[] = [];

const sent = () => changes.map(({ type, args }) => ({ type, args }));

beforeEach(() => {
  changes = [];
  vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
    const batch = (body as { changes: Sent[] }).changes;
    changes.push(...batch);
    return Promise.resolve({ results: batch.map((c) => ({ key: c.type === "task.create" ? "SVA-9" : undefined })) });
  });
  clearStore();
  clearUndo();
  loadBootstrap("acme", {
    seq: 10,
    me: { user_id: "u1", role: "member" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    members: [
      { user_id: "u1", name: "Ann", handle: "ann", kind: "person" },
      { user_id: "b1", name: "Bob", handle: "bob", kind: "person" },
      { user_id: "a1", name: "Claude", handle: "claude", kind: "agent" },
    ] as Member[],
    projects: [{ id: "p1", key: "SVA", name: "Samurai", rank: "a" }],
    statuses: [{ id: "s1", project_id: "p1", name: "Todo", category: "unstarted", is_default: true, rank: "a" }],
    tasks: [{ id: "t1", thread_id: "th1", key: "SVA-5", title: "Jump feels floaty", project_id: "p1" }],
    docs: [{ id: "doc1", thread_id: "th-doc1", title: "Notes", project_id: "p1" }],
    epics: [{ id: "e1", thread_id: "th-e1", name: "Launch", project_id: "p1", rank: "a" }],
    decisions: [
      {
        id: "d1",
        thread_id: "th1",
        kind: "choice",
        question: "Which jump?",
        state: "open",
        asked_id: "u1",
        options: [{ id: "o1", decision_id: "d1", label: "Higher", rank: "a" }],
      },
    ],
    notifications: [
      { id: "n1", user_id: "u1", seq: 5, type: "replied", thread_id: "th1", entity_type: "message", entity_id: "c1" },
      {
        id: "n2",
        user_id: "u1",
        seq: 6,
        type: "mentioned",
        thread_id: "th-doc1",
        entity_type: "doc",
        entity_id: "doc1",
      },
      { id: "n3", user_id: "u1", seq: 7, type: "comment", thread_id: "th-e1", entity_type: "epic", entity_id: "e1" },
    ],
  });
});

afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
});

describe("a button pressed in the app", () => {
  it("answers the question with the option, and shows it answered", async () => {
    expect(await answer({ kind: "action", request: "pick:d1:o1" })).toEqual({ ok: true });
    expect(sent()).toEqual([{ type: "decision.pick", args: { id: "d1", option: "o1" } }]);
    expect(getState().collections.decisions.d1?.state).toBe("picked");
  });

  it("replies in the thread the item was said in, or on its page or its epic", async () => {
    expect(await answer({ kind: "action", request: "reply:n1", text: "On it" })).toEqual({ ok: true });
    expect(await answer({ kind: "action", request: "reply:n2", text: "Agreed" })).toEqual({ ok: true });
    expect(await answer({ kind: "action", request: "reply:n3", text: "Thursday" })).toEqual({ ok: true });
    expect(sent()).toEqual([
      { type: "message.create", args: { parent: "c1", body: "On it" } },
      { type: "message.create", args: { doc: "doc1", body: "Agreed" } },
      { type: "message.create", args: { epic: "e1", body: "Thursday" } },
    ]);
  });

  it("marks the item read", async () => {
    expect(await answer({ kind: "action", request: "read:n1" })).toEqual({ ok: true });
    expect(sent()).toEqual([{ type: "notification.read", args: { ids: ["n1"] } }]);
    expect(getState().collections.notifications.n1?.read_at).toBeTruthy();
  });

  it("asks an open run to stop, as the task page's Stop does, and nothing else", async () => {
    mergeRows("runs", [
      { id: "r1", agent_id: "a1", thread_id: "th1", state: "running", requested_at: 1, updated_seq: 1 },
      { id: "r2", agent_id: "a1", thread_id: "th1", state: "done", requested_at: 1, updated_seq: 1 },
      { id: "r3", agent_id: "a1", thread_id: "th9", state: "running", requested_at: 1, updated_seq: 1 },
    ] as Run[]);
    expect(await answer({ kind: "action", request: "stop:r1" })).toEqual({ ok: true });
    for (const id of ["r2", "r3", "gone"])
      expect(await answer({ kind: "action", request: `stop:${id}` })).toMatchObject({ ok: false });
    expect(sent()).toEqual([{ type: "run.stop", args: { id: "r1" } }]);
  });

  it("is refused for what is not here, and for an empty reply", async () => {
    expect(await answer({ kind: "action", request: "pick:gone:o1" })).toMatchObject({ ok: false });
    expect(await answer({ kind: "action", request: "reply:n1", text: " " })).toMatchObject({ ok: false });
    expect(await answer({ kind: "action", request: "rename:n1" })).toMatchObject({ ok: false });
    expect(sent()).toEqual([]);
  });
});

describe("quick capture", () => {
  it("creates a task in the project, and says where it is", async () => {
    const outcome = await answer({
      kind: "capture",
      project: "SVA",
      what: "task",
      title: "Fix the jump",
      body: "Too floaty",
    });
    expect(outcome).toEqual({ ok: true, path: "/acme/task/SVA-9" });
    expect(sent()).toEqual([
      {
        type: "task.create",
        args: expect.objectContaining({ project: "p1", title: "Fix the jump", description: "Too floaty" }),
      },
    ]);
  });

  it("creates a page, in a project or in the workspace", async () => {
    const outcome = await answer({ kind: "capture", project: null, what: "page", title: "Notes", body: "# Hi" });
    const id = sent()[0]?.args.id;
    expect(outcome).toEqual({ ok: true, path: `/acme/docs/${String(id)}` });
    expect(sent()).toEqual([{ type: "doc.create", args: { id, title: "Notes", markdown: "# Hi" } }]);
  });

  it("refuses a task without a project", async () => {
    expect(await answer({ kind: "capture", project: null, what: "task", title: "Fix", body: "" })).toMatchObject({
      ok: false,
    });
  });
});
