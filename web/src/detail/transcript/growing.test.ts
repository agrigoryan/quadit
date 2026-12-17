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

describe("what is not sure is left as it is", () => {
  it("draws whole a text with a reference or footnote definition", () => {
    const text = "See [the guide][g] and note[^1].\n\n[g]: https://example.org\n\n[^1]: A qualification.\n\nMore\n";
    expect(splitGrowing(text)).toEqual({ done: [], tail: text });
  });

  it("cuts no more from a fence inside a list or a quote, or indented, or an HTML block", () => {
    const listFence =
      "Before.\n\n- ~~~\n  first\n  ~~~\n\n~~~\nsecond\n\n[docs](https://example.org)\n\n~~~\n\nAfter\n";
    // A list's item starts no block: the text before it stays with it.
    expect(splitGrowing(listFence)).toEqual({ done: [], tail: listFence });
    const quoteFence = "Before.\n\n> ```\n> a\n\nAfter.\n\nMore\n";
    expect(splitGrowing(quoteFence).done).toEqual(["Before."]);
    const html = "Before.\n\n<pre>\n\n**not bold**\n\n</pre>\n\nAfter\n";
    expect(splitGrowing(html).done).toEqual(["Before."]);
    // And the tidying leaves such a tail as it is.
    expect(settleTail("- ```\n  **x")).toBe("- ```\n  **x");
    expect(settleTail("<pre>\n**x")).toBe("<pre>\n**x");
  });

  it("repairs no link and closes nothing inside code", () => {
    // The link repair would eat the span's closing backtick.
    expect(settleTail("`[docs](https://example.org) [x](a`")).toBe("`[docs](https://example.org) [x](a`");
    // A double-backtick span is closed by two.
    expect(settleTail("Use ``a ` [x](b")).toBe("Use ``a ` [x](b``");
    // A fence's line of digits, and an indented code line, as they are.
    expect(settleTail("```\n12345")).toBe("```\n12345");
    expect(settleTail("Run:\n\n    ls *.ts")).toBe("Run:\n\n    ls *.ts");
    // Digits wait only where they may be an item's number.
    expect(settleTail("Pi is\n3.14")).toBe("Pi is\n3.14");
    expect(settleTail("The year\n2026 and")).toBe("The year\n2026 and");
    expect(settleTail("Steps:\n12")).toBe("Steps:\n");
    expect(settleTail("Steps:\n- 3)")).toBe("Steps:\n");
    // Past an escape a mark is a letter: left alone.
    expect(settleTail("a \\*b *c")).toBe("a \\*b *c");
  });

  it("holds a mark until its word comes", () => {
    expect(settleTail("Steps:\n\n1. first\n2. **")).toBe("Steps:\n\n1. first\n");
    expect(settleTail("so it is **")).toBe("so it is ");
    expect(settleTail("so it is (_")).toBe("so it is (");
    expect(settleTail("so it is **bold**")).toBe("so it is **bold**");
    expect(settleTail("run `ls **")).toBe("run `ls **`");
  });

  it("holds a table's first row until its second is whole", () => {
    expect(settleTail("Scores:\n\n| a | b |")).toBe("Scores:\n");
    expect(settleTail("Scores:\n\n| a | b |\n|---|-")).toBe("Scores:\n");
    expect(settleTail("Scores:\n\n| a | b |\n|---|---|\n| one")).toBe("Scores:\n\n| a | b |\n|---|---|\n| one");
  });
});

describe("text an agent wrote, made to be slow", () => {
  const quick = (text: string) => {
    const started = performance.now();
    const { tail } = splitGrowing(text);
    settleTail(tail);
    return performance.now() - started;
  };

  it.each([
    ["a line of [", `${"[".repeat(65_536)}a`],
    ["a line of [ then an address coming", `${"[".repeat(65_536)}](http`],
    ["stars then underscores", `${"*a ".repeat(11_000)}${"_b_ ".repeat(8_000)}`],
    ["the same, short enough to be read", `${"*a ".repeat(600)}${"_b_ ".repeat(400)}`],
    ["backticks of every length", Array.from({ length: 360 }, (_, i) => "`".repeat(i + 1)).join(" x ")],
    ["list markers before no fence", `${"- ".repeat(32_768)}x`],
    ["spaces before no fence", `${" ".repeat(65_536)}x`],
    ["definition-like lines", `${"[".repeat(1000)}\n`.repeat(64)],
  ])("reads %s quickly", (_name, text) => {
    // Warm once: the first call pays for compiling.
    quick(text);
    expect(quick(text)).toBeLessThan(50);
  });
});
