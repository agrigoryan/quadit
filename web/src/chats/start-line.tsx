// The muted line under a new chat's box: where its agent would start if it
// were sent now, as the server works it out (GET /projects/KEY/run-outlook):
// the project's folder, or, in a folder of worktrees, its main checkout (a
// chat works there, the tasks it makes in worktrees of their own), and then
// how those tasks' branches are merged and pushed, as the project's source
// says (its row in the copy). When it
// would not start (the agent has no program, the agents are off or paused,
// ...), it says so, with the way to fix it where there is one; the box
// stays usable.

import { Link } from "react-router";
import { useLive, useNow } from "@/data/live";
import { outlookWords } from "@/detail/run-outlook";
import { t } from "@/lib/i18n";
import { useSettingsBase } from "@/settings/base";
import { useProjectSource } from "@/settings/projects/source-data";
import type { Chat } from "@/types/chats";
import type { Member, Project } from "@/types/core";
import type { Outlook } from "@/types/runs";

export function StartLine({ project, chat, agent }: { project?: Project; chat?: Chat; agent: Member }) {
  const now = useNow();
  const settings = useSettingsBase();
  // Read again as runs and members change, and on a beat: the agents' host changing is no event.
  const path = chat
    ? `/chats/${chat.key}/run-outlook?agent=@${agent.handle}`
    : project
      ? `/projects/${project.key}/run-outlook?agent=@${agent.handle}`
      : `/chats/run-outlook?agent=@${agent.handle}`;
  const { data } = useLive<Outlook>(path, {
    only: ["run", "member", "project", "workspace_agents"],
    everyMs: 30_000,
  });
  const source = useProjectSource(project?.id ?? "");
  if (!data) return null;
  if (data.outlook === "starts") {
    if (!project) return <p>{t("chats.start.whereAnywhere")}</p>;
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
    data.outlook === "task_closed" && project
      ? t("prompt.outlookClosed", { agent: `@${agent.handle}`, project: project.key })
      : outlookWords(data, agent, project?.key ?? "", now);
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
