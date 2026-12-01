// @vitest-environment jsdom
// One destination in a navigation list (ui/nav-item.tsx): folded to icons it
// sits inside a tooltip, and keeps its own look there, the current page's
// mark among it.

import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { expect, it } from "vitest";
import { NavItem } from "@/ui/nav-item";
import { TooltipProvider } from "@/ui/tooltip";

it("keeps its classes, folded to icons inside its tooltip", () => {
  render(
    <MemoryRouter initialEntries={["/acme/inbox"]}>
      <TooltipProvider>
        <NavItem to="/acme/inbox" label="Inbox" icon={<svg />} collapsed />
      </TooltipProvider>
    </MemoryRouter>,
  );
  const link = screen.getByRole("link", { name: "Inbox" });
  expect(link.getAttribute("aria-current")).toBe("page");
  expect(link.classList.contains("w-8")).toBe(true);
});
