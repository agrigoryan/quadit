// An epic's mark wherever it is named: its emoji on a square of its colour,
// or, with no emoji, the epic glyph drawn in its colour.

import { Layers } from "lucide-react";
import { cx } from "@/lib/cx";
import type { Epic } from "@/types/core";

const SIZES = {
  sm: { box: "size-3.5 text-[10px]", glyph: "size-3" },
  md: { box: "size-4 text-[11px]", glyph: "size-3.5" },
  lg: { box: "size-7 text-base rounded-md", glyph: "size-5" },
} as const;

export function EpicIcon({
  epic,
  size = "md",
  className,
}: {
  epic: Pick<Epic, "icon" | "color">;
  size?: keyof typeof SIZES;
  className?: string;
}) {
  if (epic.icon) {
    return (
      <span
        aria-hidden
        className={cx(
          "inline-flex shrink-0 items-center justify-center rounded-xs leading-none",
          SIZES[size].box,
          className,
        )}
        style={epic.color ? { background: `color-mix(in srgb, ${epic.color} 22%, transparent)` } : undefined}
      >
        {epic.icon}
      </span>
    );
  }
  return (
    <Layers
      aria-hidden
      className={cx("shrink-0", SIZES[size].glyph, !epic.color && "text-ink-3", className)}
      style={epic.color ? { color: epic.color } : undefined}
    />
  );
}
