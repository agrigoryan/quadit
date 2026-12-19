// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuTrigger,
  useSuppressDefaultContextMenu,
} from "@/ui/context-menu";

afterEach(cleanup);

function Guarded({ children }: { children: React.ReactNode }) {
  useSuppressDefaultContextMenu();
  return <>{children}</>;
}

describe("useSuppressDefaultContextMenu", () => {
  it("suppresses default context menu on plain UI elements and internal links", () => {
    render(
      <Guarded>
        <div data-testid="plain">Background</div>
        <button type="button">Action</button>
        <a href="/nslabs/t/SVA-1">Internal task link</a>
        <input type="checkbox" aria-label="Toggle" />
      </Guarded>,
    );

    for (const el of [
      screen.getByTestId("plain"),
      screen.getByRole("button", { name: "Action" }),
      screen.getByRole("link", { name: "Internal task link" }),
      screen.getByRole("checkbox", { name: "Toggle" }),
    ]) {
      const event = new MouseEvent("contextmenu", { bubbles: true, cancelable: true });
      el.dispatchEvent(event);
      expect(event.defaultPrevented).toBe(true);
    }
  });

  it("allows native context menu on editable fields, images, and external links", () => {
    render(
      <Guarded>
        <input type="text" aria-label="Title" />
        <textarea aria-label="Notes" />
        <div contentEditable suppressContentEditableWarning data-testid="rich">
          Hello
        </div>
        <img src="/a.png" alt="Preview" />
        <a href="https://example.com/docs">External link</a>
      </Guarded>,
    );

    for (const el of [
      screen.getByRole("textbox", { name: "Title" }),
      screen.getByRole("textbox", { name: "Notes" }),
      screen.getByTestId("rich"),
      screen.getByRole("img", { name: "Preview" }),
      screen.getByRole("link", { name: "External link" }),
    ]) {
      const event = new MouseEvent("contextmenu", { bubbles: true, cancelable: true });
      el.dispatchEvent(event);
      expect(event.defaultPrevented).toBe(false);
    }
  });

  it("opens a custom ContextMenu on right-click and runs its action", () => {
    const onCopy = vi.fn();
    render(
      <Guarded>
        <ContextMenu>
          <ContextMenuTrigger asChild>
            <div data-testid="card">Task SVA-1</div>
          </ContextMenuTrigger>
          <ContextMenuContent>
            <ContextMenuItem onSelect={onCopy}>Copy link</ContextMenuItem>
          </ContextMenuContent>
        </ContextMenu>
      </Guarded>,
    );

    fireEvent.contextMenu(screen.getByTestId("card"));
    const item = screen.getByRole("menuitem", { name: "Copy link" });
    fireEvent.click(item);
    expect(onCopy).toHaveBeenCalledOnce();
  });
});
