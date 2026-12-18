// A task's worktree in words (insights/agents/worktree-words.ts).

import { describe, expect, it } from "vitest";
import {
  keptWords,
  placeWords,
  resumeLine,
  shellPath,
  TASK_KEY,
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

  it("invents no count: says the reason alone when the count told is none", () => {
    expect(keptWords(tree({ kept: "not_committed", dirty: 0 }))).toBe("files not committed");
    expect(keptWords(tree({ kept: "not_pushed", ahead: 0 }))).toBe("commits not pushed");
  });

  it("before its computer said why, says what the counts told say", () => {
    expect(keptWords(tree({ dirty: 3, told_at: 5 }))).toBe("3 files not committed");
    expect(keptWords(tree({ ahead: 2, told_at: 5 }))).toBe("2 commits not pushed");
    expect(keptWords(tree({ ahead: 2, pushed: true, told_at: 5 }))).toBe("");
    expect(keptWords(tree({ ahead: 2, told_at: undefined }))).toBe("");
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
  it("finds the live worktree of the run's computer, the task its thread is, and branch", () => {
    const trees = [tree({ id: "other", runner_id: "c2" }), tree({ id: "old", branch: "quadit/SVA-12-old" }), tree()];
    const run = {
      runner_id: "c1",
      place: { mode: "worktree" as const, branch: "quadit/SVA-12-fix-login" },
    };
    expect(treeOfRun(trees, run, "t1")?.id).toBe("w1");
    expect(treeOfRun([tree({ removed_at: 3 })], run, "t1")).toBeUndefined();
    // A run on no task's thread (a chat's) works in no task's worktree.
    expect(treeOfRun(trees, run, undefined)).toBeUndefined();
  });
});

describe("resumeLine", () => {
  const SESSION = "0b9a77c2-1111-4222-8333-444455556666";

  it("goes into the worktree, past any option, and resumes the session as each program takes it", () => {
    expect(resumeLine("~/.quadit/worktrees/SVA/SVA-12", "claude", SESSION)).toBe(
      `cd -- ~/'.quadit/worktrees/SVA/SVA-12' && claude --resume ${SESSION}`,
    );
    expect(resumeLine("/w/SVA-12", "codex", SESSION)).toBe(`cd -- '/w/SVA-12' && codex resume ${SESSION}`);
  });

  it("gives only the cd for a program it knows no resume of, or a session that is not one the server makes", () => {
    expect(resumeLine("~/w", "gemini", SESSION)).toBe("cd -- ~/'w'");
    for (const session of ["a; rm -rf ~", "--help", "0b9a-77", SESSION.toUpperCase(), undefined])
      expect(resumeLine("~/w", "claude", session)).toBe("cd -- ~/'w'");
  });

  it("gives no line for a path that is not an absolute POSIX one or in the home folder, or holds a control character", () => {
    for (const path of ["C:\\Users\\ann\\w", "\\\\server\\share", "~\\w", "~ann/w", "~+/w", "w", "-P", "/w\nrm -rf ~"])
      expect(resumeLine(path, "claude", SESSION)).toBeNull();
  });

  it("quotes the path, keeping home outside the quotes", () => {
    expect(shellPath("~/my work/it's")).toBe(`~/'my work/it'\\''s'`);
    expect(shellPath("/tmp/$x")).toBe(`'/tmp/$x'`);
  });
});

describe("TASK_KEY", () => {
  it("takes only a key of the server's own form into a line to run", () => {
    expect(TASK_KEY.test("SVA-11")).toBe(true);
    for (const key of ["SVA-11;rm", "sva-11", "SVA-011", "SVA-11 --discard", "-SVA-1"])
      expect(TASK_KEY.test(key)).toBe(false);
  });
});
