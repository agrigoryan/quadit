// @vitest-environment jsdom
// One destination in a navigation list (ui/nav-item.tsx): folded to icons it
// sits inside a tooltip, and keeps its own look there, the current page's
// mark among it.

import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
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

it("says its mark to who points at it, and with its name when folded to icons", async () => {
  const row = (collapsed: boolean) => (
    <MemoryRouter>
      <TooltipProvider delayDuration={0}>
        <NavItem
          to="/acme/chat"
          label="Agent chat"
          icon={<svg />}
          mark={{ kind: "working", label: "Working" }}
          collapsed={collapsed}
        />
      </TooltipProvider>
    </MemoryRouter>
  );
  const { rerender } = render(row(false));
  await userEvent.hover(within(screen.getByRole("link")).getByRole("img", { name: "Working" }));
  expect((await screen.findByRole("tooltip")).textContent).toBe("Working");
  rerender(row(true));
  expect(screen.getByRole("link", { name: "Agent chat · Working" })).toBeInTheDocument();
});
