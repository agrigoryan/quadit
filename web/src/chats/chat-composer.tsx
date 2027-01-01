// The message box docked at the foot of a chat: large, growing with what is
// written up to a limit, then scrolling. Enter sends, Shift+Enter is a new
// line (a mention being picked takes Enter first); Escape leaves the box
// with the draft kept. Under the text, a row: the chat's agent, the
// model and level of its replies, what keeps it from answering now, if
// anything (the chat's run outlook), attach, mention, and
// Send, which is Stop while a run of the chat is open (a message written
// then is still sent with Enter or its own button, and reaches the agent as
// it works; "Stop and send" stops it first). With no agent chosen yet the row
// has the picker in its place, and Send opens it: the message goes to the
// agent picked. Files come by the button, by paste, or dropped on the page.
// The draft is kept until it is sent, as a task's is.

import { useRef, useState } from "react";
import { ArrowUp, AtSign, Square } from "lucide-react";
import { setChatAgent, setChatModel } from "@/chats/actions";
import { runOfThread } from "@/chats/marks";
import { ChatAgentPicker, useAnsweringAgent } from "@/chats/chat-agent";
import { useCan } from "@/data/access";
import { useModelsFor } from "@/data/agent-models";
import { readyFiles } from "@/data/comment-files";
import { useMember, useRows } from "@/data/selectors";
import { useStore } from "@/data/store";
import { chatOwner } from "@/data/threads";
import { addDraftFiles, createComment, editDraft, EMPTY_DRAFT, useDrafts } from "@/detail/comment-actions";
import { OutlookLine } from "@/detail/run-outlook";
import { StopAndSend, useWorking } from "@/detail/stop-and-send";
import { askToStop } from "@/detail/transcript/run-stop";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import type { Chat } from "@/types/chats";
import { isOpenRun, type Run } from "@/types/runs";
import { Avatar } from "@/ui/avatar";
import { IconButton } from "@/ui/button";
import { AttachButton, useDropFiles, WaitingFiles } from "@/ui/comment-files";
import { MentionTextarea, startMention } from "@/ui/mention-textarea";
import { ModelPicker } from "@/ui/model-picker";
import { Tooltip } from "@/ui/tooltip";

/** The chat's open run, the one at work before one that waits for it: what Stop stops. */
function useOpenRun(chat: Chat): Run | undefined {
  return runOfThread(useRows("runs").filter(isOpenRun), chat.thread_id);
}

const round =
  "flex size-8 shrink-0 items-center justify-center rounded-full transition-colors max-md:size-9 aria-disabled:opacity-60";

/** Stop the chat's run: in order, shown at once; Force stop is offered in its turn while a stop is under way. */
function StopButton({ run, chat }: { run: Run; chat: Chat }) {
  const agent = useMember(run.agent_id);
  const me = useStore((s) => s.me?.user_id);
  const stopping = !!run.stop_requested_at || !!run.forced;
  const handle = agent ? `@${agent.handle}` : t("common.agent");
  const label = stopping ? t("agents.run.stopping") : t("agents.run.stopLabel", { agent: handle, key: chat.key });
  return (
    <Tooltip label={stopping ? t("agents.run.stopping") : t("chats.stop")}>
      <button
        type="button"
        aria-label={label}
        aria-disabled={stopping || undefined}
        onClick={stopping ? undefined : () => askToStop(run, me)}
        className={cx(round, "bg-ink text-canvas hover:opacity-90")}
      >
        <Square className="size-3 fill-current" aria-hidden />
      </button>
    </Tooltip>
  );
}

export function ChatComposer({ chat }: { chat: Chat }) {
  const task = chatOwner(chat);
  const draft = useDrafts((s) => s.drafts[chat.id]) ?? EMPTY_DRAFT;
  const addFiles = (files: File[]) => addDraftFiles(chat.id, files);
  const { over, drop } = useDropFiles(addFiles);
  const box = useRef<HTMLTextAreaElement>(null);
  const agent = useAnsweringAgent(chat);
  const models = useModelsFor(agent);
  /** The picker is open: since Send was pressed with no agent to send to (then the pick sends), or by itself. */
  const [picking, setPicking] = useState<"send" | "pick" | null>(null);
  const can = useCan();
  const run = useOpenRun(chat);
  const { files, uploading } = readyFiles(draft.files);
  const canSend = draft.body.trim() !== "" && !uploading;
  const handle = agent ? `@${agent.handle}` : t("common.agent");
  // Stop takes Send's place while a run is open; written meanwhile, the message keeps its own button.
  const stops = !!run && can.edit(chat.project_id);

  const working = useWorking(chat.thread_id, agent ? [agent.user_id] : []);

  function submit(stops: Run[] = []) {
    if (!canSend) return;
    if (!agent) return setPicking("send");
    // The only agent there is needs no picking; what is chosen here is remembered.
    if (!chat.agent_id) setChatAgent(chat, agent.user_id);
    post(agent.user_id, stops);
  }

  /** Sends what is written for the agent shown. Refused since another answers by now, it is back in the box, unless something else is. */
  function post(agentId: string, stops: Run[] = []) {
    const sent = draft;
    editDraft(chat.id, () => EMPTY_DRAFT);
    createComment({
      on: { chat },
      body: sent.body.trim(),
      files,
      agentId,
      stops,
      onRefused: (reason) => {
        if (reason === "agent_changed" || reason === "no_agent")
          editDraft(chat.id, (now) => (now.body === "" && now.files.length === 0 ? sent : now));
      },
    });
  }

  const send = (
    <Tooltip label={t("chats.send")} hint="Enter">
      <button
        type="button"
        aria-label={t("comment.send")}
        disabled={!canSend}
        onClick={() => submit()}
        className={cx(round, canSend ? "bg-accent text-accent-ink hover:bg-accent-hover" : "bg-sunken text-ink-3")}
      >
        <ArrowUp className="size-4" aria-hidden />
      </button>
    </Tooltip>
  );

  return (
    <div
      {...drop}
      className={cx(
        "rounded-2xl border bg-surface shadow-sm transition-colors focus-within:border-accent focus-within:ring-2 focus-within:ring-accent/25",
        over ? "border-accent ring-2 ring-accent/25" : "border-line-strong",
      )}
    >
      <MentionTextarea
        ref={box}
        bare
        aria-label={t("chats.messageLabel")}
        placeholder={agent ? t("chats.message", { agent: handle }) : t("chats.messageAny")}
        value={draft.body}
        projectId={chat.project_id}
        onChange={(body) => editDraft(chat.id, (d) => ({ ...d, body }))}
        submitOnEnter
        onSubmit={() => submit()}
        onFiles={addFiles}
        onKeyDown={(e) => {
          if (e.key === "Escape") e.currentTarget.blur();
        }}
        data-comment-box
        className="block max-h-[40dvh] min-h-14 overflow-y-auto! px-4 pt-3 pb-1 text-[0.9375rem] leading-6"
      />

      <WaitingFiles
        files={draft.files}
        onRemove={(key) => editDraft(chat.id, (d) => ({ ...d, files: d.files.filter((f) => f.key !== key) }))}
        className="px-4 pb-1.5"
      />

      <div className="flex items-center gap-1 px-2 pb-2">
        <div className="flex min-w-0 flex-1 items-center gap-1.5 pl-1.5 text-xs text-ink-2 max-md:flex-wrap">
          {agent ? (
            <>
              <Avatar member={agent} size="xs" />
              <span className="shrink-0 font-medium text-ink">{agent.name}</span>
              {can.keepChat(chat) && (
                <ModelPicker
                  models={models}
                  base={agent}
                  own={t("works.own")}
                  model={chat.model ?? ""}
                  effort={chat.effort ?? ""}
                  look="bare"
                  onPick={(choice) => setChatModel(chat, agent.user_id, choice)}
                />
              )}
            </>
          ) : (
            <ChatAgentPicker
              chat={chat}
              open={!!picking}
              onOpenChange={(open) => setPicking(open ? "pick" : null)}
              onPicked={picking === "send" ? (agentId) => post(agentId) : undefined}
            />
          )}
          {agent && (
            // What keeps it from answering, as the server works it out now.
            <div
              aria-live="polite"
              className="min-w-0 truncate max-md:order-first max-md:basis-full max-md:empty:hidden [&>p]:block [&>p]:truncate [&_svg]:hidden"
            >
              <OutlookLine task={task} agent={agent} />
            </div>
          )}
        </div>
        <AttachButton size="sm" onFiles={addFiles} className="max-md:size-9" />
        <IconButton
          size="sm"
          label={t("comment.mention")}
          className="max-md:size-9"
          // The cursor stays where it is in the text, for the "@" to go there.
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => box.current && startMention(box.current)}
        >
          <AtSign className="size-3.5" />
        </IconButton>
        {stops && run ? (
          <>
            {canSend && working.length > 0 && <StopAndSend onClick={() => submit(working)} />}
            {canSend && send}
            <StopButton run={run} chat={chat} />
          </>
        ) : (
          send
        )}
      </div>
    </div>
  );
}
