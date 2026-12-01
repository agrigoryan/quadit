// @vitest-environment jsdom
// Icons as pages and epics show them (ui/icon.tsx, ui/page-name.tsx,
// ui/epic-icon.tsx): text kept from before ("QA") and every emoji, a keycap
// among them, show as they are; only a custom emoji that is gone falls back.
// A project shows its key's letters for text that is not an emoji.

import { render } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import type { CustomEmoji, Member, User, Workspace } from "@/types/core";
import { EpicIcon } from "@/ui/epic-icon";
import { PageIcon } from "@/ui/page-name";
import { ProjectGlyph } from "@/ui/project-glyph";

const lion = { id: "e1", name: "lion", file_id: "f1", created_by: "u1", created_at: 1, updated_seq: 1 } as CustomEmoji;

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", role: "member", name: "Me", kind: "person", handle: "me" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    emoji: [lion],
  });
});

const page = (icon?: string) => render(<PageIcon doc={{ icon, kind: "page" }} />).container;
const epic = (icon?: string) => render(<EpicIcon epic={{ icon }} />).container;

describe("a page's and an epic's icon", () => {
  it("shows text kept from before as it is", () => {
    expect(page("QA").textContent).toBe("QA");
    expect(epic("QA").textContent).toBe("QA");
  });

  it("shows a keycap emoji", () => {
    expect(page("1️⃣").textContent).toBe("1️⃣");
    expect(render(<ProjectGlyph project={{ key: "SVA", name: "Savanna", icon: "1️⃣" }} />).container.textContent).toBe(
      "1️⃣",
    );
  });

  it("shows a custom emoji's image, and its own mark when that emoji is gone", () => {
    expect(page("emoji:e1").querySelector("img")?.getAttribute("src")).toBe("/f/f1/lion");
    const gone = page("emoji:nope");
    expect(gone.querySelector("img")).toBeNull();
    expect(gone.textContent).toBe("");
    expect(gone.querySelector("svg")).not.toBeNull();
    expect(epic("emoji:nope").querySelector("svg")).not.toBeNull();
  });
});
