// @vitest-environment jsdom
// A database row as a card (docs/db/row-card.tsx): its icon is drawn as
// every icon is, a custom emoji as its image, never as the text it is kept as.

import { render } from "@testing-library/react";
import { beforeEach, expect, it } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { RowCardBody } from "@/docs/db/row-card";
import type { Member, User, Workspace } from "@/types/core";
import type { Doc } from "@/types/docs";

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", role: "member", name: "Me", kind: "person", handle: "me" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme", name: "Acme" } as Workspace,
    emoji: [{ id: "e1", name: "lion", file_id: "f1", created_by: "u1", created_at: 1, updated_seq: 1 }],
  });
});

it("draws a row's custom emoji as its image", () => {
  const row = { id: "r1", kind: "row", title: "Lions", icon: "emoji:e1" } as Doc;
  const card = render(<RowCardBody row={row} cells={{}} props={[]} />).container;
  expect(card.textContent).toBe("Lions");
  expect(card.querySelector("img")?.getAttribute("src")).toBe("/f/f1/lion");
});
