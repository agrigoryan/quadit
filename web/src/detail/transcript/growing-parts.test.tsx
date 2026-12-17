// @vitest-environment jsdom
// The agent's words drawn in parts as they are said (detail/transcript/
// growing.ts, ui/markdown.tsx's MarkdownParts) draw, once the whole text is
// there, what the whole text drawn at once does, to the element and letter
// (the newline between two blocks apart, laid out as nothing): the cuts
// change nothing a reader sees. Each document is drawn at several points on its
// way too, as a rewrite would, and must draw.

import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { settleTail, splitGrowing } from "@/detail/transcript/growing";
import { Markdown, MarkdownParts } from "@/ui/markdown";

const documents: Record<string, string> = {
  paragraphs: "First, a paragraph.\n\nThen a second one,\nover two lines.\n\nAnd a third.\n",
  "nested and loose lists":
    "Plan:\n\n- one\n  - one a\n  - one b\n\n- two\n\n  more of two\n\n- three\n\nAfter the list.\n",
  "numbered list": "Steps:\n\n1. Read\n2. Fix\n\n3. Test\n\nDone.\n",
  quote: "He said:\n\n> First line\n> second line\n>\n> another paragraph\n\nAnd went on.\n",
  table: "Scores:\n\n| a | b |\n|---|:-:|\n| 1 | **2** |\n| 3 | 4 |\n\nThat is all.\n",
  "fences of both kinds":
    "Code:\n\n```go\nfunc a() {}\n\nfunc b() {}\n```\n\nAnd:\n\n~~~~\n```\nnot a fence end\n~~~~\n\nEnd.\n",
  "setext heading": "Title\n=====\n\nSub\n---\n\nText.\n",
  "hard breaks": "Line one  \nline two\\\nline three\n\nNext.\n",
  "indented code": "Run:\n\n    ls *.ts\n    go test   \n\nAfter.\n",
  "references and footnotes":
    "See [the guide][g] and note[^1].\n\n[g]: https://example.org\n\n[^1]: A qualification.\n\nMore text.\n",
  "a fence inside a list, then one at the margin":
    "Before.\n\n- ~~~\n  first\n  ~~~\n\n~~~\nsecond\n\n[docs](https://example.org)\n\n~~~\n\nAfter\n",
  "an HTML block over blank lines": "Before.\n\n<pre>\n\n**not bold**\n\n</pre>\n\nAfter.\n",
  emphasis: "Some **bold**, *italic*, ~~gone~~, `code` and a [link](https://example.org).\n\nThe end.\n",
};

const inParts = (text: string) => {
  const { done, tail } = splitGrowing(text);
  const shown = settleTail(tail);
  return renderToStaticMarkup(<MarkdownParts parts={shown.trim() ? [...done, shown] : done} tight imagesAsLinks />);
};
const whole = (text: string) => renderToStaticMarkup(<Markdown text={text} tight imagesAsLinks />);
/** The newline the whole text has after a block of it, which a page lays out as nothing. */
const laidOut = (html: string) => html.replaceAll(">\n", ">");

describe("a text drawn in parts", () => {
  it.each(Object.entries(documents))("draws %s, once whole, as the whole text drawn at once", (_name, text) => {
    for (const share of [0.2, 0.45, 0.7, 0.9]) {
      expect(inParts(text.slice(0, Math.floor(text.length * share)))).toContain('class="md md-tight"');
    }
    expect(laidOut(inParts(text))).toBe(laidOut(whole(text)));
  });
});
