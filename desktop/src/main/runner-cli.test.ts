import { chmodSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { FakeChild } from "@/main/child-process.fake";
import { type Ran, RunnerCli, runToEnd, WORKTREE_HOLDS } from "@/main/runner-cli";

const TOKEN = "qd_4f3e2d1c0b9a8f7e6d5c4b3a2f1e0d9c";

/** A RunnerCli over a stand-in quadit that answers `answer`; each run is noted with its arguments, environment and input. */
function cliAnswering(answer: Partial<Ran> = {}, binary: string | null = "/Applications/Quadit.app/bin/quadit") {
  const ran: { binary: string; args: string[]; env: NodeJS.ProcessEnv; input: string }[] = [];
  const spawned: { binary: string; args: string[]; env: NodeJS.ProcessEnv; stdio: unknown[] }[] = [];
  const shells: string[] = [];
  const cli = new RunnerCli({
    binary,
    env: { PATH: "/usr/bin", HOME: "/home/ann", QUADIT_URL: "https://theirs.example", QUADIT_CONFIG: "/x/cli.json" },
    shellPath: async () => {
      shells.push("asked");
      return "/opt/homebrew/bin:/usr/bin:/bin";
    },
    runToEnd: async (bin, args, { env, input }) => {
      ran.push({ binary: bin, args, env, input });
      return { code: 0, stdout: "", stderr: "", ...answer };
    },
    spawn: (bin, args, options) => {
      spawned.push({ binary: bin, args, env: options.env, stdio: options.stdio });
      return new FakeChild();
    },
  });
  return { cli, ran, spawned, shells };
}

describe("RunnerCli", () => {
  it("joins with the computer's token on standard input only: never in an argument or the environment", async () => {
    const { cli, ran } = cliAnswering();
    expect(await cli.join("https://quadit.example", "acme", { computer: "r1", name: "Studio", token: TOKEN })).toEqual({
      ok: true,
    });
    const [join] = ran;
    expect(join?.args).toEqual(["runner", "join", "https://quadit.example", "--workspace=acme"]);
    expect(JSON.parse(join?.input ?? "")).toEqual({ computer: "r1", name: "Studio", token: TOKEN });
    expect(JSON.stringify(join?.args)).not.toContain(TOKEN);
    expect(JSON.stringify(join?.env)).not.toContain(TOKEN);
  });

  it("gives a slug that starts with a dash as one argument, which no parser reads as a switch", async () => {
    const { cli, ran } = cliAnswering();
    await cli.join("https://quadit.example", "-a", { computer: "r1", name: "Studio", token: TOKEN });
    expect(ran[0]?.args.slice(2)).toEqual(["https://quadit.example", "--workspace=-a"]);
  });

  it("runs the bundled quadit with none of the app's QUADIT_ settings, in the default settings folder; the login shell's PATH only for what finds programs", async () => {
    const { cli, ran, spawned } = cliAnswering({ stdout: JSON.stringify({ version: "1", setup: null, programs: [] }) });
    await cli.status({ probe: true });
    (await cli.serve("r1"))(7);
    for (const run of [...ran, ...spawned]) {
      expect(run.binary).toBe("/Applications/Quadit.app/bin/quadit");
      expect(run.env).toEqual({ PATH: "/opt/homebrew/bin:/usr/bin:/bin", HOME: "/home/ann" });
    }
    expect(spawned[0]?.args).toEqual(["runner", "--computer", "r1", "serve", "--stop-on-stdin-close"]);
    // Its output straight to the log: no pipe the app must keep reading.
    expect(spawned[0]?.stdio).toEqual(["pipe", 7, 7]);
  });

  it("reads status cheaply, and probes the programs only when asked", async () => {
    const { cli, ran } = cliAnswering({ stdout: JSON.stringify({ version: "1", setup: null, programs: [] }) });
    expect(await cli.status()).toMatchObject({ version: "1", setup: null });
    await cli.status({ probe: true });
    expect(ran.map((run) => run.args)).toEqual([
      ["runner", "status", "--json"],
      ["runner", "status", "--json", "--probe"],
    ]);
  });

  it("gives what the command said when it refuses, and throws with it when status cannot be read", async () => {
    const said = "the folder must be one of your own, not /private/tmp";
    const { cli } = cliAnswering({ code: 1, stderr: `${said}\n` });
    expect(await cli.add("r1", "SVA", "/private/tmp/x")).toEqual({ ok: false, code: 1, words: said });
    await expect(cli.status()).rejects.toThrow(said);
    const { cli: garbled } = cliAnswering({ stdout: "not json" });
    await expect(garbled.status()).rejects.toThrow("cannot read");
  });

  it("blanks every token-shaped string in what the command printed, a token reflected by a server among them", async () => {
    const reflected = `qd_abcdEF12_${"y".repeat(40)}`;
    const { cli } = cliAnswering({ code: 1, stderr: `join refused: the server said "bad token ${reflected}"\n` });
    const done = await cli.join("https://quadit.example", "acme", { computer: "r1", name: "Studio", token: TOKEN });
    expect(JSON.stringify(done)).not.toContain(reflected);
    expect(done).toMatchObject({ ok: false, words: 'join refused: the server said "bad token qd_…"' });
    const { cli: status } = cliAnswering({
      stdout: JSON.stringify({ version: "1", setup: null, programs: [], note: reflected }),
    });
    expect(JSON.stringify(await status.status())).not.toContain(reflected);
  });

  it("finds the login shell's PATH once and keeps it, anew on Check again; status, join, add, remove and forget wait for no shell", async () => {
    const { cli, ran, shells } = cliAnswering({ stdout: JSON.stringify({ version: "1", setup: null, programs: [] }) });
    await cli.status();
    await cli.join("https://quadit.example", "acme", { computer: "r1", name: "Studio", token: TOKEN });
    await cli.add("r1", "SVA", "/Users/ann/game");
    await cli.remove("r1", "p1");
    await cli.forget("r1");
    expect(shells).toEqual([]);
    for (const run of ran) expect(run.env).toEqual({ PATH: "/usr/bin", HOME: "/home/ann" });
    await cli.status({ probe: true });
    (await cli.serve("r1"))(7);
    await cli.status({ probe: true });
    expect(shells).toHaveLength(1);
    await cli.status({ probe: true, again: true });
    expect(shells).toHaveLength(2);
  });

  it("adds, removes, forgets and serves as the computer the app means only: the quadit command refuses another setup", async () => {
    const { cli, ran } = cliAnswering();
    await cli.add("r1", "SVA", "/Users/ann/game");
    await cli.remove("r1", "p1");
    await cli.forget("r1");
    await cli.forget("r1", { local: true });
    expect(ran.map((run) => run.args)).toEqual([
      ["runner", "--computer", "r1", "add", "SVA", "/Users/ann/game"],
      ["runner", "--computer", "r1", "remove", "p1"],
      ["runner", "--computer", "r1", "forget"],
      ["runner", "--computer", "r1", "forget", "--local"],
    ]);
  });

  it("adds a folder in the mode and from the base asked, the base as one argument; with neither, as before", async () => {
    const { cli, ran } = cliAnswering();
    await cli.add("r1", "SVA", "/Users/ann/game", { mode: "worktree", base: "release/2.0" });
    await cli.add("r1", "SVA", "/Users/ann/game", { mode: "in_place" });
    await cli.add("r1", "SVA", "/Users/ann/game", {});
    await cli.add("r1", "SVA", "/Users/ann/game", { mode: "worktree", merge: "ask", push: "never" });
    await cli.add("r1", "SVA", "/Users/ann/game", { mode: "worktree", base: "" });
    expect(ran.map((run) => run.args.slice(3))).toEqual([
      ["add", "SVA", "/Users/ann/game", "--mode", "worktree", "--base=release/2.0"],
      ["add", "SVA", "/Users/ann/game", "--mode", "in_place"],
      ["add", "SVA", "/Users/ann/game"],
      ["add", "SVA", "/Users/ann/game", "--mode", "worktree", "--merge", "ask", "--push", "never"],
      // The default branch again, said: never the base the folder had.
      ["add", "SVA", "/Users/ann/game", "--mode", "worktree", "--base="],
    ]);
  });

  it("refuses, running nothing, a merge or push not of their form", () => {
    const { cli, ran } = cliAnswering();
    expect(() => cli.add("r1", "SVA", "/Users/ann/game", { merge: "--force" as never })).toThrow();
    expect(() => cli.add("r1", "SVA", "/Users/ann/game", { push: "always" as never })).toThrow();
    expect(ran).toEqual([]);
  });

  const TASK = "01a2810d-c6f6-72d9-bd88-81493c8deb5c";

  it("removes a task's worktree by its id, with --discard only when asked, and gives what it said it did", async () => {
    const { cli, ran } = cliAnswering({ stdout: "removed the worktree of SVA-12 and its branch quadit/SVA-12-x\n" });
    expect(await cli.removeWorktree("r1", TASK)).toEqual({
      ok: true,
      words: "removed the worktree of SVA-12 and its branch quadit/SVA-12-x",
    });
    await cli.removeWorktree("r1", TASK, { discard: true });
    expect(ran.map((run) => run.args)).toEqual([
      ["runner", "--computer", "r1", "worktree", "remove", TASK],
      ["runner", "--computer", "r1", "worktree", "remove", TASK, "--discard"],
    ]);
  });

  it("gives the exit code and the command's own words when it keeps a worktree that holds work found nowhere else", async () => {
    const said =
      "it holds what exists nowhere else: the worktree of SVA-12 is 2 files not committed. quadit runner worktree remove SVA-12 --discard removes it all the same";
    const { cli } = cliAnswering({ code: WORKTREE_HOLDS, stderr: `${said}\n` });
    expect(await cli.removeWorktree("r1", TASK)).toEqual({ ok: false, code: 3, words: said });
  });

  it("ties a folder again by its project's id", async () => {
    const { cli, ran } = cliAnswering();
    await cli.add("r1", TASK, "/Users/ann/game", { mode: "in_place" });
    expect(ran[0]?.args.slice(3)).toEqual(["add", TASK, "/Users/ann/game", "--mode", "in_place"]);
  });

  it("runs nothing for a task's id, folder, mode or base not of its form", () => {
    const { cli, ran } = cliAnswering();
    for (const task of ["--discard", `${TASK} --discard`, "SVA-12", TASK.toUpperCase(), `${TASK}\nx`, "../x"])
      expect(() => cli.removeWorktree("r1", task)).toThrow();
    expect(() => cli.add("r1", "--force", "/Users/ann/game")).toThrow();
    expect(() => cli.add("r1", "SVA", "game")).toThrow();
    expect(() => cli.add("r1", "SVA", "/Users/ann/game", { mode: "bare" as "worktree" })).toThrow();
    for (const base of ["-main", "a..b", "main/", "x.lock", "a b", "a\nb"])
      expect(() => cli.add("r1", "SVA", "/Users/ann/game", { base })).toThrow();
    expect(ran).toEqual([]);
  });

  it("says no quadit where this build has none", async () => {
    const { cli } = cliAnswering({}, null);
    expect(cli.available).toBe(false);
    await expect(cli.status()).rejects.toThrow("carries no quadit command");
  });

  it("reads serve's exit codes as quadit help runner says them", () => {
    expect([0, 1, 2, 3, 4, null].map((code) => RunnerCli.ended(code))).toEqual([
      "stopped",
      "failed",
      "unusable",
      "served",
      "removed",
      "failed",
    ]);
  });
});

describe.skipIf(process.platform === "win32")("runToEnd", () => {
  it("hands the program its input on standard input, and gives what it printed and its exit code", async () => {
    const program = join(mkdtempSync(join(tmpdir(), "quadit-desktop-run-")), "quadit");
    writeFileSync(program, '#!/bin/sh\necho "args: $*"\ncat\necho "said" >&2\nexit 3\n');
    chmodSync(program, 0o755);
    expect(
      await runToEnd(program, ["runner", "join"], { env: { PATH: "/usr/bin:/bin" }, input: `{"token":"${TOKEN}"}` }),
    ).toEqual({
      code: 3,
      stdout: `args: runner join\n{"token":"${TOKEN}"}`,
      stderr: "said\n",
    });
  });
});
