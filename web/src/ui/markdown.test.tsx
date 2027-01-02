// @vitest-environment jsdom
// Task keys and mentions in Markdown become links (ui/markdown.tsx), but only
// for a project and a member there are; and a task list's boxes can be ticked
// where the text may be changed.

import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError } from "@/data/api";
import { clearStore, loadBootstrap } from "@/data/store";
import { queryClient } from "@/data/query";
import { WithQuery } from "@/test/query";
import type { FileRow, Member, User, Workspace } from "@/types/core";
import { Markdown, type Writer, writerOf } from "@/ui/markdown";
import { OpenFile } from "@/ui/open-file";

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
  const ID = "01a2c8d7-714d-7d26-b4f0-42f52c2fd669";
  const file = (over: Partial<FileRow>): FileRow => ({
    id: ID,
    name: "boss.png",
    content_type: "image/png",
    size: 2048,
    state: "ready",
    width: 64,
    height: 32,
    uploaded_by: "u1",
    created_at: 0,
    url: `http://old-host.example:1/f/${ID}/${over.name ?? "boss.png"}`,
    ...over,
  });
  /** The server has this file and no other: the calls it got. */
  const serve = (row: FileRow) =>
    vi
      .mocked(api.get)
      .mockImplementation((path) =>
        path === `/api/v1/w/acme/files/${row.id}`
          ? Promise.resolve(row)
          : Promise.reject(new ApiError(404, { message: "not found" })),
      );
  const opened = vi.fn();
  const draw = (by: Writer, text: string) =>
    render(
      <MemoryRouter>
        <OpenFile value={opened}>
          <Markdown by={by} text={text} />
        </OpenFile>
      </MemoryRouter>,
      { wrapper: WithQuery },
    ).container;

  beforeEach(() => opened.mockClear());

  it("draws a file of the workspace from this server, whatever host its address names and whoever wrote it", async () => {
    for (const by of ["agent", "shared", "person"] as const) {
      serve(file({}));
      const at = draw(by, `![the boss](http://127.0.0.1:4780/f/${ID}/boss.png)`);
      const button = await screen.findByRole("button", { name: "Open the boss" });
      expect(at.querySelector("img")).toHaveAttribute("src", `/f/${ID}/boss.png`);
      fireEvent.click(button);
      expect(opened).toHaveBeenLastCalledWith(expect.objectContaining({ id: ID, url: `/f/${ID}/boss.png` }));
      cleanup();
      queryClient.clear();
    }
  });

  it("plays a video and a sound where they are named", async () => {
    serve(file({ name: "run.mp4", content_type: "video/mp4", preview_url: `/f/${ID}/preview` }));
    draw("agent", `![the run](/f/${ID}/run.mp4)`);
    expect(await screen.findByLabelText("the run")).toHaveAttribute("src", `/f/${ID}/run.mp4`);
    cleanup();
    queryClient.clear();

    serve(file({ name: "tone.mp3", content_type: "audio/mpeg" }));
    draw("agent", `![the tone](/f/${ID}/tone.mp3)`);
    expect((await screen.findByLabelText("the tone")).tagName).toBe("AUDIO");
  });

  it("draws anything else as a tile: a text opens, a PDF in a tab of its own, the rest downloads", async () => {
    const tile = async (name: string, content_type: string) => {
      cleanup();
      queryClient.clear();
      serve(file({ name, content_type }));
      draw("agent", `![it](/f/${ID}/${name})`);
      return screen.findByLabelText(new RegExp(name));
    };
    fireEvent.click(await tile("notes.md", "text/markdown"));
    expect(opened).toHaveBeenCalledOnce();
    // What the server's table calls a .ts file.
    expect((await tile("main.ts", "video/mp2t")).tagName).not.toBe("VIDEO");
    const pdf = await tile("brief.pdf", "application/pdf");
    expect(pdf).toHaveAttribute("target", "_blank");
    expect(pdf).not.toHaveAttribute("download");
    expect(await tile("all.zip", "application/zip")).toHaveAttribute("download", "all.zip");
  });

  it("shows nothing of a file still going up", async () => {
    serve(file({ state: "uploading", url: "" }));
    const at = draw("agent", `![the boss](/f/${ID}/boss.png)`);
    expect(await screen.findByRole("link", { name: "the boss" })).toBeInTheDocument();
    expect(at.querySelector("img")).toBeNull();
  });

  it("shows a file that is not there for the reader as a link with its words", async () => {
    const at = draw("agent", `![the boss](/f/${ID}/boss.png)`);
    expect(await screen.findByRole("link", { name: "the boss" })).toBeInTheDocument();
    expect(at.querySelector("img")).toBeNull();
  });

  it("shows an agent's image from elsewhere as a link, a shared text's too, and asks nothing for it", () => {
    serve(file({}));
    const words =
      "![the boss](https://example.com/boss.png) ![b](/files/x.png) ![c](//elsewhere.example/f/1/x.png) " +
      `![d](f/${ID}/boss.png)`;
    window.history.pushState({}, "", "/acme/tasks/SVA-1");
    try {
      for (const by of ["agent", "shared"] as const) {
        const at = draw(by, words);
        expect(at.querySelector("img")).toBeNull();
        expect(screen.getAllByRole("link")).toHaveLength(4);
        expect(screen.getByRole("link", { name: "the boss" })).toHaveAttribute("href", "https://example.com/boss.png");
        cleanup();
      }
    } finally {
      window.history.pushState({}, "", "/");
    }
    expect(api.get).not.toHaveBeenCalled();
  });

  it("shows a person's image from elsewhere as written", () => {
    const at = draw("person", "![the boss](https://example.com/boss.png)");
    expect(at.querySelector("img")).toHaveAttribute("src", "https://example.com/boss.png");
  });

  it("takes a writer it does not know for an agent", () => {
    expect(writerOf(undefined)).toBe("agent");
    expect(writerOf({ kind: "agent" })).toBe("agent");
    expect(writerOf({ kind: "person" })).toBe("person");
  });
});
