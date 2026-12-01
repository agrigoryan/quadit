// @vitest-environment jsdom
// A project's mark (ui/project-glyph.tsx): its emoji on its colour when it
// has one, else the first letters of its key, as for an icon from before
// that is not an emoji.

import { render } from "@testing-library/react";
import { expect, it } from "vitest";
import { ProjectGlyph } from "@/ui/project-glyph";

const glyph = (icon?: string) =>
  render(<ProjectGlyph project={{ key: "SVA", color: "#3451e0", icon }} />).container.firstElementChild;

it("shows the key's first letters without an icon", () => {
  expect(glyph()?.textContent).toBe("SV");
});

it("shows the project's emoji on its colour", () => {
  const mark = glyph("🦁");
  expect(mark?.textContent).toBe("🦁");
  expect((mark as HTMLElement).style.background).toBe("rgb(52, 81, 224)");
});

it("shows the letters for an icon that is not an emoji", () => {
  expect(glyph("ab")?.textContent).toBe("SV");
  expect(glyph("x🦁")?.textContent).toBe("SV");
});

it("shows an emoji made of several code points whole", () => {
  expect(glyph("👩🏽‍💻")?.textContent).toBe("👩🏽‍💻");
  expect(glyph("🇫🇷")?.textContent).toBe("🇫🇷");
  expect(glyph("🗺️")?.textContent).toBe("🗺️");
});
