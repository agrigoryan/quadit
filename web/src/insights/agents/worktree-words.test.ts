// A task's worktree in words (insights/agents/worktree-words.ts).

import { describe, expect, it } from "vitest";
import { keptWords, placeWords, treeOfRun, worktreeState } from "@/insights/agents/worktree-words";
import type { Worktree } from "@/types/worktrees";

const tree = (over: Partial<Worktree> = {}): Worktree => ({
  id: "w1",
  runner_id: "c1",
  project_id: "p1",
  task_id: "t1",
  branch: "quadit/SVA-12-fix-login",
  base: "main",
  ahead: 0,
  behind: 0,
  dirty: 0,
  pushed: false,
  merged: false,
  told_at: 5,
  created_at: 1,
  updated_seq: 1,
  ...over,
});

describe("worktreeState", () => {
  it("says its commits, its files not committed and that it is not pushed", () => {
    expect(worktreeState(tree({ ahead: 3, dirty: 2 }))).toBe("3 commits · 2 files not committed · not pushed");
    expect(worktreeState(tree({ ahead: 1 }))).toBe("1 commit · not pushed");
  });

  it("says pushed, or merged into its base without counting what went in", () => {
    expect(worktreeState(tree({ ahead: 2, pushed: true }))).toBe("2 commits · pushed");
    expect(worktreeState(tree({ ahead: 0, merged: true }))).toBe("merged into main");
    expect(worktreeState(tree({ merged: true, dirty: 1, base: "" }))).toBe(
      "1 file not committed · merged into its base branch",
    );
  });

  it("says removed for one gone, not told yet before it was, and nothing new for one with nothing", () => {
    expect(worktreeState(undefined)).toBe("removed");
    expect(worktreeState(tree({ removed_at: 9 }))).toBe("removed");
    expect(worktreeState(tree({ told_at: undefined, ahead: 4 }))).toBe("not told yet");
    expect(worktreeState(tree())).toBe("nothing new");
  });
});

describe("keptWords", () => {
  it("says why a closed task's worktree is kept", () => {
    expect(keptWords(tree({ kept: "not_committed", dirty: 2 }))).toBe("2 files not committed");
    expect(keptWords(tree({ kept: "not_pushed", ahead: 1 }))).toBe("1 commit not pushed");
    expect(keptWords(tree({ kept: "in_use" }))).toBe("in use");
    expect(keptWords(tree({ kept: "stuck" }))).toBe("something of a run may still run in it");
    expect(keptWords(tree())).toBe("");
  });

  it("invents no count: says the reason alone when the count told is none", () => {
    expect(keptWords(tree({ kept: "not_committed", dirty: 0 }))).toBe("files not committed");
    expect(keptWords(tree({ kept: "not_pushed", ahead: 0 }))).toBe("commits not pushed");
  });

  it("before a reason was told, says what the counts told say", () => {
    expect(keptWords(tree({ dirty: 3, told_at: 5 }))).toBe("3 files not committed");
    expect(keptWords(tree({ ahead: 2, told_at: 5 }))).toBe("2 commits not pushed");
    expect(keptWords(tree({ ahead: 2, pushed: true, told_at: 5 }))).toBe("");
    expect(keptWords(tree({ ahead: 2, told_at: undefined }))).toBe("");
  });
});

describe("placeWords", () => {
  it("says the worktree, its branch and its base, and nothing in place", () => {
    const place = { mode: "worktree" as const, branch: "quadit/SVA-12-fix-login", base: "main" };
    expect(placeWords({ place })).toBe("In its own worktree · quadit/SVA-12-fix-login from main");
    expect(placeWords({ place: { mode: "worktree" } })).toBe("In its own worktree");
    expect(placeWords({ place: { mode: "main" } })).toBe("In the main checkout of its project's folder");
    expect(placeWords({ place: { mode: "in_place" } })).toBe("");
    expect(placeWords({})).toBe("");
  });
});

describe("treeOfRun", () => {
  it("finds the live worktree of the task its thread is, on its branch", () => {
    const trees = [tree({ id: "other", task_id: "t2" }), tree({ id: "old", branch: "quadit/SVA-12-old" }), tree()];
    const run = { place: { mode: "worktree" as const, branch: "quadit/SVA-12-fix-login" } };
    expect(treeOfRun(trees, run, "t1")?.id).toBe("w1");
    expect(treeOfRun([tree({ removed_at: 3 })], run, "t1")).toBeUndefined();
    // A run on no task's thread (a chat's) works in no task's worktree.
    expect(treeOfRun(trees, run, undefined)).toBeUndefined();
  });
});
