import { cx } from "@/lib/cx";
import { isEmoji } from "@/lib/emoji";
import type { Project } from "@/types/core";

/**
 * A project's mark wherever the project is named: its emoji on its colour,
 * or, without one, the first letters of its key. An icon from before icons
 * were emoji (any short text) shows as the letters. `large` for the heading
 * of its own page.
 */
export function ProjectGlyph({
  project,
  large,
}: {
  project: Pick<Project, "key" | "color" | "icon">;
  large?: boolean;
}) {
  const emoji = project.icon && isEmoji(project.icon) ? project.icon : undefined;
  return (
    <span
      className={cx(
        "flex shrink-0 items-center justify-center leading-none font-bold text-white",
        large ? "size-7 rounded-md" : "size-4 rounded-xs",
        emoji ? (large ? "text-base" : "text-[11px]") : large ? "text-[11px]" : "text-[8px]",
      )}
      style={{ background: project.color || "var(--ink-2)" }}
      aria-hidden
    >
      {emoji ?? project.key.slice(0, 2)}
    </span>
  );
}
