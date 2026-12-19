import { describe, expect, it, vi } from "vitest";
import { buildContextMenuItems } from "@/main/context-menu";

vi.mock("electron", () => ({
  clipboard: { writeText: vi.fn() },
  Menu: { buildFromTemplate: vi.fn(() => ({ popup: vi.fn() })) },
  shell: { openExternal: vi.fn() },
}));

function baseParams() {
  return {
    dictionarySuggestions: [] as string[],
    misspelledWord: "",
    linkURL: "",
    isEditable: false,
    editFlags: {
      canUndo: false,
      canRedo: false,
      canCut: false,
      canCopy: false,
      canPaste: false,
      canDelete: false,
      canSelectAll: false,
      canEditRichly: false,
    },
    selectionText: "",
    mediaType: "none" as const,
    hasImageContents: false,
    x: 0,
    y: 0,
  };
}

function fakeContents(url = "http://127.0.0.1:4780/nslabs/p/SVA/board") {
  return {
    getURL: () => url,
    replaceMisspelling: vi.fn(),
    session: { addWordToSpellCheckerDictionary: vi.fn() } as never,
    showDefinitionForSelection: vi.fn(),
    copyImageAt: vi.fn(),
  };
}

describe("buildContextMenuItems", () => {
  it("returns no items on plain non-editable surfaces", () => {
    expect(buildContextMenuItems(baseParams(), fakeContents())).toEqual([]);
  });

  it("omits link actions for internal links on the same server origin", () => {
    const items = buildContextMenuItems(
      { ...baseParams(), linkURL: "http://127.0.0.1:4780/nslabs/t/SVA-12" },
      fakeContents(),
    );
    expect(items).toEqual([]);
  });

  it("includes Open/Copy Link for external links", () => {
    const items = buildContextMenuItems({ ...baseParams(), linkURL: "https://example.com/docs" }, fakeContents());
    expect(items.map((i) => i.label)).toEqual(["Open Link in Browser", "Copy Link"]);
  });

  it("includes edit actions for editable inputs", () => {
    const items = buildContextMenuItems({ ...baseParams(), isEditable: true }, fakeContents());
    expect(items.some((i) => i.role === "paste")).toBe(true);
    expect(items.some((i) => i.role === "copy")).toBe(true);
  });

  it("includes copy for selected text", () => {
    const items = buildContextMenuItems({ ...baseParams(), selectionText: "hello world" }, fakeContents());
    expect(items.some((i) => i.role === "copy")).toBe(true);
  });
});
