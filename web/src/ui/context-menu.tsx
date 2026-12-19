// Right-click menus styled to match the app's dropdown menus (ui/menu.tsx),
// plus the global guard that suppresses the browser/Electron default context
// menu everywhere a custom menu or native text/image action does not apply.

import { type ComponentProps, type ReactNode, useEffect } from "react";
import { ContextMenu as RContextMenu } from "radix-ui";
import { Check, ChevronRight } from "lucide-react";
import { cx } from "@/lib/cx";
import { Kbd } from "@/ui/kbd";

export const ContextMenu = RContextMenu.Root;
export const ContextMenuTrigger = RContextMenu.Trigger;
export const ContextMenuRadioGroup = RContextMenu.RadioGroup;
export const ContextMenuSub = RContextMenu.Sub;

const surface = "z-[60] min-w-44 rounded-lg bg-surface p-1 text-ink shadow-pop outline-none animate-pop";

const item =
  "flex h-7 cursor-default items-center gap-2 rounded-sm px-2 text-sm text-ink outline-none select-none " +
  "data-[highlighted]:bg-hover data-[disabled]:opacity-50 [&>svg]:size-4 [&>svg]:shrink-0 [&>svg]:text-ink-2";

export function ContextMenuContent({ className, ...rest }: ComponentProps<typeof RContextMenu.Content>) {
  return (
    <RContextMenu.Portal>
      <RContextMenu.Content collisionPadding={8} className={cx(surface, className)} {...rest} />
    </RContextMenu.Portal>
  );
}

interface ItemProps extends ComponentProps<typeof RContextMenu.Item> {
  icon?: ReactNode;
  hint?: string;
  danger?: boolean;
}

export function ContextMenuItem({ icon, hint, danger, className, children, ...rest }: ItemProps) {
  return (
    <RContextMenu.Item className={cx(item, danger && "text-danger [&>svg]:text-danger", className)} {...rest}>
      {icon}
      <span className="flex-1 truncate">{children}</span>
      {hint && <Kbd>{hint}</Kbd>}
    </RContextMenu.Item>
  );
}

export function ContextMenuSubTrigger({
  icon,
  className,
  children,
  ...rest
}: ComponentProps<typeof RContextMenu.SubTrigger> & { icon?: ReactNode }) {
  return (
    <RContextMenu.SubTrigger className={cx(item, "data-[state=open]:bg-hover", className)} {...rest}>
      {icon}
      <span className="flex-1 truncate">{children}</span>
      <ChevronRight className="size-3.5 text-ink-3" aria-hidden />
    </RContextMenu.SubTrigger>
  );
}

export function ContextMenuSubContent({ className, ...rest }: ComponentProps<typeof RContextMenu.SubContent>) {
  return (
    <RContextMenu.Portal>
      <RContextMenu.SubContent collisionPadding={8} className={cx(surface, className)} {...rest} />
    </RContextMenu.Portal>
  );
}

export function ContextMenuRadioItem({
  icon,
  className,
  children,
  ...rest
}: ComponentProps<typeof RContextMenu.RadioItem> & { icon?: ReactNode }) {
  return (
    <RContextMenu.RadioItem className={cx(item, className)} {...rest}>
      {icon}
      <span className="flex-1 truncate">{children}</span>
      <RContextMenu.ItemIndicator>
        <Check className="size-4 text-accent-text" />
      </RContextMenu.ItemIndicator>
    </RContextMenu.RadioItem>
  );
}

export function ContextMenuLabel({ children }: { children: ReactNode }) {
  return (
    <RContextMenu.Label className="px-2 pt-1.5 pb-1 text-xs font-medium text-ink-3">{children}</RContextMenu.Label>
  );
}

export function ContextMenuSeparator() {
  return <RContextMenu.Separator className="-mx-1 my-1 h-px bg-line" />;
}

const NON_TEXT_INPUTS = new Set([
  "button",
  "checkbox",
  "color",
  "file",
  "hidden",
  "image",
  "radio",
  "range",
  "reset",
  "submit",
]);

function isEditableTarget(el: Element): boolean {
  const input = el.closest("input, textarea");
  if (input instanceof HTMLTextAreaElement) return !input.disabled;
  if (input instanceof HTMLInputElement) {
    return !input.disabled && !NON_TEXT_INPUTS.has((input.type || "text").toLowerCase());
  }
  if (el instanceof HTMLElement && el.isContentEditable) return true;
  return el.closest('[contenteditable="true"], [contenteditable=""]') !== null;
}

function isExternalLink(el: Element): boolean {
  const anchor = el.closest("a[href]");
  if (!(anchor instanceof HTMLAnchorElement)) return false;
  try {
    const url = new URL(anchor.href, window.location.href);
    return (url.protocol === "http:" || url.protocol === "https:") && url.origin !== window.location.origin;
  } catch {
    return false;
  }
}

/**
 * Reports whether the browser/Electron native edit or media menu should be
 * allowed for this right-click: editable text inputs, non-empty text
 * selections, images, or external web links.
 */
export function shouldAllowNativeContextMenu(event: MouseEvent): boolean {
  const target =
    event.target instanceof Element ? event.target : event.target instanceof Node ? event.target.parentElement : null;
  if (target) {
    if (isEditableTarget(target)) return true;
    if (target instanceof HTMLImageElement) return true;
    if (isExternalLink(target)) return true;
  }
  const selection = window.getSelection();
  return Boolean(selection && !selection.isCollapsed && selection.toString().trim().length > 0);
}

/**
 * Suppresses the built-in browser/Electron context menu everywhere that neither
 * a custom ContextMenu nor an appropriate native text/image action applies.
 */
export function useSuppressDefaultContextMenu() {
  useEffect(() => {
    const onContextMenu = (event: MouseEvent) => {
      if (event.defaultPrevented) return;
      if (shouldAllowNativeContextMenu(event)) return;
      event.preventDefault();
    };
    document.addEventListener("contextmenu", onContextMenu);
    return () => document.removeEventListener("contextmenu", onContextMenu);
  }, []);
}
