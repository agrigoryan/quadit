// @vitest-environment jsdom
// An epic's or a milestone's description (insights/plan/description.tsx):
// anyone who may edit it writes it, agents among them, so an image from
// elsewhere in it is a link and loads nothing.

import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { beforeEach, describe, expect, it } from "vitest";
import { clearStore, loadBootstrap } from "@/data/store";
import { Description } from "@/insights/plan/description";
import { WithQuery } from "@/test/query";
import type { Member, User, Workspace } from "@/types/core";
import { TooltipProvider } from "@/ui/tooltip";

beforeEach(() => {
  clearStore();
  loadBootstrap("acme", {
    seq: 1,
    me: { user_id: "u1", kind: "person" } as Member,
    user: { id: "u1" } as User,
    workspace: { id: "w", slug: "acme" } as Workspace,
  });
});

describe("a plan's description", () => {
  it("shows an image from elsewhere as a link, and this server's own file as an image", () => {
    render(
      <MemoryRouter>
        <TooltipProvider>
          <Description
            projectId="p1"
            text="![the map](https://example.com/map.png) ![ours](/f/0190a/map.png)"
            onSave={() => {}}
            readOnly
            editing={false}
            onEditingChange={() => {}}
            words={{ label: "Description", placeholder: "", edit: "Edit" }}
          />
        </TooltipProvider>
      </MemoryRouter>,
      { wrapper: WithQuery },
    );
    expect(screen.getByRole("link", { name: "the map" })).toHaveAttribute("href", "https://example.com/map.png");
    expect(document.querySelectorAll("img")).toHaveLength(1);
  });
});
