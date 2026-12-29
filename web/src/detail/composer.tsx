// The comment box at the end of a task's timeline (a chat has its own,
// chats/chat-composer.tsx). Files can be attached by button, paste or drop,
// and the task can be handed to someone in the same send. While what is
// written addresses an agent, a line says what sending it would do. Its menu starts an agent's conversation on the task afresh
// (detail/transcript/new-session.tsx). The draft survives closing the
// panel until it is sent.
// Escape leaves the box with the draft kept, so the next key is the task's
// (Escape again closes it); Ctrl+M comes back to it (detail/comment-box.ts).

import { useRef, useState } from "react";
import { CircleSlash, CornerDownRight, MoreHorizontal, SquarePen } from "lucide-react";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { mayBeGivenWork, useCan } from "@/data/access";
import { useMe, useMember, useMembers } from "@/data/selectors";
import { readyFiles } from "@/data/comment-files";
import type { TaskOwner } from "@/data/threads";
import { addDraftFiles, createComment, editDraft, EMPTY_DRAFT, useDrafts } from "@/detail/comment-actions";
import { nameOf } from "@/detail/data";
import { RunOutlooks, useAddressed } from "@/detail/run-outlook";
import { StopAndSend, useWorking } from "@/detail/stop-and-send";
import { NewSessionDialog, useFreshAgents } from "@/detail/transcript/new-session";
import { memberItems } from "@/tasks/property-picker";
import type { Run } from "@/types/runs";
import { Avatar } from "@/ui/avatar";
import { Button, IconButton } from "@/ui/button";
import { CommentButtons } from "@/ui/comment-buttons";
import { useDropFiles, WaitingFiles } from "@/ui/comment-files";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/ui/menu";
import { MentionTextarea } from "@/ui/mention-textarea";
import { Picker } from "@/ui/picker";

const NOBODY = "none";

export function Composer({ task }: { task: TaskOwner }) {
  const me = useMe();
  const can = useCan();
  // The task may be handed to those who may read its project.
  const members = useMembers().filter((m) => mayBeGivenWork(m, task.row.project_id));
  const draft = useDrafts((s) => s.drafts[task.row.id]) ?? EMPTY_DRAFT;
  const handTo = useMember(draft.handTo ?? undefined);
  const addFiles = (files: File[]) => addDraftFiles(task.row.id, files);
  const { over, drop } = useDropFiles(addFiles);
  const box = useRef<HTMLTextAreaElement>(null);
  const fresh = useFreshAgents(task);
  const allMembers = useMembers();
  const [freshing, setFreshing] = useState<string | null>(null);
  const menuButton = useRef<HTMLButtonElement>(null);

  const { files, uploading } = readyFiles(draft.files);
  const canSend = draft.body.trim() !== "" && !uploading;

  const agents = useAddressed({ task, body: draft.body, handTo: draft.handTo });
  const working = useWorking(
    task.row.thread_id,
    agents.map((a) => a.user_id),
  );

  function submit(stops: Run[] = []) {
    if (!canSend) return;
    createComment({
      on: { task: task.row },
      body: draft.body.trim(),
      files,
      handTo: draft.handTo,
      stops,
    });
    editDraft(task.row.id, () => EMPTY_DRAFT);
  }

  return (
    <div
      {...drop}
      className={cx(
        "rounded-lg border bg-surface transition-colors focus-within:border-accent focus-within:ring-2 focus-within:ring-accent/25",
        over ? "border-accent ring-2 ring-accent/25" : "border-line-strong",
      )}
    >
      <MentionTextarea
        ref={box}
        bare
        aria-label={t("comment.label")}
        placeholder={t("comment.placeholder")}
        value={draft.body}
        projectId={task.row.project_id}
        onChange={(body) => editDraft(task.row.id, (d) => ({ ...d, body }))}
        onSubmit={() => submit()}
        onFiles={addFiles}
        onKeyDown={(e) => {
          if (e.key === "Escape") e.currentTarget.blur();
        }}
        data-comment-box
        className="block min-h-16 px-3 pt-2.5 pb-1 text-sm leading-[1.375rem]"
      />

      <WaitingFiles
        files={draft.files}
        onRemove={(key) => editDraft(task.row.id, (d) => ({ ...d, files: d.files.filter((f) => f.key !== key) }))}
        className="px-3 pb-1.5"
      />

      <RunOutlooks task={task} body={draft.body} handTo={draft.handTo ?? null} className="px-3 pb-1" />

      <div className="flex items-center gap-0.5 px-1.5 pb-1.5">
        <Picker
          label={t("comment.handTo")}
          placeholder={t("comment.handTo")}
          value={draft.handTo ?? NOBODY}
          items={[
            {
              id: NOBODY,
              label: t("comment.handToNobody"),
              icon: <CircleSlash className="size-3.5 text-ink-3" aria-hidden />,
            },
            ...memberItems(members, me.user_id),
          ]}
          onPick={(id) => editDraft(task.row.id, (d) => ({ ...d, handTo: id === NOBODY ? null : id }))}
        >
          <Button variant="ghost" size="sm" className={cx("mr-auto min-w-0 max-md:h-9", handTo && "text-ink")}>
            {handTo ? <Avatar member={handTo} size="xs" /> : <CornerDownRight className="size-3.5" aria-hidden />}
            <span className="truncate">
              {!handTo
                ? t("comment.handTo")
                : handTo.user_id === me.user_id
                  ? t("comment.willWaitOnYou")
                  : t("comment.willWaitOn", { name: nameOf(handTo) })}
            </span>
          </Button>
        </Picker>
        {fresh.length > 0 && (
          <Menu>
            <MenuTrigger asChild>
              <IconButton ref={menuButton} label={t("comment.more")} size="sm" className="max-md:size-9">
                <MoreHorizontal className="size-3.5" />
              </IconButton>
            </MenuTrigger>
            <MenuContent align="end">
              {fresh.map((agentId) => {
                const agent = allMembers.find((m) => m.user_id === agentId);
                return (
                  <MenuItem key={agentId} icon={<SquarePen />} onSelect={() => setFreshing(agentId)}>
                    {t("transcript.freshWith", { agent: agent ? `@${agent.handle}` : t("common.agent") })}
                  </MenuItem>
                );
              })}
            </MenuContent>
          </Menu>
        )}
        {canSend && working.length > 0 && can.edit(task.row.project_id) && (
          <StopAndSend onClick={() => submit(working)} />
        )}
        <CommentButtons
          box={box}
          onFiles={addFiles}
          sendLabel={t("comment.send")}
          canSend={canSend}
          onSend={() => submit()}
        />
      </div>
      <NewSessionDialog
        task={task}
        agentId={freshing}
        onClose={() => setFreshing(null)}
        finalFocus={() => menuButton.current ?? box.current}
      />
    </div>
  );
}
