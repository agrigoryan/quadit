// @vitest-environment jsdom
// An inbox item on a chat (pages/inbox-row.tsx): it names the chat, not a
// key as a task's, and opens the chat's page.

import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { InboxRow } from "@/pages/inbox-row";
import type { Member, Notification, Task, User, Workspace } from "@/types/core";
import { TooltipProvider } from "@/ui/tooltip";

const mia = { user_id: "u1", role: "member", name: "Mia", kind: "person", handle: "mia" } as Member;
const ada = { user_id: "a1", role: "member", name: "Ada", kind: "agent", handle: "ada" } as Member;
const chat = { id: "c1", key: "SVA-1", kind: "chat", title: "Chat 1", project_id: "p1", status_id: "s1" } as Task;

describe("an inbox item on a chat", () => {
  it("names the chat and opens it", () => {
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
    const item = {
      id: "n1",
      user_id: "u1",
      seq: 3,
      type: "decision_asked",
      actor_id: "a1",
      created_at: 1,
      task_id: "c1",
      title: "SVA-1 Chat 1",
      addressed: true,
    } as Notification;
    render(
      <MemoryRouter>
        <TooltipProvider>
          <InboxRow item={item} focused={false} onOpen={() => {}} readOnly={false} />
        </TooltipProvider>
      </MemoryRouter>,
    );
    const link = screen.getByRole("link", { name: /in the chat Chat 1/ });
    expect(link.getAttribute("href")).toBe("/acme/chat/SVA-1");
    expect(link.textContent).not.toContain("SVA-1");
  });
});
