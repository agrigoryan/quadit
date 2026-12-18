// A task the chat's agent handed off, as a card under the turn that made it:
// its key, its title, who has it, and where it is in a word (working while
// a run of it works, merged once its branch is in its base, done or
// canceled once closed, else its status), live as the copy changes.
// Clicking it opens the task.

import { Link } from "react-router";
import type { ChatTask } from "@/chats/data";
import { useLookupEvenIfGone, useMember } from "@/data/selectors";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { useTaskLink } from "@/nav/task-link";
import { Avatar } from "@/ui/avatar";
import { StatusIcon } from "@/ui/icons";
import type { Status } from "@/types/core";

/** Where the task is, in a word, and whether it is at work. */
function stateOf({ run, tree }: ChatTask, status: Status | undefined) {
  if (run && (run.state === "claimed" || run.state === "running"))
    return { word: t("chats.task.working"), working: true };
  if (tree?.end_state === "merged") return { word: t("chats.task.merged"), working: false };
  if (status?.category === "done") return { word: t("chats.task.done"), working: false };
  if (status?.category === "canceled") return { word: t("chats.task.canceled"), working: false };
  return { word: status?.name ?? "", working: false };
}

export function TaskCard({ item }: { item: ChatTask }) {
  const { task } = item;
  const link = useTaskLink(task);
  const status = useLookupEvenIfGone("statuses")[task.status_id];
  const assignee = useMember(task.assignee_id);
  const state = stateOf(item, status);
  return (
    <li>
      <Link
        {...link}
        data-task-card={task.key}
        className="flex min-h-10 items-center gap-2.5 rounded-lg border border-line bg-surface px-3 py-2 text-sm hover:bg-hover focus-visible:outline-2 focus-visible:outline-accent"
      >
        {status && <StatusIcon category={status.category} title={status.name} className="shrink-0" />}
        <span className="shrink-0 text-xs text-ink-3 tnum">{task.key}</span>
        <span className="min-w-0 flex-1 truncate text-ink">{task.title}</span>
        <span className={cx("shrink-0 text-xs", state.working ? "font-medium text-accent-text" : "text-ink-2")}>
          {state.word}
        </span>
        <span className="flex shrink-0 items-center gap-1.5 text-xs text-ink-2">
          <Avatar member={assignee} size="xs" />
          <span className="max-w-28 truncate max-sm:hidden">{assignee ? assignee.name : t("chats.task.nobody")}</span>
        </span>
      </Link>
    </li>
  );
}
