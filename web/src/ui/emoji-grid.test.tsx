// @vitest-environment jsdom
// The emoji picker's Custom part (ui/emoji-grid.tsx, ui/emoji-upload.tsx):
// the workspace's own emoji, found by name and picked as "emoji:" and the
// id; an image uploaded there is named from its file, saved, and picked; an
// image too large, or not one, is refused before it is sent.

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError } from "@/data/api";
import { uploadFile } from "@/data/files";
import { clearOutbox } from "@/data/mutate";
import { clearStore, getState, loadBootstrap } from "@/data/store";
import type { CustomEmoji, FileRow, Member, User, Workspace } from "@/types/core";
import { EmojiGrid } from "@/ui/emoji-grid";
import { Popover, PopoverContent } from "@/ui/popover";

vi.mock("@/data/files", async (actual) => ({
  ...(await actual<typeof import("@/data/files")>()),
  uploadFile: vi.fn((file: File) =>
    Promise.resolve({ id: "f9", name: file.name, content_type: file.type, size: file.size } as FileRow),
  ),
}));

const emoji = (id: string, name: string) =>
  ({ id, name, file_id: `f-${id}`, created_by: "u1", created_at: 1, updated_seq: 1 }) as CustomEmoji;

type Sent = { type: string; args: Record<string, unknown> };
let sent: Sent[] = [];

beforeEach(() => {
  sent = [];
  vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
    const changes = (body as { changes: Sent[] }).changes;
    sent.push(...changes);
    return Promise.resolve({ results: changes.map(() => ({})) });
  });
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", role: "member", name: "Me", kind: "person", handle: "me" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    emoji: [emoji("e1", "lion"), emoji("e2", "lizard"), emoji("e3", "rocket")],
  });
});

afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
});

function show() {
  const onPick = vi.fn();
  render(
    <Popover open>
      <PopoverContent aria-label="Pick an icon">
        <EmojiGrid onPick={onPick} />
      </PopoverContent>
    </Popover>,
  );
  return { onPick, custom: within(screen.getByRole("region", { name: "Custom" })) };
}

describe("the picker's own emoji", () => {
  it("are found by name and picked as their icon", async () => {
    const { onPick, custom } = show();
    await userEvent.type(custom.getByRole("searchbox", { name: "Find by name" }), ":li");
    expect(custom.getAllByRole("button", { name: /^:/ }).map((b) => b.getAttribute("aria-label"))).toEqual([
      ":lion:",
      ":lizard:",
    ]);
    await userEvent.click(custom.getByRole("button", { name: ":lizard:" }));
    expect(onPick).toHaveBeenCalledWith("emoji:e2");
  });

  it("takes an image, named from its file, saves it and picks it", async () => {
    const { onPick, custom } = show();
    await userEvent.click(custom.getByRole("button", { name: "Upload" }));
    const input = screen.getByRole("region", { name: "Custom" }).querySelector("input[type=file]") as HTMLInputElement;
    fireEvent.change(input, { target: { files: [new File(["gif"], "Party Parrot.gif", { type: "image/gif" })] } });
    expect(custom.getByRole("textbox", { name: "Name" })).toHaveProperty("value", "party-parrot");
    await userEvent.click(custom.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(onPick).toHaveBeenCalledTimes(1));
    const made = sent.find((change) => change.type === "emoji.create");
    expect(made?.args).toMatchObject({ name: "party-parrot", file: "f9" });
    expect(onPick).toHaveBeenCalledWith(`emoji:${String(made?.args.id)}`);
    expect(getState().collections.emoji[String(made?.args.id)]?.name).toBe("party-parrot");
  });

  it("sends the image once, however many names are tried for it", async () => {
    vi.mocked(uploadFile).mockClear();
    vi.spyOn(api, "post").mockImplementationOnce(() =>
      Promise.reject(new ApiError(409, { code: "conflict", message: "there is already an emoji called :lion:" })),
    );
    const { onPick, custom } = show();
    await userEvent.click(custom.getByRole("button", { name: "Upload" }));
    const input = screen.getByRole("region", { name: "Custom" }).querySelector("input[type=file]") as HTMLInputElement;
    fireEvent.change(input, { target: { files: [new File(["png"], "lion.png", { type: "image/png" })] } });
    await userEvent.click(custom.getByRole("button", { name: "Add" }));
    expect((await custom.findByRole("alert")).textContent).toMatch(/already an emoji called :lion:/);
    await userEvent.clear(custom.getByRole("textbox", { name: "Name" }));
    await userEvent.type(custom.getByRole("textbox", { name: "Name" }), "lion-two");
    await userEvent.click(custom.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(onPick).toHaveBeenCalledTimes(1));
    expect(uploadFile).toHaveBeenCalledTimes(1);
  });

  it("refuses an image too large, or a file that is not one, before sending it", async () => {
    const { custom } = show();
    const input = screen.getByRole("region", { name: "Custom" }).querySelector("input[type=file]") as HTMLInputElement;
    fireEvent.change(input, {
      target: { files: [new File([new Uint8Array(600 * 1024)], "big.png", { type: "image/png" })] },
    });
    expect(custom.getByRole("alert").textContent).toMatch(/big\.png is .* at most/);
    fireEvent.change(input, { target: { files: [new File(["x"], "logo.svg", { type: "image/svg+xml" })] } });
    expect(custom.getByRole("alert").textContent).toBe("logo.svg is not a PNG, JPEG, GIF or WebP image.");
    expect(custom.queryByRole("textbox", { name: "Name" })).toBeNull();
  });
});
