// Server blocks into the editor and back (docs/editor/convert.ts): what
// Markdown conversion stores (internal/md) opens in the page's editor as it
// is and is stored back unchanged: code with other marks around it
// ("**bold `code` bold**") or in a link, a hard break, a table's aligned
// columns.

import { BlockNoteEditor } from "@blocknote/core";
import { describe, expect, it } from "vitest";
import { type BlockSchemaLike, type EdBlock, toEditor, toWire } from "@/docs/editor/convert";
import { schema } from "@/docs/editor/schema";

const blocks = schema.blockSchema as unknown as BlockSchemaLike;

/** A block of `type` holding `content`, opened in the page's editor and read back as the server would store it. */
function roundTrip(content: unknown, type = "paragraph"): unknown {
  const block = toEditor({ id: "b1", type, props: {}, content }, blocks);
  const editor = BlockNoteEditor.create({ schema, initialContent: [{ ...block, children: [] } as never] });
  return toWire(editor.document[0] as unknown as EdBlock, blocks).content;
}

describe("a paragraph through the editor", () => {
  it.each([
    [
      "bold around code",
      [
        { type: "text", text: "bold ", styles: { bold: true } },
        { type: "text", text: "code", styles: { bold: true, code: true } },
        { type: "text", text: " bold", styles: { bold: true } },
      ],
    ],
    ["italic around code", [{ type: "text", text: "code", styles: { code: true, italic: true } }]],
    ["strike around code", [{ type: "text", text: "code", styles: { code: true, strike: true } }]],
    [
      "code in a link",
      [
        {
          type: "link",
          href: "https://example.com",
          content: [{ type: "text", text: "code", styles: { code: true } }],
        },
      ],
    ],
    ["a hard break", [{ type: "text", text: "line one  \nline two" }]],
    [
      "code alone",
      [
        { type: "text", text: "see " },
        { type: "text", text: "SVA-1 @ann", styles: { code: true } },
      ],
    ],
  ])("keeps %s", (_, content) => {
    expect(roundTrip(content)).toEqual(content);
  });
});

describe("a table through the editor", () => {
  it("keeps the columns aligned in Markdown", () => {
    const cell = (text: string) => [{ type: "text", text }];
    const aligned = (text: string, textAlignment: string) => ({
      type: "tableCell",
      props: { textAlignment },
      content: cell(text),
    });
    const table = {
      type: "tableContent",
      rows: [
        { cells: [cell("Step"), aligned("Took", "right"), aligned("State", "center")] },
        { cells: [cell("build"), aligned("12s", "right"), aligned("ok", "center")] },
      ],
    };
    expect(roundTrip(table, "table")).toEqual(table);
  });
});
