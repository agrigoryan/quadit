// What a run's transcript reads as (detail/transcript/stretches.ts): words
// on their own, the work between two of them folded into one stretch with
// its count in words, subagents with their own entries, what failed
// counted, where the run broke off standing outside the fold, and the person's setting deciding how
// much shows.

import { describe, expect, it } from "vitest";
import type { TranscriptItem } from "@/types/transcript";
import {
  brokeOffAt,
  countWords,
  type Entry,
  entriesOf,
  type Stretch,
  workKind,
  workWords,
} from "@/detail/transcript/stretches";

let next = 0;
const item = (over: Partial<TranscriptItem>): TranscriptItem => {
  next++;
  return { ordinal: next, rev: next, kind: "tool", state: "ok", ...over };
};
const text = (body: string, over: Partial<TranscriptItem> = {}) => item({ kind: "text", body, ...over });
const bash = (title: string, over: Partial<TranscriptItem> = {}) => item({ tool: "Bash", title, ...over });
const edit = (path: string, over: Partial<TranscriptItem> = {}) =>
  item({ tool: "Edit", title: path, meta: { path, added: 2, removed: 1 }, ...over });
const read = (path: string) => item({ tool: "Read", title: path, meta: { path } });

const stretches = (entries: Entry[]) => entries.filter((e): e is Stretch => e.kind === "work");
const kinds = (entries: Entry[]) => entries.map((e) => e.kind);

describe("entriesOf", () => {
  it("folds the work between two of the agent's texts into one stretch", () => {
    next = 0;
    const items = [
      text("I'll look."),
      read("a.go"),
      bash("go test ./..."),
      edit("a.go"),
      text("Fixed."),
      bash("go vet ./..."),
    ];
    const entries = entriesOf(items, "all");
    expect(kinds(entries)).toEqual(["text", "work", "text", "work"]);
    const [first, last] = stretches(entries);
    expect(first?.rows.map((r) => r.item.title)).toEqual(["a.go", "go test ./...", "a.go"]);
    expect(first?.count?.counts).toEqual({ read: 1, command: 1, edit: 1 });
    expect(last?.rows).toHaveLength(1);
  });

  it("leaves out a text with no words", () => {
    next = 0;
    expect(kinds(entriesOf([text("  "), bash("ls")], "all"))).toEqual(["work"]);
  });

  it("counts edits and reads by file, and the rest by call", () => {
    next = 0;
    const stretch = stretches(
      entriesOf([edit("a.go"), edit("a.go"), edit("b.go"), read("a.go"), read("a.go"), bash("ls"), bash("ls")], "all"),
    )[0];
    expect(stretch?.count?.counts).toEqual({ edit: 2, read: 1, command: 2 });
  });

  it("nests what a subagent did under it, folded the same way", () => {
    next = 0;
    const sub = item({ kind: "subagent", tool: "Task", title: "Find the bug", body: "It is in a.go." });
    const items = [text("Asking a helper."), sub, read("a.go"), text("Found it."), bash("go test"), text("Done.")].map(
      (i, n) => (n >= 2 && n <= 4 ? { ...i, parent: sub.ordinal } : i),
    );
    const entries = entriesOf(items, "all");
    expect(kinds(entries)).toEqual(["text", "work", "text"]);
    const row = stretches(entries)[0]?.rows[0];
    expect(row?.kind).toBe("subagent");
    expect(row?.kind === "subagent" && kinds(row.entries)).toEqual(["work", "text", "work"]);
    expect(stretches(entries)[0]?.count?.counts).toEqual({ subagent: 1 });
  });

  it("puts an item whose parent is not a subagent of the run at the top", () => {
    next = 0;
    const entries = entriesOf([text("Hi."), bash("ls", { parent: 99 })], "all");
    expect(kinds(entries)).toEqual(["text", "work"]);
  });

  it("keeps what failed in the fold, counted, and names the newest call that runs on the line", () => {
    next = 0;
    const failed = bash("go test", { state: "failed", meta: { exit: 1 } });
    const running = bash("go vet", { state: "running" });
    const stretch = stretches(entriesOf([bash("ls", { state: "running" }), failed, running], "all"))[0];
    expect(stretch?.standing).toEqual([]);
    expect(stretch?.failed).toBe(1);
    expect(stretch?.now?.item).toBe(running);
  });

  it("shows the runner's notes on their own, between stretches, and no compaction", () => {
    next = 0;
    const entries = entriesOf(
      [
        bash("ls"),
        item({ kind: "notice", title: "Compacted: 152k to 31k tokens", meta: { before: 152_000, after: 31_000 } }),
        item({ kind: "notice", title: "Compacted" }),
        bash("pwd"),
        item({ kind: "notice", title: "Retried" }),
        bash("ls -l"),
      ],
      "all",
    );
    expect(kinds(entries)).toEqual(["work", "notice", "work"]);
    expect(stretches(entries)[0]?.count?.counts).toEqual({ command: 2 });
  });

  it("only counts the work when quiet, and opens to what failed alone", () => {
    next = 0;
    const failed = bash("go test", { state: "failed" });
    const stretch = stretches(
      entriesOf([bash("ls"), item({ kind: "thinking", meta: { ms: 2000 } }), failed], "quiet"),
    )[0];
    expect(stretch?.rows.map((r) => r.item)).toEqual([failed]);
    expect(stretch?.standing).toEqual([]);
    expect(stretch?.count?.counts).toEqual({ command: 2, thinking: 1 });
  });

  it("shows only the words and what failed for messages, and no notes of the runner", () => {
    next = 0;
    const failed = bash("go test", { state: "failed" });
    const entries = entriesOf(
      [text("Trying."), bash("ls"), failed, item({ kind: "notice", title: "Retried" }), bash("pwd"), text("Done.")],
      "messages",
    );
    expect(kinds(entries)).toEqual(["text", "work", "text"]);
    expect(stretches(entries)[0]).toMatchObject({ count: null, failed: 1, rows: [{ item: failed }], standing: [] });
  });
});

describe("workWords", () => {
  it("says what a whole run did, over all its stretches, a file edited twice counted once", () => {
    next = 0;
    const edit = () => item({ tool: "Edit", title: "x.go", meta: { path: "x.go" } });
    const items = [text("Looking."), bash("ls"), edit(), text("Again."), bash("go test"), edit(), text("Done.")];
    expect(workWords(items, "all")).toBe("Ran 2 commands and edited a file");
    // Quiet counts the work too; messages only is a reader who asked for none of it.
    expect(workWords(items, "quiet")).toBe("Ran 2 commands and edited a file");
    expect(workWords(items, "messages")).toBe("");
  });

  it("says how many of them failed", () => {
    next = 0;
    expect(workWords([bash("ls"), bash("go test", { state: "failed" })], "all")).toBe("Ran 2 commands · 1 failed");
  });

  it("says nothing of a run that only thought and spoke", () => {
    next = 0;
    expect(workWords([item({ kind: "thinking", meta: { ms: 2000 } }), text("Hello.")], "all")).toBe("");
  });
});

describe("workKind", () => {
  it("knows each program's tools by what they are to a person", () => {
    next = 0;
    const of = (tool: string) => workKind(item({ tool }));
    expect([of("Bash"), of("shell"), of("exec_command")]).toEqual(["command", "command", "command"]);
    expect([of("Edit"), of("apply_patch"), of("Write")]).toEqual(["edit", "edit", "edit"]);
    expect([of("Read"), of("Grep"), of("Glob")]).toEqual(["read", "search", "search"]);
    expect([of("WebSearch"), of("WebFetch"), of("mcp__figma__get")]).toEqual(["webSearch", "fetch", "other"]);
    expect(workKind(item({ kind: "subagent", tool: "Task" }))).toBe("subagent");
    expect(workKind(item({ kind: "thinking" }))).toBe("thinking");
  });
});

describe("what must not hide", () => {
  const subagentWithFailure = () => {
    next = 0;
    const sub = item({ kind: "subagent", tool: "Task", title: "Run the tests" });
    return [text("Asking."), sub, bash("go test", { parent: sub.ordinal, state: "failed", body: "FAIL" })];
  };

  it.each(["all", "quiet", "messages"] as const)(
    "opens to a subagent with a failure inside in %s, and the subagent to its failure",
    (shows) => {
      const [stretch] = stretches(entriesOf(subagentWithFailure(), shows));
      const [row] = stretch?.rows ?? [];
      expect(row).toMatchObject({ kind: "subagent", failed: true });
      if (row?.kind !== "subagent") throw new Error("not a subagent");
      expect(stretches(row.entries)[0]?.rows.map((r) => r.item.body)).toEqual(["FAIL"]);
      expect(stretch?.failed).toBe(1);
      expect(stretch?.standing).toEqual([]);
    },
  );

  it("keeps the runner's failed notices in messages only, and leaves the rest out", () => {
    next = 0;
    const items = [
      item({ kind: "notice", title: "Retrying" }),
      item({ kind: "notice", state: "failed", title: "The program crashed" }),
    ];
    expect(entriesOf(items, "messages").map((e) => (e.kind === "notice" ? e.item.title : e.kind))).toEqual([
      "The program crashed",
    ]);
  });

  it("says a call still running when its run ended did not finish, and is at nothing", () => {
    next = 0;
    const items = [bash("go test", { state: "running" })];
    const [live] = stretches(entriesOf(items, "all"));
    expect(live?.now?.item).toBe(items[0]);
    expect(live?.standing).toEqual([]);
    const [ended] = stretches(entriesOf(items, "all", { ended: true }));
    expect(ended?.now).toBeUndefined();
    expect(ended?.standing[0]?.unfinished).toBe(true);
  });

  it("shows an item of a kind it does not know as a neutral line, never as work", () => {
    next = 0;
    const items = [bash("ls"), item({ kind: "hologram", title: "A hologram" }), bash("pwd")];
    const entries = entriesOf(items, "all");
    expect(kinds(entries)).toEqual(["work", "unknown", "work"]);
    expect(stretches(entries).map((st) => st.count?.counts)).toEqual([{ command: 1 }, { command: 1 }]);
  });

  it("shows the plan as a card at its place in every setting, never counted as work", () => {
    next = 0;
    const plan = item({ kind: "plan", state: "running", title: "1 of 2 done", body: "[x] Read\n[~] Fix" });
    const items = [bash("ls"), plan, bash("pwd"), text("Done.")];
    for (const shows of ["all", "quiet", "messages"] as const) {
      const entries = entriesOf(items, shows);
      expect(entries.filter((e) => e.kind === "plan").map((e) => e.key)).toEqual([`p${plan.ordinal}`]);
    }
    const entries = entriesOf(items, "all");
    expect(kinds(entries)).toEqual(["work", "plan", "work", "text"]);
    expect(stretches(entries).map((st) => st.count?.counts)).toEqual([{ command: 1 }, { command: 1 }]);
    expect(kinds(entriesOf(items, "messages"))).toEqual(["plan", "text"]);
  });

  it("keeps a text rewritten as it is said as one entry, still being written until it is ok or its run ended", () => {
    next = 0;
    const said = text("I'll look", { state: "running" });
    const grown = { ...said, rev: 9, body: "I'll look at the tests." };
    const once = (items: TranscriptItem[], ended = false) =>
      entriesOf(items, "all", { ended }).filter((e) => e.kind === "text");
    expect(once([said])).toMatchObject([{ key: `t${said.ordinal}`, writing: true }]);
    expect(once([grown])).toMatchObject([{ key: `t${said.ordinal}`, writing: true }]);
    expect(once([{ ...grown, state: "ok" }])).toMatchObject([{ key: `t${said.ordinal}`, writing: false }]);
    expect(once([grown], true)).toMatchObject([{ writing: false }]);
    // Nothing said yet is nothing shown.
    expect(once([{ ...said, body: "" }])).toEqual([]);
  });

  it("takes a tool named like an object's own property for another tool", () => {
    next = 0;
    expect(workKind(item({ tool: "constructor" }))).toBe("other");
    expect(workKind(item({ tool: "toString" }))).toBe("other");
  });
});

describe("brokeOffAt", () => {
  const at = (items: TranscriptItem[]) => [...brokeOffAt(items)].sort((a, b) => a - b);

  it("is the last call when that failed, whatever was said after it, and not one the agent got past", () => {
    next = 0;
    const first = bash("go test", { state: "failed" });
    const last = bash("go vet", { state: "failed" });
    expect(at([first, text("Again."), last, text("I cannot go on."), item({ kind: "notice" })])).toEqual([
      last.ordinal,
    ]);
    expect(at([first, bash("ls")])).toEqual([]);
    // One still running was cut, and failed at nothing.
    expect(at([first, bash("sleep 9", { state: "running" })])).toEqual([]);
    expect(at([text("Hello.")])).toEqual([]);
  });

  it("is inside a subagent that gave no answer, and not inside one that did", () => {
    next = 0;
    const sub = item({ kind: "subagent", tool: "Task", state: "running" });
    const inner = bash("go test", { parent: sub.ordinal, state: "failed" });
    expect(at([sub, inner])).toEqual([sub.ordinal, inner.ordinal]);
    expect(at([{ ...sub, state: "ok" }, inner])).toEqual([]);
    expect(
      at([
        { ...sub, state: "failed" },
        { ...inner, state: "ok" },
      ]),
    ).toEqual([sub.ordinal]);
  });

  it.each(["all", "quiet", "messages"] as const)("stands outside the fold in %s, alone", (shows) => {
    next = 0;
    const items = [bash("go test", { state: "failed" }), bash("ls"), bash("go vet", { state: "failed" })];
    const [stretch] = stretches(entriesOf(items, shows, { ended: true, brokeOff: brokeOffAt(items) }));
    expect(stretch?.standing.map((r) => r.item.title)).toEqual(["go vet"]);
    expect(stretch?.failed).toBe(2);
  });
});

describe("countWords", () => {
  const words = (items: TranscriptItem[]) => {
    const count = stretches(entriesOf(items, "all"))[0]?.count;
    return count ? countWords(count) : "";
  };

  it("says each kind of work done, in a fixed order, the first word capitalised", () => {
    next = 0;
    expect(words([read("a"), bash("x"), edit("a"), bash("y")])).toBe("Ran 2 commands, edited a file, and read a file");
    expect(words([item({ tool: "Grep" }), item({ tool: "WebSearch" }), item({ tool: "WebFetch" })])).toBe(
      "Searched once, searched the web, and read a web page",
    );
    expect(words([item({ kind: "subagent", tool: "Task" }), item({ kind: "subagent", tool: "Task" })])).toBe(
      "Started 2 subagents",
    );
  });

  it("names another tool when there is one, and counts several", () => {
    next = 0;
    expect(words([item({ tool: "figma" }), item({ tool: "figma" })])).toBe("Used figma 2 times");
    expect(words([item({ tool: "figma" }), item({ tool: "linear" })])).toBe("Made 2 other tool calls");
    // Three calls of two tools are three calls, not three tools.
    expect(words([item({ tool: "figma" }), item({ tool: "figma" }), item({ tool: "linear" })])).toBe(
      "Made 3 other tool calls",
    );
  });

  it("says how long it thought when that is all it did", () => {
    next = 0;
    expect(words([item({ kind: "thinking", meta: { ms: 12_000 } })])).toBe("Thought for 12s");
    expect(words([item({ kind: "thinking" })])).toBe("Thought");
  });
});
