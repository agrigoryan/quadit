// A task's worktree and its merges and removals in words
// (insights/agents/worktree-words.ts): how a tree ended or what is on
// disk, what a live one holds, where a run works, and each operation's
// state, outcome and reason by its name.

import { describe, expect, it } from "vitest";
import {
  holdsWords,
  latestTree,
  operationWords,
  placeWords,
  treeOfRun,
  treeWords,
} from "@/insights/agents/worktree-words";
import type { Operation, Worktree } from "@/types/worktrees";

const tree = (over: Partial<Worktree> = {}): Worktree => ({
  id: "w1",
  project_id: "p1",
  source_id: "s1",
  source_rev: 1,
  task_id: "t1",
  generation: 1,
  slot: 0,
  agent_id: "a1",
  branch: "quadit/SVA-12-fix-login",
  base: "main",
  setup: "done",
  disk: "made",
  ahead: 0,
  behind: 0,
  dirty: 0,
  seen_at: 5,
  created_at: 1,
  foreign: false,
  updated_seq: 1,
  ...over,
});

const op = (over: Partial<Operation> = {}): Operation => ({
  id: "o1",
  kind: "merge",
  worktree_id: "w1",
  state: "queued",
  outcome: "",
  created_at: 1,
  updated_seq: 1,
  ...over,
});

describe("treeWords", () => {
  it("says what a live, made tree holds as last seen", () => {
    expect(treeWords(tree({ ahead: 3, dirty: 2 }))).toBe("3 commits · 2 files changed");
    expect(treeWords(tree())).toBe("nothing new");
    expect(holdsWords(tree({ seen_at: undefined }))).toBe("not looked at yet");
  });

  it("says what is on disk while it is not made", () => {
    expect(treeWords(tree({ disk: "none" }))).toBe("not made yet");
    expect(treeWords(tree({ disk: "making" }))).toBe("being made");
    expect(treeWords(tree({ disk: "unknown" }))).toBe("not known what is on disk");
  });

  it("says how it ended, and what may still be on disk", () => {
    expect(treeWords(tree({ end_state: "merged", disk: "gone" }))).toBe("merged into main");
    expect(treeWords(tree({ end_state: "merged", disk: "made" }))).toBe(
      "merged into main; its folder is cleaned up next",
    );
    expect(treeWords(tree({ end_state: "removed", disk: "gone" }))).toBe("removed");
    expect(treeWords(tree({ end_state: "abandoned", disk: "gone" }))).toBe("abandoned");
    expect(treeWords(tree({ end_state: "abandoned", disk: "unknown" }))).toMatch(
      /^abandoned: Quadit no longer looks after it/,
    );
    expect(treeWords(tree({ end_state: "lost", disk: "gone" }))).toMatch(/^lost: its folder and branch are gone/);
    expect(treeWords(tree({ end_state: "lost", disk: "gone", ended_by: "u1" }))).toBe("lost, and the loss accepted");
  });

  it("says one of an earlier machine, and one a run works in", () => {
    expect(treeWords(tree({ foreign: true, disk: "unknown" }))).toBe(
      "of an earlier machine that ran the agents: not known what is on disk",
    );
    expect(treeWords(tree({ ahead: 2 }), true)).toBe("a run is working in it");
    expect(treeWords(undefined)).toBe("no worktree");
  });
});

describe("latestTree and treeOfRun", () => {
  const trees = [tree({ id: "w1", generation: 1 }), tree({ id: "w2", generation: 2, branch: "quadit/SVA-12-again" })];

  it("takes a task's highest generation, or the run's branch once told", () => {
    expect(latestTree(trees, "t1")?.id).toBe("w2");
    expect(treeOfRun(trees, { place: { mode: "worktree", branch: "quadit/SVA-12-fix-login" } }, "t1")?.id).toBe("w1");
    expect(treeOfRun(trees, { place: { mode: "worktree" } }, "t1")?.id).toBe("w2");
    expect(treeOfRun(trees, { place: { mode: "worktree" } }, undefined)).toBeUndefined();
  });
});

describe("placeWords", () => {
  it("says the branch and its base, the main checkout, or nothing in place", () => {
    const place = { mode: "worktree" as const, branch: "quadit/SVA-12-fix-login", base: "main" };
    expect(placeWords({ place })).toBe("In its own worktree · quadit/SVA-12-fix-login from main");
    expect(placeWords({ place: { mode: "worktree" } })).toBe("In its own worktree");
    expect(placeWords({ place: { mode: "main" } })).toBe("In the main checkout of its project's folder");
    expect(placeWords({ place: { mode: "in_place" } })).toBe("");
    expect(placeWords({})).toBe("");
  });
});

describe("operationWords", () => {
  it("says how many commits a merge brought, that origin had them, and why one did not push", () => {
    const merged = (outcome: string, result: Operation["result"]) =>
      operationWords(op({ state: "done", outcome, result }), "main");
    expect(merged("merged_pushed", { commits: 3, pushed_commits: 3 })).toBe(
      "Merged into main and pushed to origin (3 commits)",
    );
    expect(merged("merged_pushed", { commits: 1, pushed_commits: 0 })).toBe(
      "Merged into main and pushed to origin (1 commit, origin had them already)",
    );
    expect(merged("merged_not_pushed", { commits: 2, why: "base_ahead" })).toBe(
      "Merged into main, not pushed (2 commits): main has commits that no task made, so Quadit did not push: push it yourself",
    );
    expect(merged("merged_not_pushed", { why: "base_ahead", base_ahead: 2 })).toBe(
      "Merged into main, not pushed: main has 2 commits that no task made, so Quadit did not push: push it yourself",
    );
    expect(merged("merged_not_pushed", { why: "origin_no_base" })).toBe(
      "Merged into main, not pushed: origin has no branch main, so Quadit did not push: push main to origin yourself to make it",
    );
    expect(merged("merged_not_pushed", { why: "range_too_large" })).toMatch(/more commits than Quadit can check/);
    expect(merged("merged_not_pushed", { why: "a_newer_code" })).toBe(
      "Merged into main, not pushed: Quadit did not push it: push main yourself",
    );
  });

  it("says a queued merge of an earlier machine was canceled when the agents moved", () => {
    expect(operationWords(op({ kind: "merge", state: "canceled", outcome: "", result: { why: "agents_moved" } }))).toBe(
      "Merge canceled: the agents moved to another machine before it started",
    );
  });

  it("says a merge stranded when the agents moved is an earlier machine's", () => {
    expect(operationWords(op({ kind: "merge", state: "unresolved", result: { why: "agents_moved" } }))).toMatch(
      /^Merge of an earlier machine that ran the agents/,
    );
  });

  it("says a merge's every done outcome", () => {
    expect(operationWords(op({ state: "done", outcome: "merged_pushed" }), "main")).toBe(
      "Merged into main and pushed to origin",
    );
    expect(operationWords(op({ state: "done", outcome: "merged_not_pushed" }), "main")).toBe(
      "Merged into main, not pushed",
    );
    expect(operationWords(op({ state: "done", outcome: "merged_push_unknown" }), "main")).toMatch(
      /whether the push reached origin is not known/,
    );
    expect(operationWords(op({ state: "done", outcome: "already_in" }), "main")).toBe("Already in main");
    expect(operationWords(op({ state: "done", outcome: "asked" }))).toBe("A person is asked to approve the merge");
  });

  it("says why one failed by its reason, the machine's included, and a reason it does not know as refused", () => {
    expect(operationWords(op({ state: "failed", outcome: "conflict" }))).toBe(
      "Not merged: it conflicts with the base branch",
    );
    expect(operationWords(op({ state: "failed", outcome: "git_busy" }))).toMatch(/^Not merged: git is in the middle/);
    expect(operationWords(op({ kind: "remove", state: "failed", outcome: "needs_confirmation" }))).toMatch(
      /^Not removed: something there is not saved elsewhere/,
    );
    expect(operationWords(op({ state: "failed", outcome: "something_new" }))).toBe("Not merged: refused");
  });

  it("says an interrupted one is for a person to look at, and one of an earlier machine is only closed", () => {
    expect(operationWords(op({ state: "unresolved" }))).toMatch(/^Merge interrupted: .*Look at the checkout/);
    expect(operationWords(op({ kind: "remove", state: "unresolved" }))).toMatch(
      /^Removal interrupted: .*Remove it again/,
    );
    expect(operationWords(op({ state: "unresolved", foreign: true }))).toMatch(/^Merge of an earlier machine/);
  });

  it("says waiting, running, canceled and closed", () => {
    expect(operationWords(op())).toBe("Merge waiting to start");
    expect(operationWords(op({ kind: "remove", state: "running" }))).toBe("Removing");
    expect(operationWords(op({ state: "canceled", outcome: "caller_left" }))).toBe(
      "Merge canceled: the agent that asked stopped waiting",
    );
    expect(operationWords(op({ state: "closed" }))).toBe("Merge closed by a person");
  });
});
