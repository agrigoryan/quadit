import { cx } from "@/lib/cx";
import type { Project } from "@/types/core";

/** A project's key in a small square: its mark wherever the project is named. `large` for the heading of its own page. */
export function ProjectGlyph({ project, large }: { project: Pick<Project, "key" | "color">; large?: boolean }) {
  return (
    <span
      className={cx(
        "flex shrink-0 items-center justify-center leading-none font-bold text-white",
        large ? "size-7 rounded-md text-[11px]" : "size-4 rounded-xs text-[8px]",
      )}
      style={{ background: project.color || "var(--ink-2)" }}
      aria-hidden
    >
      {project.key.slice(0, 2)}
    </span>
  );
}
