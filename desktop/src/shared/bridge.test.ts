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
  it("keeps each request about this computer as plain data, nothing more", () => {
    expect(computerRequestOf({ kind: "status", workspace: "acme", extra: 1 })).toEqual({
      kind: "status",
      workspace: "acme",
    });
    const setUp = {
      kind: "setUp",
      workspace: "acme",
      slug: "acme",
      workspaceName: "Acme",
      computer: "r1",
      name: "Mac",
      token: "qd_x",
    };
    expect(computerRequestOf(setUp)).toEqual(setUp);
    expect(computerRequestOf({ kind: "pickFolder", workspace: "acme", project: "SVA" })).toEqual({
      kind: "pickFolder",
      workspace: "acme",
      project: "SVA",
    });
    expect(computerRequestOf({ kind: "removeFolder", workspace: "acme", project_id: "p1" })).toEqual({
      kind: "removeFolder",
      workspace: "acme",
      project_id: "p1",
    });
  });

  it("refuses an unknown kind, a missing workspace, wrong types and a value too long", () => {
    expect(computerRequestOf({ kind: "serve", workspace: "acme" })).toBeNull();
    expect(computerRequestOf({ kind: "status" })).toBeNull();
    expect(computerRequestOf({ kind: "pickFolder", workspace: "acme", project: 5 })).toBeNull();
    expect(
      computerRequestOf({
        kind: "setUp",
        workspace: "acme",
        workspaceName: "A",
        computer: "r1",
        name: "M",
        token: "t".repeat(201),
      }),
    ).toBeNull();
    expect(computerRequestOf("status")).toBeNull();
  });
});
