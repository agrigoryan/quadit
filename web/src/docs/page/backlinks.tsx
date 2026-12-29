import { useMemo } from "react";
import { MessageSquare } from "lucide-react";
import { t } from "@/lib/i18n";
import { useChatNames } from "@/data/chat-name";
import { useLookup, useLookupEvenIfGone } from "@/data/selectors";
import { useRestLoaded } from "@/data/store";
import { PageIcon, docTitle } from "@/ui/page-name";
import { openChat, openDoc, openTask } from "@/docs/nav";
import { useDocsStore } from "@/docs/store";
import { Dialog } from "@/ui/dialog";
import { StatusIcon } from "@/ui/icons";

const NONE: never[] = [];

export interface Backlink {
  kind: "task" | "doc";
  id: string;
  /** Where in a task the mention is, when it is not in the task's own text. */
  where?: "comment" | "decision";
}

/** Where on a task a mention was, by the kind of row it is in: a message is said as a comment. */
const WHERE: Record<string, Backlink["where"]> = { message: "comment", decision: "decision" };

/** The tasks and pages that mention a page, each once: a task is named whether its text, a comment or a decision on it does. */
export function useBacklinks(docId: string): Backlink[] {
  const refs = useDocsStore((s) => s.meta[docId]?.mentioned_in) ?? NONE;
  return useMemo(() => {
    const seen = new Map<string, Backlink>();
    for (const ref of refs) {
      const kind = ref.from_scope_type === "task" ? "task" : ref.from_scope_type === "doc" ? "doc" : null;
      if (!kind || ref.from_scope_id === docId) continue;
      const where = kind === "task" ? WHERE[ref.from_type] : undefined;
      const had = seen.get(ref.from_scope_id);
      // The task's own text mentioning the page says more than a comment on it doing so.
      if (!had) seen.set(ref.from_scope_id, { kind, id: ref.from_scope_id, where });
      else if (!where) had.where = undefined;
    }
    return [...seen.values()];
  }, [refs, docId]);
}

export function BacklinksDialog({ docId, open, onClose }: { docId: string; open: boolean; onClose: () => void }) {
  const links = useBacklinks(docId);
  const tasks = useLookup("tasks");
  // A trashed or archived task is known, only not listed.
  const known = useLookupEvenIfGone("tasks");
  // A chat that names the page is listed as the chat.
  const chats = useLookup("chats");
  const knownChats = useLookupEvenIfGone("chats");
  // The status a task is in, one deleted since included.
  const statuses = useLookupEvenIfGone("statuses");
  const restLoaded = useRestLoaded();
  const docs = useLookup("docs");
  const row = "flex h-8 w-full items-center gap-2 rounded-sm px-2 text-left text-sm hover:bg-hover";
  const chatName = useChatNames();
  // A task that is not in the copy: finished and still on its way, or in a project this person cannot see.
  const unknown = links.filter((l) => l.kind === "task" && !known[l.id] && !knownChats[l.id]).length;
  const shown = links.filter((l) => (l.kind === "task" ? !!tasks[l.id] || !!chats[l.id] : !!docs[l.id]));
  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()} title={t("docs.backlinks.title")} size="sm">
      {shown.length === 0 && unknown === 0 ? (
        <p className="py-4 text-center text-sm text-ink-3">{t("docs.backlinks.none")}</p>
      ) : (
        <ul className="-mx-2">
          {shown.map((link) => {
            const chat = link.kind === "task" ? chats[link.id] : undefined;
            if (chat)
              return (
                <li key={link.id}>
                  <button
                    type="button"
                    className={row}
                    onClick={() => {
                      onClose();
                      openChat(chat.key);
                    }}
                  >
                    <MessageSquare className="size-4 shrink-0 text-ink-3" aria-hidden />
                    <span className="min-w-0 flex-1 truncate">{t("chats.inChat", { title: chatName(chat) })}</span>
                  </button>
                </li>
              );
            if (link.kind === "task") {
              const task = tasks[link.id];
              if (!task) return null;
              return (
                <li key={link.id}>
                  <button
                    type="button"
                    className={row}
                    onClick={() => {
                      onClose();
                      openTask(task.key);
                    }}
                  >
                    <StatusIcon category={statuses[task.status_id]?.category ?? "backlog"} />
                    <span className="shrink-0 text-xs font-medium text-ink-2 tnum">{task.key}</span>
                    <span className="min-w-0 flex-1 truncate">{task.title}</span>
                    {link.where && (
                      <span className="shrink-0 text-xs text-ink-3">
                        {t(link.where === "comment" ? "docs.backlinks.inComment" : "docs.backlinks.inDecision")}
                      </span>
                    )}
                  </button>
                </li>
              );
            }
            const doc = docs[link.id];
            if (!doc) return null;
            return (
              <li key={link.id}>
                <button
                  type="button"
                  className={row}
                  onClick={() => {
                    onClose();
                    openDoc(doc.id);
                  }}
                >
                  <PageIcon doc={doc} />
                  <span className="min-w-0 flex-1 truncate">{docTitle(doc)}</span>
                </button>
              </li>
            );
          })}
          {unknown > 0 && (
            <li className="px-2 py-1.5 text-xs text-ink-3">
              {restLoaded ? t("docs.backlinks.hidden", { n: unknown }) : t("docs.backlinks.loading")}
            </li>
          )}
        </ul>
      )}
    </Dialog>
  );
}
