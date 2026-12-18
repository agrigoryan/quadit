// The muted line under a new chat's box: where its agent would start if it
// were sent now, as the server works it out (GET /projects/KEY/run-outlook):
// the computer, and where in it: the project's folder, or, in a folder of
// worktrees, its main checkout (a chat works there, the tasks it makes in
// worktrees of their own); and, to the computer's owner, how those tasks'
// branches are merged and pushed there. When it would not start (no
// computer, no folder for the project, offline, paused, the agent has no
// program), it says so with the way to fix it; the box stays usable.

import { Link } from "react-router";
import { useLive, useNow } from "@/data/live";
import { useMe } from "@/data/selectors";
import { outlookWords } from "@/detail/run-outlook";
import { inDesktopApp } from "@/settings/computers/this-computer-data";
import { t } from "@/lib/i18n";
import { useSettingsBase } from "@/settings/base";
import { useComputers } from "@/settings/computers/data";
import type { Member, Project } from "@/types/core";
import type { Outlook } from "@/types/runs";

/** Reasons a computer of the reader's can fix, on the computers' page. */
const ON_COMPUTERS = new Set(["no_computer", "no_folder", "offline", "paused"]);

/** How the computer the chat would start on merges and pushes its tasks' branches: known to its owner only. */
function useMergeWords(outlook: Outlook | undefined, projectId: string): string {
  const me = useMe().user_id;
  const starts = outlook?.outlook === "starts" && !!outlook.computer_id;
  const computers = useComputers(starts).data;
  const computer = starts ? computers?.find((c) => c.id === outlook.computer_id && c.owner_id === me) : undefined;
  const folder = computer?.folders?.find((f) => f.project_id === projectId);
  if (!folder || folder.mode !== "worktree") return "";
  return t(`chats.side.merge.${folder.merge ?? "auto"}.${folder.push ?? "after_merge"}`);
}

export function StartLine({ project, agent }: { project: Project; agent: Member }) {
  const now = useNow();
  const settings = useSettingsBase();
  // Read again as runs and members change, and on a beat: a computer coming or going is no event.
  const { data } = useLive<Outlook>(`/projects/${project.key}/run-outlook?agent=@${agent.handle}`, {
    only: ["run", "member", "project"],
    everyMs: 30_000,
  });
  const merges = useMergeWords(data, project.id);
  if (!data) return null;
  if (data.outlook === "starts") {
    const computer = data.computer || t("agents.run.theComputer");
    // A chat works in the main checkout of a worktree folder (its tasks in worktrees of their own), else in the folder.
    const where = t(data.mode === "worktree" ? "chats.start.whereMain" : "chats.start.where", { computer });
    return <p>{merges ? `${where} ${t("chats.start.tasks", { how: merges })}` : where}</p>;
  }
  // A chat not made yet is not closed: its project is archived, or new work there would start closed.
  const words =
    data.outlook === "task_closed"
      ? t("prompt.outlookClosed", { agent: `@${agent.handle}`, project: project.key })
      : outlookWords(data, agent, project.key, now);
  if (!words) return null;
  const fix = ON_COMPUTERS.has(data.outlook)
    ? {
        to: `${settings}/computers`,
        label: t(
          data.outlook === "no_computer" && inDesktopApp() ? "agents.computers.setUpHere" : "agents.waits.computers",
        ),
      }
    : data.outlook === "no_program"
      ? { to: `${settings}/agents`, label: t("chats.start.agents") }
      : null;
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
