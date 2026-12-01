// @vitest-environment jsdom
// A project's mark (ui/project-glyph.tsx), drawn through ui/icon.tsx: one of
// the workspace's own emoji as its image, else an emoji as it is, else the
// first letters of its key on the project's colour, as for an icon from before
// that is not an emoji, a custom emoji in the trash, or an image that does
// not load.

import { fireEvent, render } from "@testing-library/react";
import { beforeEach, expect, it } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import type { CustomEmoji, Member, User, Workspace } from "@/types/core";
import { ProjectGlyph } from "@/ui/project-glyph";

const lion = { id: "e1", name: "lion", file_id: "f1", created_by: "u1", created_at: 1, updated_seq: 1 } as CustomEmoji;

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", role: "member", name: "Me", kind: "person", handle: "me" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    emoji: [lion, { ...lion, id: "e2", name: "gone", deleted_at: 5 }],
  });
});

const glyph = (icon?: string) =>
  render(<ProjectGlyph project={{ key: "SVA", name: "Savanna", color: "#3451e0", icon }} />).container
    .firstElementChild as HTMLElement;

it("shows the key's first letters without an icon", () => {
  expect(glyph().textContent).toBe("SV");
});

it("shows the project's emoji as it is, with no colour behind it", () => {
  const mark = glyph("🦁");
  expect(mark.textContent).toBe("🦁");
  expect(mark.querySelector("[style]")).toBeNull();
});

it("puts only the letters on the project's colour", () => {
  const letters = glyph().querySelector("[style]") as HTMLElement;
  expect(letters.textContent).toBe("SV");
  expect(letters.style.background).toBe("rgb(52, 81, 224)");
});

it("shows an emoji made of several code points whole", () => {
  expect(glyph("👩🏽‍💻").textContent).toBe("👩🏽‍💻");
  expect(glyph("🇫🇷").textContent).toBe("🇫🇷");
  expect(glyph("🗺️").textContent).toBe("🗺️");
});

it("shows the letters for an icon that is not an emoji", () => {
  expect(glyph("ab").textContent).toBe("SV");
  expect(glyph("x🦁").textContent).toBe("SV");
});

it("shows one of the workspace's emoji as its image, named as the project", () => {
  const image = glyph("emoji:e1").querySelector("img");
  expect(image?.getAttribute("src")).toBe("/f/f1/lion");
  expect(image?.getAttribute("alt")).toBe("Savanna");
});

it("falls back to the letters for an emoji in the trash, one there is none of, or an image that does not load", () => {
  expect(glyph("emoji:e2").textContent).toBe("SV");
  expect(glyph("emoji:nope").textContent).toBe("SV");
  const mark = glyph("emoji:e1");
  fireEvent.error(mark.querySelector("img") as HTMLImageElement);
  expect(mark.textContent).toBe("SV");
});
