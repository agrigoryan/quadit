import { cx } from "@/lib/cx";
import type { Project } from "@/types/core";
import { IconValue, projectIcon } from "@/ui/icon";

/**
 * A project's mark wherever the project is named: its icon as it is (a
 * custom emoji's image filling the square, or an emoji), or, without one
 * that draws, the first letters of its key on the project's colour. `large`
 * for the heading of its own page.
 */
export function ProjectGlyph({
  project,
  large,
}: {
  project: Pick<Project, "key" | "color" | "icon" | "name">;
  large?: boolean;
}) {
  const square = large ? "size-7 rounded-md" : "size-4 rounded-xs";
  return (
    <span
      className={cx(
        "flex shrink-0 items-center justify-center overflow-hidden leading-none",
        square,
        large ? "text-[22px]" : "text-[14px]",
      )}
      aria-hidden
    >
      <IconValue
        icon={projectIcon(project.icon)}
        alt={project.name}
        fallback={
          // Only the letters stand on the colour: an icon is shown as it is.
          <span
            className={cx(
              "flex items-center justify-center font-bold text-white",
              square,
              large ? "text-[11px]" : "text-[8px]",
            )}
            style={{ background: project.color || "var(--ink-2)" }}
          >
            {project.key.slice(0, 2)}
          </span>
        }
      />
    </span>
  );
}
