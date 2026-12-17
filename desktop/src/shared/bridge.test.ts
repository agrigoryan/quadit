import { describe, expect, it } from "vitest";
import { computerRequestOf, notificationOf, outcomeOf, summaryOf, waitsOnYou } from "@/shared/bridge";

const action = (extra: Record<string, unknown> = {}) => ({ label: "Ship it", request: "pick:d1:o1", ...extra });

const summary = (extra: Record<string, unknown> = {}) => ({
  workspace: { id: "w1", slug: "acme", name: "Acme" },
  waiting: [{ title: "Ship?", detail: "SVA-1", path: "/acme/t/SVA-1", actions: [action()] }],
  agents: [{ id: "u2", handle: "claude", name: "Claude", state: "working", detail: "SVA-2", path: "/acme" }],
  projects: [{ key: "SVA", name: "Service" }],
  ...extra,
});

describe("notificationOf with actions and a reply", () => {
  const note = { title: "Ship?", body: "Bea asks", path: "/acme" };

  it("keeps up to three actions and a reply, labels cut short", () => {
    expect(
      notificationOf({
        ...note,
        actions: [action({ label: "x".repeat(100) }), action(), action()],
        reply: { placeholder: "Reply", request: "reply:i1" },
      }),
    ).toEqual({
      ...note,
      actions: [{ label: "x".repeat(40), request: "pick:d1:o1" }, action(), action()],
      reply: { placeholder: "Reply", request: "reply:i1" },
    });
  });

  it("keeps the first three actions of more", () => {
    expect(
      notificationOf({ ...note, actions: [action(), action(), action(), action({ label: "4th" })] })?.actions,
    ).toEqual([action(), action(), action()]);
  });

  it("refuses a request too long, or a wrong type", () => {
    expect(notificationOf({ ...note, actions: [action({ request: "r".repeat(501) })] })).toBeNull();
    expect(notificationOf({ ...note, actions: [action({ request: 5 })] })).toBeNull();
    expect(notificationOf({ ...note, actions: "pick" })).toBeNull();
    expect(notificationOf({ ...note, reply: { placeholder: "p", request: "r".repeat(501) } })).toBeNull();
    expect(notificationOf({ ...note, reply: { placeholder: 1, request: "r" } })).toBeNull();
  });
});

describe("summaryOf", () => {
  it("keeps a well-formed summary as plain data", () => {
    expect(summaryOf(summary({ extra: "dropped" }))).toEqual(summary());
  });

  it("keeps what waits on the person, what runs, and the agents, each list short, and says how many wait", () => {
    const task = { key: "SVA-53", title: "Check the new level graphics", who: "@codex", path: "/acme/task/SVA-53" };
    const open = {
      agent: "@claude",
      key: "SVA-61",
      title: "Boss",
      state: "Working",
      since: 1_732_460_400_000,
      path: "/acme/task/SVA-61",
      stop: { label: "Stop", request: "stop:r1" },
    };
    const parts = {
      waitingMore: 2,
      tasks: { items: Array.from({ length: 14 }, () => task), more: 1 },
      working: { items: [open], more: 0 },
      agents: [
        {
          id: "a1",
          handle: "claude",
          name: "Claude",
          state: "idle",
          detail: "",
          path: "/acme/agents",
        },
      ],
    };
    const kept = summaryOf(summary(parts));
    expect(kept?.tasks?.items).toHaveLength(10);
    expect(kept?.working).toEqual(parts.working);
    expect(kept?.agents[0]).toEqual(parts.agents[0]);
    // Its questions (one), the two more, ten tasks kept and one more.
    expect(kept && waitsOnYou(kept)).toBe(1 + 2 + 11);
    // A page from before them: only its questions count.
    expect(waitsOnYou(summary() as never)).toBe(1);
  });

  it("refuses a summary whose new parts are not of their form", () => {
    expect(summaryOf(summary({ tasks: { items: [{ key: 1 }], more: 0 } }))).toBeNull();
    expect(summaryOf(summary({ working: { items: [], more: "lots" } }))).toBeNull();
    expect(
      summaryOf(
        summary({
          agents: [
            {
              id: "a",
              handle: "a",
              name: "A",
              state: "asleep",
              detail: "",
              path: "/",
            },
          ],
        }),
      ),
    ).toBeNull();
  });

  it("cuts text short and keeps the first items of a long list", () => {
    const kept = summaryOf(
      summary({
        workspace: { id: "w1", slug: "acme", name: "n".repeat(500) },
        projects: Array.from({ length: 300 }, (_, i) => ({ key: `P${i}`, name: "p" })),
        waiting: Array.from({ length: 30 }, () => ({
          title: "t".repeat(500),
          detail: "d",
          path: "/acme",
          actions: Array.from({ length: 9 }, () => action()),
        })),
      }),
    );
    expect(kept?.workspace.name).toHaveLength(200);
    expect(kept?.projects).toHaveLength(200);
    expect(kept?.waiting).toHaveLength(20);
    expect(kept?.waiting[0]?.title).toHaveLength(200);
    expect(kept?.waiting[0]?.actions).toHaveLength(6);
  });

  it("refuses wrong types, an unknown agent state, and an address or a request too long", () => {
    expect(summaryOf(null)).toBeNull();
    expect(summaryOf(summary({ workspace: { id: 1, slug: "acme", name: "Acme" } }))).toBeNull();
    expect(
      summaryOf(
        summary({
          agents: [{ id: "u", handle: "h", name: "n", state: "asleep", detail: "", path: "/" }],
        }),
      ),
    ).toBeNull();
    expect(
      summaryOf(summary({ waiting: [{ title: "t", detail: "d", path: "/" + "p".repeat(3000), actions: [] }] })),
    ).toBeNull();
    expect(
      summaryOf(
        summary({ waiting: [{ title: "t", detail: "d", path: "/", actions: [action({ request: "r".repeat(501) })] }] }),
      ),
    ).toBeNull();
    expect(summaryOf(summary({ projects: [{ key: "k".repeat(201), name: "p" }] }))).toBeNull();
  });
});

describe("outcomeOf", () => {
  it("keeps a success with its path, and nothing else", () => {
    expect(outcomeOf({ ok: true, path: "/acme/t/SVA-12", extra: 1 })).toEqual({ ok: true, path: "/acme/t/SVA-12" });
    expect(outcomeOf({ ok: true })).toEqual({ ok: true });
  });

  it("keeps a refusal with its message cut short", () => {
    expect(outcomeOf({ ok: false, message: "m".repeat(900), path: "/acme" })).toEqual({
      ok: false,
      message: "m".repeat(500),
      path: "/acme",
    });
  });

  it("refuses what is not an outcome", () => {
    expect(outcomeOf(undefined)).toBeNull();
    expect(outcomeOf({ ok: "yes" })).toBeNull();
    expect(outcomeOf({ ok: false })).toBeNull();
    expect(outcomeOf({ ok: true, path: "/" + "p".repeat(3000) })).toBeNull();
  });
});

describe("computerRequestOf", () => {
  const W = "01a2810d-c6ec-7128-b27a-79ae36ec563d";
  const C = "01a2810d-c6f6-72d9-bd88-81493c8deb5c";
  const TOKEN = `qd_abcdEF12_${"x".repeat(40)}`;
  const setUp = {
    kind: "setUp",
    workspace: W,
    slug: "acme",
    computer: C,
    name: "Ann's Mac",
    token: TOKEN,
  };

  it("keeps each request about this computer as plain data, nothing more", () => {
    expect(computerRequestOf({ kind: "status", workspace: W, extra: 1 })).toEqual({ kind: "status", workspace: W });
    expect(computerRequestOf(setUp)).toEqual(setUp);
    expect(computerRequestOf({ kind: "pickFolder", workspace: W, project: "SVA" })).toEqual({
      kind: "pickFolder",
      workspace: W,
      project: "SVA",
    });
    expect(computerRequestOf({ kind: "removeFolder", workspace: W, project_id: C })).toEqual({
      kind: "removeFolder",
      workspace: W,
      project_id: C,
    });
    expect(
      computerRequestOf({ kind: "pickFolder", workspace: W, project: "SVA", mode: "worktree", base: "release/2.0" }),
    ).toEqual({ kind: "pickFolder", workspace: W, project: "SVA", mode: "worktree", base: "release/2.0" });
    expect(computerRequestOf({ kind: "setMode", workspace: W, project_id: C, mode: "in_place" })).toEqual({
      kind: "setMode",
      workspace: W,
      project_id: C,
      mode: "in_place",
    });
    expect(
      computerRequestOf({ kind: "setMerging", workspace: W, project_id: C, base: "main", merge: "ask", push: "never" }),
    ).toEqual({ kind: "setMerging", workspace: W, project_id: C, base: "main", merge: "ask", push: "never" });
    expect(
      computerRequestOf({ kind: "setMerging", workspace: W, project_id: C, merge: "auto", push: "after_merge", x: 1 }),
    ).toEqual({ kind: "setMerging", workspace: W, project_id: C, merge: "auto", push: "after_merge" });
    expect(computerRequestOf({ kind: "removeWorktree", workspace: W, task_id: C, task: "SVA-12" })).toEqual({
      kind: "removeWorktree",
      workspace: W,
      task_id: C,
    });
    expect(computerRequestOf({ kind: "removeWorktree", workspace: W, task_id: C, discard: true })).toEqual({
      kind: "removeWorktree",
      workspace: W,
      task_id: C,
      discard: true,
    });
    // A slug may start with a dash, as the server allows: the quadit command gets it as one argument.
    expect(computerRequestOf({ ...setUp, slug: "-a" })).toMatchObject({ slug: "-a" });
  });

  it("refuses an unknown kind, a missing workspace and wrong types", () => {
    expect(computerRequestOf({ kind: "serve", workspace: W })).toBeNull();
    expect(computerRequestOf({ kind: "status" })).toBeNull();
    expect(computerRequestOf({ kind: "pickFolder", workspace: W, project: 5 })).toBeNull();
  });

  it("refuses every field outside the server's own grammar: switches, separators, second lines, other shapes", () => {
    const bad: Record<string, unknown>[] = [
      { kind: "status", workspace: "acme" }, // a slug where the id goes
      { kind: "status", workspace: `--computer=${C}` },
      { kind: "status", workspace: W, probe: "yes" }, // not read as false
      { kind: "forget", workspace: W, local: 1 },
      { kind: "pickFolder", workspace: W, project: "--force" },
      { kind: "pickFolder", workspace: W, project: "SVA/../x" },
      { kind: "pickFolder", workspace: W, project: "" },
      { kind: "pickFolder", workspace: W, project: "sva" },
      { kind: "removeFolder", workspace: W, project_id: "-p" },
      { kind: "pickFolder", workspace: W, project: "SVA", mode: "bare" },
      { kind: "pickFolder", workspace: W, project: "SVA", base: "--upload-pack=x" },
      { kind: "pickFolder", workspace: W, project: "SVA", base: "-main" },
      { kind: "pickFolder", workspace: W, project: "SVA", base: "a..b" },
      { kind: "pickFolder", workspace: W, project: "SVA", base: "main\n--force" },
      { kind: "pickFolder", workspace: W, project: "SVA", base: "x".repeat(201) },
      { kind: "pickFolder", workspace: W, project: "SVA", mode: "in_place", base: "main" }, // a base is a worktree's
      { kind: "setMode", workspace: W, project_id: C },
      { kind: "setMode", workspace: W, project_id: "SVA", mode: "worktree" },
      { kind: "setMode", workspace: W, project_id: C, mode: "in_place", base: "main" },
      { kind: "setMerging", workspace: W, project_id: C, merge: "auto" }, // both, always
      { kind: "setMerging", workspace: W, project_id: C, push: "never" },
      { kind: "setMerging", workspace: W, project_id: C, merge: "always", push: "never" },
      { kind: "setMerging", workspace: W, project_id: C, merge: "auto", push: "--force" },
      { kind: "setMerging", workspace: W, project_id: "SVA", merge: "auto", push: "never" },
      { kind: "setMerging", workspace: W, project_id: C, base: "-main", merge: "auto", push: "never" },
      { kind: "removeWorktree", workspace: W, task: "SVA-12" }, // a key, not the task's id
      { kind: "removeWorktree", workspace: W, task_id: "--discard" },
      { kind: "removeWorktree", workspace: W, task_id: "SVA-12" },
      { kind: "removeWorktree", workspace: W, task_id: `${C} --discard` },
      { kind: "removeWorktree", workspace: W, task_id: C, discard: "yes" },
      { ...setUp, slug: "Acme" },
      { ...setUp, slug: "a" },
      { ...setUp, slug: "acme\n--force" },
      { ...setUp, computer: "r1" },
      { ...setUp, name: "Mac\nLet this server do anything" },
      { ...setUp, name: "Mac\u202eevil" }, // a direction mark
      { ...setUp, name: " Mac" },
      { ...setUp, name: "" },
      { ...setUp, name: "M".repeat(65) },
      { ...setUp, token: "qd_x" },
      { ...setUp, token: `${TOKEN}\n` },
    ];
    for (const request of bad) expect(computerRequestOf(request), JSON.stringify(request)).toBeNull();
  });
});
