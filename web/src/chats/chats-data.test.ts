// @vitest-environment jsdom
// What the chat pages read and say, without drawing them: a chat's row is
// kept in `chats` and never among the tasks, however it comes (bootstrap,
// event, a fetch by its key); a chat's tasks are its hand-offs joined to the
// tasks the reader has; the outcome lines' sentences; a chat's composer
// addresses its agent alone; a run in a folder's main checkout says so.

import { renderHook, waitFor } from "@testing-library/react";
import { chatOwner, taskOwner } from "@/data/threads";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError } from "@/data/api";
import { fakeChat } from "@/test/fake-chat";
import { WithQuery } from "@/test/query";
import { applyEvent, CopyOnWrite } from "@/data/apply";
import { emptyCollections } from "@/data/collections";
import { useEnsureTasks } from "@/data/find-task";
import { clearStore, getState, loadBootstrap } from "@/data/store";
import { useChatOfTask, useChatTasks, useMainChat } from "@/chats/data";
import { failedReason, outcomeSentence } from "@/chats/outcome-line";
import { addressedAgents } from "@/detail/run-outlook";
import { buildTimeline } from "@/detail/timeline-model";
import { placeWords } from "@/insights/agents/worktree-words";
import type { FeedEvent, Member, Task, User, Workspace } from "@/types/core";
import type { Chat, Handoff, HandoffOutcome } from "@/types/chats";
import type { Run } from "@/types/runs";

const me = { user_id: "u1", role: "member", name: "Mia", kind: "person", handle: "mia" } as Member;
const bea = { user_id: "u2", role: "member", name: "Bea", kind: "person", handle: "bea" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada" } as Member;
const cody = { user_id: "a2", role: "member", name: "Cody", kind: "agent", handle: "cody" } as Member;

const chatRow = (id: string, over: Partial<Chat> = {}): Chat =>
  fakeChat({
    id,
    thread_id: `th-${id}`,
    number: Number(id.slice(1)),
    key: `C-${id.slice(1)}`,
    ...over,
  });

const taskRow = (id: string, over: Partial<Task> = {}): Task =>
  ({
    id,
    thread_id: `th-${id}`,
    key: `SVA-${id.slice(1)}`,
    title: `Task ${id}`,
    project_id: "p1",
    status_id: "s1",
    ...over,
  }) as Task;

const handoff = (id: string, taskId: string, over: Partial<Handoff> = {}): Handoff => ({
  id,
  thread_id: "th-c1",
  task_id: taskId,
  how: "created",
  created_at: Number(id.slice(1)),
  updated_seq: 1,
  ...over,
});

const ev = (seq: number, type: string, over: Partial<FeedEvent> = {}): FeedEvent => ({
  seq,
  at: seq * 1000,
  actor_id: "u1",
  change_id: `ch${seq}`,
  type,
  entity_type: type.split(".")[0] ?? "",
  entity_id: "c1",
  scope_type: "chat",
  scope_id: "c1",
  data: {},
  ...over,
});

function load(over: { tasks?: Task[]; chats?: Chat[]; handoffs?: Handoff[]; runs?: Run[] } = {}) {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Samurai vs Aliens", rank: "a" }],
    members: [me, bea, ada, cody],
    tasks: over.tasks ?? [],
    chats: over.chats ?? [],
    handoffs: over.handoffs ?? [],
    runs: over.runs ?? [],
  });
}

beforeEach(() => load());

describe("a chat's row", () => {
  it("comes in with the bootstrap among the chats", () => {
    load({ chats: [chatRow("c1")], tasks: [taskRow("t2")] });
    const { chats, tasks } = getState().collections;
    expect(Object.keys(chats)).toEqual(["c1"]);
    expect(Object.keys(tasks)).toEqual(["t2"]);
  });

  it("fetched by its key (C-7) goes to the chats, never the tasks", async () => {
    vi.spyOn(api, "get").mockImplementation(async (path: string) => {
      if (path.includes("/chats/C-7?raw=1")) return { chat: chatRow("c7") };
      throw new Error(`unexpected ${path}`);
    });
    renderHook(() => useEnsureTasks(["C-7"]), { wrapper: WithQuery });
    await waitFor(() => expect(getState().collections.chats.c7?.key).toBe("C-7"));
    expect(getState().collections.tasks.c7).toBeUndefined();
  });

  it("comes and goes with its own events", () => {
    const d = new CopyOnWrite(emptyCollections());
    applyEvent(d, ev(2, "chat.created", { data: { row: chatRow("c1") } }));
    let c = d.done();
    expect(c.chats.c1?.key).toBe("C-1");
    expect(c.tasks.c1).toBeUndefined();
    const d2 = new CopyOnWrite(c);
    applyEvent(d2, ev(3, "chat.updated", { data: { row: chatRow("c1", { agent_id: "a2" }) } }));
    c = d2.done();
    expect(c.chats.c1?.agent_id).toBe("a2");
  });
});

describe("the main chat", () => {
  it("is a project's, or with none given the reader's own, whatever other chats there are", () => {
    load({
      chats: [
        chatRow("c1", { main: false }),
        chatRow("c2"),
        chatRow("c3", { project_id: undefined, person_id: "u1" }),
        chatRow("c4", { project_id: "p2" }),
      ],
    });
    expect(renderHook(() => useMainChat("p1")).result.current?.id).toBe("c2");
    expect(renderHook(() => useMainChat()).result.current?.id).toBe("c3");
    expect(renderHook(() => useMainChat("p9")).result.current).toBeUndefined();
  });
});

afterEach(() => vi.restoreAllMocks());

describe("tasks from a chat", () => {
  it("lists the tasks the reader has, with their newest run; one the reader cannot read is left out", async () => {
    load({
      chats: [chatRow("c1")],
      tasks: [taskRow("t2"), taskRow("t4", { deleted_at: 5 })],
      handoffs: [handoff("h1", "t2"), handoff("h2", "t3"), handoff("h3", "t4")],
      runs: [
        { id: "r1", thread_id: "th-t2", state: "failed", requested_at: 1 } as Run,
        { id: "r2", thread_id: "th-t2", state: "running", requested_at: 2 } as Run,
      ],
    });
    // The task not in the copy is asked for: the reader may not read it.
    const get = vi
      .spyOn(api, "get")
      .mockRejectedValue(new ApiError(404, { code: "not_found", message: "no such task" }));
    const { result } = renderHook(() => useChatTasks(chatRow("c1")), { wrapper: WithQuery });
    expect(result.current.map((i) => [i.task.key, i.run?.state])).toEqual([["SVA-2", "running"]]);
    await waitFor(() =>
      expect(get).toHaveBeenCalledWith(expect.stringContaining("/tasks/t3?raw=1"), expect.anything()),
    );
    expect(result.current).toHaveLength(1);
  });

  it("drops a hand-off deleted", () => {
    load({ chats: [chatRow("c1")], tasks: [taskRow("t2")], handoffs: [handoff("h1", "t2")] });
    const d = new CopyOnWrite(getState().collections);
    applyEvent(d, ev(4, "handoff.deleted", { entity_id: "h1", data: { gone: true } }));
    expect(Object.keys(d.done().handoffs)).toEqual([]);
  });

  it("gives a task the chat it came from", () => {
    load({
      chats: [chatRow("c1")],
      tasks: [taskRow("t2"), taskRow("t5")],
      handoffs: [handoff("h1", "t2")],
    });
    expect(renderHook(() => useChatOfTask("t2")).result.current?.id).toBe("c1");
    expect(renderHook(() => useChatOfTask("t5")).result.current).toBeUndefined();
  });
});

describe("an outcome line", () => {
  const said = (o: Partial<HandoffOutcome>) =>
    outcomeSentence({ task: "SVA-2", title: "Arena", outcome: "done", ...o }).replace("\u0000", "SVA-2");

  it("says each outcome in a plain sentence, with who where the event says", () => {
    expect(said({ outcome: "done", by: "u2" })).toBe("SVA-2 was closed by Bea");
    expect(said({ outcome: "done" })).toBe("SVA-2 was closed");
    expect(said({ outcome: "cancelled", by: "u1" })).toBe("SVA-2 was canceled by Mia");
    expect(said({ outcome: "waiting_on_person", on: "u2" })).toBe("SVA-2 waits on Bea");
    expect(said({ outcome: "waiting_on_person" })).toBe("SVA-2 waits on a person");
    expect(said({ outcome: "waiting_on_person", on: "u2", decision: "Round or square?" })).toBe(
      "SVA-2 asks Bea: Round or square?",
    );
    expect(said({ outcome: "failed_twice", reason: "program_error" })).toBe("SVA-2 failed twice");
    expect(said({ outcome: "left_open" })).toBe("SVA-2 was left open after its run ended");
    expect(said({ outcome: "left_open", result: true })).toBe("SVA-2 was left open after its run ended, with a result");
  });

  it("names no one it does not know, never a bare @", () => {
    expect(said({ outcome: "done", by: "u404" })).toBe("SVA-2 was closed");
    expect(said({ outcome: "waiting_on_person", on: "u404" })).toBe("SVA-2 waits on a person");
  });

  it("gives a failure's reason in the app's words, or as the server wrote it", () => {
    // Two runs failing say nothing of how often a program was started: no count.
    expect(failedReason({ task: "SVA-2", title: "", outcome: "failed_twice", reason: "start_failed" })).toBe(
      "The last one: its program could not be started.",
    );
    expect(failedReason({ task: "SVA-2", title: "", outcome: "failed_twice", reason: "no_such_reason" })).toBe(
      "no_such_reason",
    );
    expect(failedReason({ task: "SVA-2", title: "", outcome: "left_open", reason: "x" })).toBe("");
  });

  it("is a card of its own in the chat's timeline, the task by its id", () => {
    const items = buildTimeline(
      { id: "c1", thread_id: "th-c1" },
      {
        events: [
          ev(5, "handoff.updated", {
            entity_id: "h1",
            data: { row: handoff("h1", "t2"), outcome: { task: "SVA-2", title: "Arena", outcome: "left_open" } },
          }),
          // An outcome taken back says nothing.
          ev(6, "handoff.updated", { entity_id: "h1", data: { row: handoff("h1", "t2") } }),
        ],
        comments: {},
        stored: { comments: {}, attachments: {}, links: {}, relations: {}, decisions: {} },
        runs: [],
        decisions: [],
      },
    );
    expect(items).toEqual([
      expect.objectContaining({
        kind: "outcome",
        taskId: "t2",
        outcome: expect.objectContaining({ outcome: "left_open" }),
      }),
    ]);
  });
});

describe("the composer in a chat", () => {
  it("addresses the chat's agent alone: another agent mentioned starts nothing", () => {
    const chat = chatRow("c1");
    const members = [me, bea, ada, cody];
    expect(
      addressedAgents({ body: "@cody have a look", task: chatOwner(chat), handTo: null, members, me: me.user_id }).map(
        (m) => m.handle,
      ),
    ).toEqual(["ada"]);
    const task = taskRow("t2");
    expect(
      addressedAgents({ body: "@cody have a look", task: taskOwner(task), handTo: null, members, me: me.user_id }).map(
        (m) => m.handle,
      ),
    ).toEqual(["cody"]);
  });
});

describe("a run in a folder's main checkout", () => {
  it("says where it ran, with no branch", () => {
    expect(placeWords({ place: { mode: "main" } })).toBe("In the main checkout of its project's folder");
  });
});
