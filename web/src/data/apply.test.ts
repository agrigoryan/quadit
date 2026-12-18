// How one feed event changes the browser's copy (data/apply.ts).

import { describe, expect, it } from "vitest";
import { applyEvent, CopyOnWrite } from "@/data/apply";
import { type AnyRow, type Collections, emptyCollections } from "@/data/collections";
import type { FeedEvent } from "@/types/core";

const event = (seq: number, over: Partial<FeedEvent>): FeedEvent => ({
  seq,
  at: 1000 + seq,
  actor_id: "u1",
  change_id: `c${seq}`,
  type: "task.updated",
  entity_type: "task",
  entity_id: "t1",
  scope_type: "",
  scope_id: "",
  data: {},
  ...over,
});

/** Collections holding the given rows, keyed by id. */
function withRows(rows: Partial<Record<keyof Collections, AnyRow[]>>): Collections {
  const c = emptyCollections() as unknown as Record<string, Record<string, AnyRow>>;
  for (const [name, list] of Object.entries(rows)) {
    for (const row of list) (c[name] as Record<string, AnyRow>)[String(row.id ?? row.user_id)] = row;
  }
  return c as unknown as Collections;
}

function apply(c: Collections, ...events: FeedEvent[]): Collections {
  const d = new CopyOnWrite(c);
  for (const ev of events) applyEvent(d, ev);
  return d.done();
}

describe("applyEvent", () => {
  it("puts the row an event carries, replacing the old copy whole", () => {
    const c = withRows({ tasks: [{ id: "t1", title: "old", description: "stale" }] });
    const next = apply(c, event(5, { data: { row: { id: "t1", title: "new" } } }));
    expect(next.tasks.t1).toEqual({ id: "t1", title: "new" });
  });

  it("puts the question a decision.closed event carries, as for one picked", () => {
    const c = withRows({ decisions: [{ id: "d1", state: "sent_back", outcome: "none", outcome_note: "Neither" }] });
    const row = { id: "d1", state: "not_needed", outcome_note: "Neither", decided_by: "u2", updated_seq: 9 };
    const next = apply(
      c,
      event(9, { type: "decision.closed", entity_type: "decision", entity_id: "d1", data: { row } }),
    );
    expect(next.decisions.d1).toEqual(row);
  });

  it("puts a member under its user id", () => {
    const next = apply(
      emptyCollections(),
      event(5, { entity_type: "member", entity_id: "m9", data: { row: { user_id: "u7", role: "admin" } } }),
    );
    expect(Object.keys(next.members)).toEqual(["u7"]);
  });

  it("patches the changed fields, and a null clears a field", () => {
    const c = withRows({ tasks: [{ id: "t1", title: "a", priority: 1, due: "2026-01-01", updated_seq: 3 }] });
    const next = apply(
      c,
      event(7, { data: { changes: { priority: { from: 1, to: 3 }, due: { from: "2026-01-01", to: null } } } }),
    );
    expect(next.tasks.t1).toEqual({ id: "t1", title: "a", priority: 3, updated_at: 1007, updated_seq: 7 });
    expect(next.tasks.t1).not.toHaveProperty("due");
  });

  it("does not create a row from a change to a row it does not have", () => {
    const next = apply(emptyCollections(), event(7, { data: { changes: { title: { from: "a", to: "b" } } } }));
    expect(next.tasks).toEqual({});
  });

  it("drops a row that is gone", () => {
    const c = withRows({ tasks: [{ id: "t1" }, { id: "t2" }] });
    const next = apply(c, event(8, { data: { gone: true } }));
    expect(Object.keys(next.tasks)).toEqual(["t2"]);
  });

  it("patches every row a batch names in ids, and only those", () => {
    const c = withRows({
      tasks: [
        { id: "t1", status_id: "a" },
        { id: "t2", status_id: "a" },
        { id: "t3", status_id: "a" },
      ],
    });
    const next = apply(
      c,
      event(9, { entity_id: "", data: { ids: ["t1", "t3"], changes: { status_id: { from: "a", to: "b" } } } }),
    );
    expect([next.tasks.t1?.status_id, next.tasks.t2?.status_id, next.tasks.t3?.status_id]).toEqual(["b", "a", "b"]);
  });

  it("keys a watcher by user and subject, from the event's audience when the data names no user", () => {
    const c = emptyCollections();
    c.watchers = {
      "u2:t1": { user_id: "u2", subject_id: "t1" } as never,
      "u3:t1": { user_id: "u3", subject_id: "t1" } as never,
    };
    const next = apply(c, event(4, { entity_type: "watcher", audience_id: "u2", data: { gone: true } }));
    expect(Object.keys(next.watchers)).toEqual(["u3:t1"]);
    const again = apply(next, event(5, { entity_type: "watcher", data: { user_id: "u3", gone: true } }));
    expect(again.watchers).toEqual({});
  });

  it("changes nothing more when the same event is applied twice", () => {
    const c = withRows({ tasks: [{ id: "t1", title: "a", updated_seq: 1 }, { id: "t2" }] });
    const events = [
      event(2, { data: { changes: { title: { from: "a", to: "b" } } } }),
      event(3, { entity_id: "t2", data: { gone: true } }),
      event(4, { entity_id: "t5", data: { row: { id: "t5", title: "new" } } }),
    ];
    const once = apply(c, ...events);
    expect(apply(once, ...events)).toEqual(once);
  });

  it("touches only the rows the `only` filter lets through", () => {
    const c = withRows({
      tasks: [
        { id: "t1", status_id: "a" },
        { id: "t2", status_id: "a" },
      ],
    });
    const d = new CopyOnWrite(c);
    const batch = event(9, { data: { ids: ["t1", "t2"], changes: { status_id: { from: "a", to: "b" } } } });
    applyEvent(d, batch, (collection, key) => collection === "tasks" && key === "t2");
    applyEvent(d, event(10, { entity_id: "t1", data: { gone: true } }), () => false);
    const next = d.done();
    expect(next.tasks.t1?.status_id).toBe("a");
    expect(next.tasks.t2?.status_id).toBe("b");
  });

  it("leaves the collections it did not touch as the same objects", () => {
    const c = withRows({ tasks: [{ id: "t1" }], messages: [{ id: "k1" }] });
    const next = apply(c, event(3, { data: { gone: true } }));
    expect(next.messages).toBe(c.messages);
    expect(next.tasks).not.toBe(c.tasks);
    expect(c.tasks.t1).toBeDefined();
  });
});

describe("applyEvent on task.related", () => {
  // OPS-1 blocks SVA-1: the relation's own event is OPS-1's; task.related is SVA-1's (t1).
  const related = (seq: number, data: Record<string, unknown>) =>
    event(seq, {
      type: "task.related",
      entity_id: "t1",
      data: { id: "t1", key: "SVA-1", relation: "r1", type: "blocks", ...data },
    });
  const own = event(10, {
    type: "relation.created",
    entity_type: "relation",
    entity_id: "r1",
    data: {
      key: "OPS-1",
      other_key: "SVA-1",
      row: { id: "r1", task_id: "o1", related_task_id: "t1", type: "blocks", created_by: "u1", created_at: 1010 },
    },
  });

  it("adds the relation for a reader of this end alone, the far end blank as /list/relations gives it", () => {
    const next = apply(emptyCollections(), related(11, { removed: false }));
    expect(next.relations.r1).toEqual({
      id: "r1",
      task_id: "",
      related_task_id: "t1",
      type: "blocks",
      created_by: "u1",
      created_at: 1011,
    });
  });

  it("drops the relation when it was taken away", () => {
    const c = withRows({ relations: [{ id: "r1", task_id: "", related_task_id: "t1", type: "blocks" }, { id: "r2" }] });
    const next = apply(c, related(12, { removed: true }));
    expect(Object.keys(next.relations)).toEqual(["r2"]);
  });

  it("keeps the whole row a full reader got from the relation's own event: not doubled, not blanked", () => {
    const next = apply(emptyCollections(), own, related(11, { removed: false, other_id: "o1", other_key: "OPS-1" }));
    expect(next.relations).toEqual({ r1: own.data.row });
  });

  it("names the far end when the event does, even without the relation's own event", () => {
    const next = apply(emptyCollections(), related(11, { removed: false, other_id: "o1", other_key: "OPS-1" }));
    expect(next.relations.r1).toMatchObject({ task_id: "o1", related_task_id: "t1" });
  });

  it("leaves the task itself as it was", () => {
    const c = withRows({ tasks: [{ id: "t1", title: "a" }] });
    const next = apply(c, related(11, { removed: false }));
    expect(next.tasks).toBe(c.tasks);
  });
});

describe("applyEvent on a restore from the trash", () => {
  const restore = (row: AnyRow, over: Partial<FeedEvent> = {}) =>
    event(20, {
      entity_id: String(row.id),
      data: { id: row.id, changes: { deleted_at: { from: 5, to: 0 } }, restored: true, row },
      ...over,
    });

  it("adds a task the copy did not hold, as the trash is not in it", () => {
    const next = apply(emptyCollections(), restore({ id: "t1", title: "Back", updated_seq: 20 }));
    expect(next.tasks.t1).toEqual({ id: "t1", title: "Back", updated_seq: 20 });
  });

  it("replaces a task the copy held with the row as restored", () => {
    const c = withRows({ tasks: [{ id: "t1", title: "old", deleted_at: 5 }] });
    const next = apply(c, restore({ id: "t1", title: "Back" }));
    expect(next.tasks.t1).toEqual({ id: "t1", title: "Back" });
  });

  it("adds each page of a page restored with the pages under it", () => {
    const page = (id: string, parent?: string) =>
      restore(
        { id, title: id, ...(parent ? { parent_id: parent } : {}) },
        { type: "doc.restored", entity_type: "doc" },
      );
    const next = apply(emptyCollections(), page("d1"), page("d2", "d1"));
    expect(Object.keys(next.docs).sort()).toEqual(["d1", "d2"]);
  });
});

describe("applyEvent on a task moved to another project", () => {
  const moved = event(7, {
    data: {
      id: "t1",
      from_project_id: "p1",
      changes: { project_id: { from: "p1", to: "p2" }, key: { from: "SVA-1", to: "OPS-1" } },
    },
  });
  const out = event(8, { type: "task.moved_out", project_id: "p1", data: { id: "t1", gone: true, key: "SVA-1" } });
  const held = withRows({ tasks: [{ id: "t1", project_id: "p1", key: "SVA-1", title: "Boss" }] });

  it("drops it for a reader of the old project alone, whose links to it would lead nowhere", () => {
    expect(apply(held, out).tasks.t1).toBeUndefined();
  });

  it("keeps it, where it went, for a reader of both", () => {
    expect(apply(held, moved, out).tasks.t1).toMatchObject({ project_id: "p2", key: "OPS-1" });
  });

  it("brings nothing to a reader of the new project alone, who sees it after a reload", () => {
    expect(apply(withRows({}), moved, out).tasks.t1).toBeUndefined();
  });

  const hanging = {
    runs: [
      { id: "r1", task_id: "t1" },
      { id: "r2", task_id: "t2" },
    ],
    links: [
      { id: "l1", task_id: "t1" },
      { id: "l2", task_id: "t2" },
    ],
    worktrees: [
      { id: "w1", task_id: "t1" },
      { id: "w2", task_id: "t2" },
    ],
  };

  it("takes its runs, links and worktrees with it for a reader of the old project alone", () => {
    const next = apply(withRows({ ...hanging, tasks: [{ id: "t1", project_id: "p1" }] }), out);
    expect([Object.keys(next.runs), Object.keys(next.links), Object.keys(next.worktrees)]).toEqual([
      ["r2"],
      ["l2"],
      ["w2"],
    ]);
  });

  it("keeps its runs, links and worktrees for a reader of both", () => {
    const next = apply(withRows({ ...hanging, tasks: [{ id: "t1", project_id: "p1" }] }), moved, out);
    expect(Object.keys(next.runs).sort()).toEqual(["r1", "r2"]);
    expect(Object.keys(next.worktrees).sort()).toEqual(["w1", "w2"]);
  });

  it("takes them with a task gone for good", () => {
    const purged = event(9, { type: "task.deleted", data: { id: "t1", gone: true } });
    const next = apply(withRows({ ...hanging, tasks: [{ id: "t1", project_id: "p1" }] }), purged);
    expect(next.tasks.t1).toBeUndefined();
    expect([Object.keys(next.runs), Object.keys(next.links), Object.keys(next.worktrees)]).toEqual([
      ["r2"],
      ["l2"],
      ["w2"],
    ]);
  });
});

describe("the rows of tasks that leave, in one batch", () => {
  const runOf = (seq: number, id: string, task: string) =>
    event(seq, { type: "run.updated", entity_type: "run", entity_id: id, data: { row: { id, task_id: task } } });
  const gone = (seq: number, task: string) =>
    event(seq, { type: "task.deleted", entity_id: task, data: { id: task, gone: true } });

  it("drops each task's rows once, and keeps a row put after its task left, as the events come", () => {
    const c = withRows({
      tasks: [
        { id: "t1", project_id: "p1" },
        { id: "t2", project_id: "p1" },
      ],
      runs: [
        { id: "r1", task_id: "t1" },
        { id: "r2", task_id: "t2" },
        { id: "r3", task_id: "t3" },
      ],
    });
    const next = apply(c, gone(1, "t1"), gone(2, "t2"), runOf(3, "r4", "t1"));
    expect(Object.keys(next.runs).sort()).toEqual(["r3", "r4"]);
  });

  it("drops what a task got between two leavings", () => {
    const c = withRows({ tasks: [{ id: "t1", project_id: "p1" }], runs: [{ id: "r1", task_id: "t1" }] });
    const next = apply(c, gone(1, "t1"), runOf(2, "r2", "t1"), gone(3, "t1"));
    expect(next.runs).toEqual({});
  });
});

describe("applyEvent on a worktree, an operation and a source", () => {
  const told = (seq: number, entity: string, row: AnyRow) =>
    event(seq, { type: `${entity}.updated`, entity_type: entity, entity_id: String(row.id), data: { row } });

  it("puts a tree's row, and keeps it once ended: it is the task's history", () => {
    const live = apply(emptyCollections(), told(1, "worktree", { id: "w1", task_id: "t1", ahead: 2, end_state: "" }));
    expect(live.worktrees.w1).toMatchObject({ ahead: 2 });
    expect(
      apply(live, told(2, "worktree", { id: "w1", task_id: "t1", end_state: "removed" })).worktrees.w1,
    ).toMatchObject({
      end_state: "removed",
    });
  });

  it("files an operation with its task, and it leaves with it", () => {
    const c = apply(emptyCollections(), told(1, "operation", { id: "o1", task_id: "t1", state: "queued" }));
    expect(c.operations.o1).toMatchObject({ state: "queued" });
    const gone = event(2, { type: "task.deleted", entity_id: "t1", data: { id: "t1", gone: true } });
    expect(apply(c, gone).operations).toEqual({});
  });

  it("puts a project's source, and drops it once retired", () => {
    const c = apply(emptyCollections(), told(1, "project_source", { id: "s1", project_id: "p1", rev: 1 }));
    expect(c.project_sources.s1).toMatchObject({ rev: 1 });
    expect(apply(c, told(2, "project_source", { id: "s1", project_id: "p1", retired_at: 9 })).project_sources).toEqual(
      {},
    );
  });
});
