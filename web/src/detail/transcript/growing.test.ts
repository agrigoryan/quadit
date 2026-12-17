// The agent's words while it says them (detail/transcript/growing.ts): cut
// into the blocks it finished and the one it is in, which is tidied so that
// its look does not change when the next letters come.

import { describe, expect, it } from "vitest";
import { settleTail, splitGrowing } from "@/detail/transcript/growing";

describe("splitGrowing", () => {
  it("finishes a block at a blank line followed by a new one", () => {
    expect(splitGrowing("First.\n\nSecond, still\n")).toEqual({ done: ["First."], tail: "Second, still\n" });
    // A blank line at the end may yet be a list's or a paragraph's: nothing is finished on it.
    expect(splitGrowing("First.\n\n")).toEqual({ done: [], tail: "First.\n\n" });
    // The last line is still coming: a block it would start is not counted until it is whole.
    expect(splitGrowing("First.\n\nSec")).toEqual({ done: [], tail: "First.\n\nSec" });
  });

  it("keeps a list, a line indented under an item and an open code fence in one block", () => {
    const list = "- one\n\n- two\n\n  more of two\n\n- three\n";
    expect(splitGrowing(list)).toEqual({ done: [], tail: list });
    const fence = "```go\nfunc a() {}\n\nfunc b() {}\n";
    expect(splitGrowing(fence)).toEqual({ done: [], tail: fence });
    const closed = "```go\nx\n\ny\n```\n\nAfter it.\n";
    expect(splitGrowing(closed)).toEqual({ done: ["```go\nx\n\ny\n```"], tail: "After it.\n" });
  });

  it("gives every block back as written, in order", () => {
    const text = "# Plan\n\nI'll look.\n\n> quoted\n\nLast\n";
    const { done, tail } = splitGrowing(text);
    expect([...done, tail].join("\n\n")).toBe(text);
    expect(done).toEqual(["# Plan", "I'll look.", "> quoted"]);
    // A list's item starts no block of its own, even after a paragraph: what came before stays with it.
    expect(splitGrowing("I'll:\n\n1. Read\n").done).toEqual([]);
  });
});

describe("settleTail", () => {
  it("holds back a last line that is only marks so far", () => {
    // A lone "-" under a paragraph would make it a heading for a moment.
    expect(settleTail("Some words\n-")).toBe("Some words\n");
    expect(settleTail("Some words\n``")).toBe("Some words\n");
    expect(settleTail("Steps:\n1.")).toBe("Steps:\n");
    expect(settleTail("#")).toBe("");
    expect(settleTail("- one\n- t")).toBe("- one\n- t");
  });

  it("closes emphasis, strikethrough and code opened and not yet closed", () => {
    expect(settleTail("This is **bold")).toBe("This is **bold**");
    expect(settleTail("This is *it")).toBe("This is *it*");
    expect(settleTail("An ~~old")).toBe("An ~~old~~");
    expect(settleTail("Run `go te")).toBe("Run `go te`");
    expect(settleTail("**Run `go te")).toBe("**Run `go te`**");
    expect(settleTail("**bold** and *it*")).toBe("**bold** and *it*");
  });

  it("leaves what opens nothing: a lone star, a word with underscores, a list's star, a closed span", () => {
    expect(settleTail("2 * 3 is 6")).toBe("2 * 3 is 6");
    expect(settleTail("set snake_case_name")).toBe("set snake_case_name");
    expect(settleTail("* one\n* tw")).toBe("* one\n* tw");
    expect(settleTail("`a*b` done")).toBe("`a*b` done");
  });

  it("shows a link's words while its address comes", () => {
    expect(settleTail("See [the docs](https://exa")).toBe("See the docs");
    expect(settleTail("See [the docs](https://example.com) now")).toBe("See [the docs](https://example.com) now");
  });

  it("leaves a code fence still open as it is", () => {
    expect(settleTail("```go\nfunc a() { **x")).toBe("```go\nfunc a() { **x");
  });
});
