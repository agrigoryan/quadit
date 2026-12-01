// An epic's mark wherever it is named: its icon (an emoji, or one of the
// workspace's own) on a square of its colour, or, with no icon that draws,
// the epic glyph drawn in its colour.

import { Layers } from "lucide-react";
import { cx } from "@/lib/cx";
import type { Epic } from "@/types/core";
import { drawsIcon, IconValue, useCustomEmojiOf } from "@/ui/icon";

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
  const custom = useCustomEmojiOf(epic.icon);
  const glyph = (
    <Layers
      aria-hidden
      className={cx("shrink-0", SIZES[size].glyph, !epic.color && "text-ink-3", className)}
      style={epic.color ? { color: epic.color } : undefined}
    />
  );
  if (!drawsIcon(epic.icon, custom)) return glyph;
  return (
    <span
      aria-hidden
      className={cx(
        "inline-flex shrink-0 items-center justify-center overflow-hidden rounded-xs leading-none",
        SIZES[size].box,
        className,
      )}
      style={epic.color ? { background: `color-mix(in srgb, ${epic.color} 22%, transparent)` } : undefined}
    >
      <IconValue icon={epic.icon} fallback={glyph} />
    </span>
  );
}
