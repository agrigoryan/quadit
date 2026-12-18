// A chat being started, as its page will show it: its title in the header,
// the first message as the reader's bubble, and its agent "Starting" under
// it, the message box docked at the foot. The new chat turns into this when
// its first message is sent, and the chat's page shows it until the chat's
// row and contents arrive; laid out as the chat's page is, so that nothing
// moves when they do.

import { Loader } from "lucide-react";
import { MessageBubble } from "@/chats/message-bubble";
import { type StartingChat, titleFrom } from "@/chats/starting";
import { useMe, useMember } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { usePageTitle } from "@/lib/ui-state";
import type { Chat } from "@/types/chats";
import type { Message } from "@/types/core";

/** The first message and the agent starting: what the conversation holds before its contents arrive. */
export function StartingItems({ chat }: { chat: StartingChat }) {
  const me = useMe().user_id;
  const agent = useMember(chat.agentId);
  const message = {
    id: `starting-${chat.id}`,
    thread_id: "",
    kind: "plain",
    author_id: me,
    body: chat.message,
    created_at: chat.at,
  } as Message;
  return (
    <ol role="log" aria-live="off" aria-label={t("chats.conversation")} className="flex flex-col gap-6">
      <li>
        <MessageBubble
          item={{ kind: "message", id: message.id, message, mine: true }}
          on={{ chat: { project_id: chat.projectId } as Chat }}
          files={[]}
          readOnly
        />
      </li>
      <li>
        <article aria-label={t("chats.turn.label", { agent: agent?.name ?? t("common.agent") })}>
          <p className="flex min-h-7 items-center gap-1.5 text-sm text-ink-2">
            <Loader className="size-3.5 animate-spin text-accent-text [animation-duration:2.4s]" aria-hidden />
            {t("chats.mark.starting")}
          </p>
        </article>
      </li>
    </ol>
  );
}

/** The whole page of a chat being started. */
export function StartingChatView({ chat }: { chat: StartingChat }) {
  usePageTitle(titleFrom(chat.message), t("chats.nav"));
  return (
    <div className="relative flex h-full min-h-0 flex-col">
      <header className="flex h-12 shrink-0 items-center gap-3 border-b border-line px-4 md:px-6">
        <h2 className="min-w-0 flex-1 truncate py-0.5 text-base font-semibold tracking-tight">
          {titleFrom(chat.message)}
        </h2>
      </header>
      <div className="flex min-h-0 flex-1 flex-col">
        <div className="min-h-0 flex-1 overflow-y-auto">
          <div className="mx-auto flex w-full max-w-3xl flex-col px-4 pt-6 pb-6 md:px-6">
            <StartingItems chat={chat} />
          </div>
        </div>
        <div className="mx-auto w-full max-w-3xl shrink-0 px-4 pb-4 md:px-6">
          {/* The box is the chat's once it is made: here only its place. */}
          <div aria-hidden className="h-[6.75rem] rounded-2xl border border-line-strong bg-surface" />
        </div>
      </div>
    </div>
  );
}
