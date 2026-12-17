// @vitest-environment jsdom
// Task keys and mentions in Markdown become links (ui/markdown.tsx), but only
// for a project and a member there are; and a task list's boxes can be ticked
// where the text may be changed.

import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError } from "@/data/api";
import { clearStore, loadBootstrap } from "@/data/store";
import { WithQuery } from "@/test/query";
import type { Member, User, Workspace } from "@/types/core";
import { Markdown, type Writer, writerOf } from "@/ui/markdown";

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA" }],
    members: [{ user_id: "u2", handle: "artist", name: "Art" }],
  });
  // A key the copy lacks is asked of the server (ui/task-mention.tsx): here there is no such task.
  vi.spyOn(api, "get").mockRejectedValue(new ApiError(404, { message: "not found" }));
});

afterEach(() => vi.restoreAllMocks());

const show = (text: string) =>
  render(
    <MemoryRouter initialEntries={["/acme/tasks"]}>
      <Markdown by="person" text={text} />
    </MemoryRouter>,
    { wrapper: WithQuery },
  ).container;

describe("Markdown", () => {
  it("links the key of a project there is, and leaves words like UTF-8 and SHA-256 as text", () => {
    const page = show("Fix SVA-12 for UTF-8 and SHA-256 (see SVA-3).");
    const links = [...page.querySelectorAll("a")];
    expect(links.map((a) => a.textContent)).toEqual(["SVA-12", "SVA-3"]);
    expect(links[0]?.getAttribute("href")).toBe("/acme/task/SVA-12");
    expect(page.textContent).toBe("Fix SVA-12 for UTF-8 and SHA-256 (see SVA-3).");
  });

  it("does not take a key out of a longer word or a path", () => {
    const page = show("XSVA-12 and a/SVA-12 stay text");
    expect(page.querySelectorAll("a")).toHaveLength(0);
  });

  it("marks a mention of a member there is, and leaves an unknown handle as text", () => {
    const page = show("ask @artist or @nobody");
    expect([...page.querySelectorAll(".mention")].map((m) => m.textContent)).toEqual(["@artist"]);
    expect(page.textContent).toBe("ask @artist or @nobody");
  });
});

describe("a task list's boxes", () => {
  const text = [
    "Steps:",
    "",
    "- [x] buy paint",
    "  - [ ] the blue",
    "",
    "```",
    "- [ ] not a box, code",
    "```",
    "",
    "1. [ ] paint the wall",
  ].join("\n");

  it("hand the text with the box ticked, or not, to be saved", () => {
    const tick = vi.fn<(next: string) => void>();
    render(
      <MemoryRouter>
        <Markdown by="person" text={text} onTick={tick} />
      </MemoryRouter>,
    );
    const boxes = screen.getAllByRole("checkbox");
    expect(boxes.map((box) => (box as HTMLInputElement).checked)).toEqual([true, false, false]);
    fireEvent.click(boxes[2] as HTMLElement);
    expect(tick).toHaveBeenLastCalledWith(text.replace("1. [ ] paint", "1. [x] paint"));
    fireEvent.click(boxes[0] as HTMLElement);
    expect(tick).toHaveBeenLastCalledWith(text.replace("- [x] buy", "- [ ] buy"));
    fireEvent.click(boxes[1] as HTMLElement);
    expect(tick).toHaveBeenLastCalledWith(text.replace("  - [ ] the blue", "  - [x] the blue"));
  });

  it("are shown, not ticked, where the text may not be changed", () => {
    render(
      <MemoryRouter>
        <Markdown by="person" text={text} />
      </MemoryRouter>,
    );
    for (const box of screen.getAllByRole("checkbox")) expect(box).toBeDisabled();
  });
});

describe("images, by who wrote them", () => {
  const draw = (by: Writer, text: string) =>
    render(
      <MemoryRouter>
        <Markdown by={by} text={text} />
      </MemoryRouter>,
      { wrapper: WithQuery },
    ).container;
  const words =
    "![the boss](https://example.com/boss.png) and ![ours](/f/0190a/boss.png) and ![here](" +
    `${location.origin}/f/0190b/x.png)`;

  it("shows an agent's image from elsewhere as a link with its words, and this server's own files as images", () => {
    const at = draw("agent", words);
    expect(at.querySelector('img[src="https://example.com/boss.png"]')).toBeNull();
    expect(screen.getByRole("link", { name: "the boss" })).toHaveAttribute("href", "https://example.com/boss.png");
    // At the address checked, whole.
    expect(at.querySelector('img[alt="ours"]')).toHaveAttribute("src", `${location.origin}/f/0190a/boss.png`);
    expect(at.querySelectorAll("img")).toHaveLength(2);
  });

  it("shows a shared text's images as an agent's: a description anyone may write, agents among them", () => {
    const at = draw("shared", words);
    expect(screen.getByRole("link", { name: "the boss" })).toBeInTheDocument();
    expect(at.querySelectorAll("img")).toHaveLength(2);
  });

  it("reads an address as the page does: one without its leading slash is not a file here", () => {
    window.history.pushState({}, "", "/acme/tasks/SVA-1");
    try {
      const at = draw("agent", "![rel](f/0190a/boss.png)");
      expect(at.querySelector("img")).toBeNull();
      expect(screen.getByRole("link", { name: "rel" })).toBeInTheDocument();
    } finally {
      window.history.pushState({}, "", "/");
    }
  });

  it("takes no look-alike for its own: another origin's /f/, or a path that only starts like it", () => {
    const at = draw(
      "agent",
      "![a](https://elsewhere.example/f/1/x.png) ![b](/files/x.png) ![c](//elsewhere.example/f/1)",
    );
    expect(at.querySelectorAll("img")).toHaveLength(0);
    expect(screen.getAllByRole("link")).toHaveLength(3);
  });

  it("shows a person's images as written", () => {
    const at = draw("person", words);
    expect(at.querySelectorAll("img")).toHaveLength(3);
  });

  it("takes a writer it does not know for an agent", () => {
    expect(writerOf(undefined)).toBe("agent");
    expect(writerOf({ kind: "agent" })).toBe("agent");
    expect(writerOf({ kind: "person" })).toBe("person");
  });
});
