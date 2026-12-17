// A task's worktree in words (insights/agents/worktree-words.ts).

import { describe, expect, it } from "vitest";
import {
  keptWords,
  placeWords,
  resumeLine,
  shellPath,
  treeOfRun,
  worktreeState,
} from "@/insights/agents/worktree-words";
import type { Worktree } from "@/types/runners";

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

  it("says removed for one gone, not told yet before its computer said, and nothing new for one with nothing", () => {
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
});

describe("placeWords", () => {
  it("says the worktree, its branch and its base, and nothing in place", () => {
    const place = { mode: "worktree" as const, branch: "quadit/SVA-12-fix-login", base: "main" };
    expect(placeWords({ place, machine_name: "Studio" })).toBe(
      "In its own worktree on Studio · quadit/SVA-12-fix-login from main",
    );
    expect(placeWords({ place: { mode: "worktree" }, machine_name: "Studio" })).toBe("In its own worktree on Studio");
    expect(placeWords({ place: { mode: "in_place" }, machine_name: "Studio" })).toBe("");
    expect(placeWords({})).toBe("");
  });
});

describe("treeOfRun", () => {
  it("finds the live worktree of the run's computer, task and branch", () => {
    const trees = [tree({ id: "other", runner_id: "c2" }), tree({ id: "old", branch: "quadit/SVA-12-old" }), tree()];
    const run = {
      runner_id: "c1",
      task_id: "t1",
      place: { mode: "worktree" as const, branch: "quadit/SVA-12-fix-login" },
    };
    expect(treeOfRun(trees, run)?.id).toBe("w1");
    expect(treeOfRun([tree({ removed_at: 3 })], run)).toBeUndefined();
  });
});

describe("resumeLine", () => {
  it("goes into the worktree and resumes the session as each program takes it", () => {
    expect(resumeLine("~/.quadit/worktrees/SVA/SVA-12", "claude", "0b9a-77")).toBe(
      "cd ~/.quadit/worktrees/SVA/SVA-12 && claude --resume 0b9a-77",
    );
    expect(resumeLine("~/w/SVA-12", "codex", "0b9a")).toBe("cd ~/w/SVA-12 && codex resume 0b9a");
  });

  it("gives only the cd for a program it knows no resume of, or a session that is not plainly an id", () => {
    expect(resumeLine("~/w", "gemini", "abc")).toBe("cd ~/w");
    expect(resumeLine("~/w", "claude", "a; rm -rf ~")).toBe("cd ~/w");
    expect(resumeLine("~/w", "claude", undefined)).toBe("cd ~/w");
  });

  it("quotes a path that needs it, keeping home outside the quotes", () => {
    expect(shellPath("~/my work/it's")).toBe(`~/'my work/it'\\''s'`);
    expect(shellPath("/tmp/$x")).toBe(`'/tmp/$x'`);
    expect(shellPath("-x")).toBe(`'-x'`);
  });
});
