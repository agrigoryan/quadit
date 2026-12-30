// @vitest-environment jsdom
// An inbox item on a chat (pages/inbox-row.tsx): it names the chat, not a
// key as a task's, and opens the chat's page, at the question it is about.

import { cleanup, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearOutbox } from "@/data/mutate";
import { clearStore, loadBootstrap } from "@/data/store";
import { InboxRow } from "@/pages/inbox-row";
import { fakeChat } from "@/test/fake-chat";
import { WithQuery } from "@/test/query";
import type { Member, Notification, User, Workspace } from "@/types/core";
import { TooltipProvider } from "@/ui/tooltip";

const mia = { user_id: "u1", role: "member", name: "Mia", kind: "person", handle: "mia" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada" } as Member;
const chat = fakeChat();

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
  title: "C-1",
  addressed: true,
} as Notification;

function load() {
  cleanup();
  clearStore();
  loadBootstrap("acme", {
    seq: 10,
    me: mia,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    projects: [{ id: "p1", key: "SVA", name: "Samurai vs Aliens", rank: "a" }],
    members: [mia, ada],
    chats: [chat],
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
    const link = screen.getByRole("link", { name: /in Samurai vs Aliens agent chat/ });
    expect(link.getAttribute("href")).toBe("/acme/chat/C-1#decision-d1");
    expect(link.textContent).not.toContain("C-1");
  });
});
