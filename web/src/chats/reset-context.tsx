// Reset context, at a chat's side: the agents start afresh from here. What
// was said stays for people to read, with a line where it was reset; no
// agent is given it. Offered once an agent has run in the chat, and held
// back while a reply is in progress or waits to start (the server refuses
// it then).

import { useState } from "react";
import { RotateCcw } from "lucide-react";
import { resetChat } from "@/chats/actions";
import { useCan } from "@/data/access";
import { useRows } from "@/data/selectors";
import { t } from "@/lib/i18n";
import type { Chat } from "@/types/chats";
import { isOpenRun } from "@/types/runs";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";

export function ResetContext({ chat }: { chat: Chat }) {
  const runs = useRows("runs").filter((r) => r.thread_id === chat.thread_id);
  const [asking, setAsking] = useState(false);
  if (!useCan().keepChat(chat) || runs.length === 0) return null;
  const replying = runs.some(isOpenRun);
  return (
    <div className="flex flex-col items-start gap-1 border-t border-line pt-3">
      <Button variant="ghost" size="sm" disabled={replying} onClick={() => setAsking(true)}>
        <RotateCcw className="size-3.5" aria-hidden />
        {t("chats.reset")}
      </Button>
      {replying && <p className="px-2 text-xs text-ink-3">{t("chats.reset.replying")}</p>}
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={t("chats.reset.title")}
        body={t("chats.reset.body")}
        confirm={t("chats.reset")}
        safe
        onConfirm={() => resetChat(chat)}
      />
    </div>
  );
}
