// @vitest-environment jsdom
// An inbox item on a chat (pages/inbox-row.tsx): it names the chat, not a
// key as a task's, and opens the chat's page, at the question it is about;
// a chat in the trash, which the starting copy leaves out, is read by its
// thread (GET /threads/{id}) so its items keep that look. The Trash page lists trashed chats and restores them.

import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "@/data/api";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import { InboxPage } from "@/pages/inbox";
import { InboxRow } from "@/pages/inbox-row";
import { TrashPage } from "@/pages/trash";
import { WithQuery } from "@/test/query";
import type { Chat } from "@/types/chats";
import type { Member, Notification, User, Workspace } from "@/types/core";
import { TooltipProvider } from "@/ui/tooltip";

const mia = { user_id: "u1", role: "member", name: "Mia", kind: "person", handle: "mia" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada" } as Member;
const chat = {
  id: "c1",
  thread_id: "th-c1",
  key: "C-1",
  number: 1,
  title: "Chat 1",
  project_id: "p1",
  agent_id: "a1",
} as Chat;

const asked = {
  id: "n1",
  user_id: "u1",
  seq: 3,
  type: "decision_asked",
  actor_id: "a1",
  created_at: 1,
  thread_id: "th-c1",
  entity_type: "decision",
  entity_id: "d1",
  title: "Chat 1",
  addressed: true,
} as Notification;

function load(over: { chats?: Chat[]; notifications?: Notification[] } = {}) {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 10,
    me: mia,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Samurai vs Aliens", rank: "a" }],
    members: [mia, ada],
    chats: over.chats ?? [chat],
    notifications: over.notifications ?? [],
  });
}

const draw = (node: ReactNode) =>
  render(
    <MemoryRouter>
      <WithQuery>
        <TooltipProvider>{node}</TooltipProvider>
      </WithQuery>
    </MemoryRouter>,
  );

beforeEach(() => load());
afterEach(async () => {
  await clearOutbox();
  vi.restoreAllMocks();
});

describe("an inbox item on a chat", () => {
  it("names the chat and opens it at the question", () => {
    draw(<InboxRow item={asked} focused={false} onOpen={() => {}} readOnly={false} />);
    const link = screen.getByRole("link", { name: /in the chat Chat 1/ });
    expect(link.getAttribute("href")).toBe("/acme/chat/C-1#decision-d1");
    expect(link.textContent).not.toContain("C-1");
  });

  it("keeps the chat's look when the chat is in the trash and not in the copy", async () => {
    load({ chats: [], notifications: [asked] });
    const get = vi.spyOn(api, "get").mockImplementation(async (path: string) => {
      // The item names only its thread: its owner is read by the thread's id.
      if (path.endsWith("/threads/th-c1")) return { kind: "chat", chat: { ...chat, deleted_at: 5 } };
      throw new Error(`unexpected ${path}`);
    });
    draw(<InboxPage />);
    const link = await screen.findByRole("link", { name: /in the chat Chat 1/ });
    expect(link.getAttribute("href")).toBe("/acme/chat/C-1#decision-d1");
    expect(get).toHaveBeenCalledTimes(1);
  });
});

describe("the trash", () => {
  it("lists the chats in it and restores one", async () => {
    load({ chats: [] });
    vi.spyOn(api, "get").mockImplementation(async (path: string) => {
      if (path.includes("/chats?trash=1&raw=1")) return { chats: [{ ...chat, deleted_at: 5 }] };
      if (path.includes("/tasks?trash=1")) return { tasks: [] };
      if (path.includes("/decisions?trash=1")) return { decisions: [] };
      if (path.includes("/attachments?trash=1")) return { attachments: [] };
      throw new Error(`unexpected ${path}`);
    });
    const sent: { type: string; args: unknown }[] = [];
    vi.spyOn(api, "post").mockImplementation((_path: string, body?: unknown) => {
      const { changes } = body as { changes: { type: string; args: unknown }[] };
      sent.push(...changes.map(({ type, args }) => ({ type, args })));
      return Promise.resolve({ results: changes.map(() => ({})) });
    });
    draw(<TrashPage />);
    const group = await screen.findByRole("region", { name: "Chats" });
    expect(within(group).getByText("Chat 1")).toBeTruthy();
    await userEvent.click(within(group).getByRole("button", { name: "Restore the chat Chat 1" }));
    await waitFor(() => expect(sent).toContainEqual({ type: "chat.restore", args: { chat: "c1" } }));
  });
});
