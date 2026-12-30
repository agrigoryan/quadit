// What the parts of an agent's page share: a part under its heading with a
// count, and the link that says what a run or a question is on.

import type { ReactNode } from "react";
import { Link } from "react-router";
import { useChatNames } from "@/data/chat-name";
import { isChat, type TaskOrChat } from "@/data/threads";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { useParentLink } from "@/nav/task-link";

export function PageSection({ title, count, children }: { title: string; count?: number; children: ReactNode }) {
  return (
    <section aria-label={title} className="border-b border-line px-4 py-4 last:border-b-0">
      <h2 className="mb-2 flex items-baseline gap-2 text-sm font-semibold">
        {title}
        {!!count && <span className="text-xs font-normal text-ink-3 tnum">{count}</span>}
      </h2>
      <div className="max-w-4xl">{children}</div>
    </section>
  );
}

/** The task by its key and title, or the chat by its name: opens it. */
export function OnLink({ parent, className }: { parent: TaskOrChat; className?: string }) {
  const link = useParentLink(parent);
  const chatName = useChatNames();
  const title = isChat(parent) ? t("chats.inChat", { title: chatName(parent.row) }) : parent.row.title;
  return (
    <Link
      {...link}
      title={title}
      className={cx("min-w-0 truncate text-sm font-medium underline-offset-2 hover:underline", className)}
    >
      {!isChat(parent) && <span className="mr-1.5 text-xs font-normal text-ink-3 tnum">{parent.row.key}</span>}
      {title}
    </Link>
  );
}
