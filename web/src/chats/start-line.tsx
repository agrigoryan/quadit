// The muted line under a new chat's box: where its agent would start if it
// were sent now, as the server works it out (GET /projects/KEY/run-outlook):
// the project's folder, or, in a folder of worktrees, its main checkout (a
// chat works there, the tasks it makes in worktrees of their own), and then
// how those tasks' branches are merged and pushed, as the project's source
// says (GET /projects/KEY/source). When it
// would not start (the agent has no program, the agents are off or paused,
// ...), it says so, with the way to fix it where there is one; the box
// stays usable.

import { Link } from "react-router";
import { useLive, useNow } from "@/data/live";
import { outlookWords } from "@/detail/run-outlook";
import { t } from "@/lib/i18n";
import { useSettingsBase } from "@/settings/base";
import { useSource } from "@/settings/projects/source-data";
import type { Member, Project } from "@/types/core";
import type { Outlook } from "@/types/runs";

export function StartLine({ project, agent }: { project: Project; agent: Member }) {
  const now = useNow();
  const settings = useSettingsBase();
  // Read again as runs and members change, and on a beat: the agents' host changing is no event.
  const { data } = useLive<Outlook>(`/projects/${project.key}/run-outlook?agent=@${agent.handle}`, {
    only: ["run", "member", "project"],
    everyMs: 30_000,
  });
  const source = useSource(data?.outlook === "starts" && data.mode === "worktree" ? project.key : null).data?.source;
  if (!data) return null;
  if (data.outlook === "starts") {
    // A chat works in the main checkout of a worktree folder (its tasks in worktrees of their own), else in the folder.
    const where = t(data.mode === "worktree" ? "chats.start.whereMain" : "chats.start.where");
    const how =
      source?.mode === "worktree"
        ? t(`chats.side.merge.${source.merge ?? "auto"}.${source.push ?? "after_merge"}`)
        : "";
    return <p>{how ? `${where} ${t("chats.start.tasks", { how })}` : where}</p>;
  }
  // A chat not made yet is not closed: its project is archived, or new work there would start closed.
  const words =
    data.outlook === "task_closed"
      ? t("prompt.outlookClosed", { agent: `@${agent.handle}`, project: project.key })
      : outlookWords(data, agent, project.key, now);
  if (!words) return null;
  const fix = data.outlook === "no_program" ? { to: `${settings}/agents`, label: t("chats.start.agents") } : null;
  return (
    // Said as it changes by the line's place under the box, a polite live region.
    <p>
      {words}{" "}
      {fix && (
        <Link to={fix.to} className="text-accent-text underline-offset-2 hover:underline">
          {fix.label}
        </Link>
      )}
    </p>
  );
}
