import { cx } from "@/lib/cx";
import type { Project } from "@/types/core";
import { IconValue, projectIcon } from "@/ui/icon";

/**
 * A project's mark wherever the project is named, on the project's colour:
 * its icon (a custom emoji's image filling the square, or an emoji), or,
 * without one that draws, the first letters of its key. `large` for the
 * heading of its own page.
 */
export function ProjectGlyph({
  project,
  large,
}: {
  project: Pick<Project, "key" | "color" | "icon" | "name">;
  large?: boolean;
}) {
  return (
    <span
      className={cx(
        "flex shrink-0 items-center justify-center overflow-hidden leading-none text-white",
        large ? "size-7 rounded-md text-base" : "size-4 rounded-xs text-[11px]",
      )}
      style={{ background: project.color || "var(--ink-2)" }}
      aria-hidden
    >
      <IconValue
        icon={projectIcon(project.icon)}
        alt={project.name}
        fallback={
          <span className={cx("font-bold", large ? "text-[11px]" : "text-[8px]")}>{project.key.slice(0, 2)}</span>
        }
      />
    </span>
  );
}
