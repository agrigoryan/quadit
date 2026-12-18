// A chat's own page (/:ws/chat/:key): its title, and under it the timeline
// and the comment box of a task's page (messages, run blocks, questions,
// what its tasks came to), opened at its newest entry. At the side: its
// agent, its project, where it runs, the tasks it handed off, New session,
// and to its person the archive and the trash. A chat has no properties.

import { type ReactNode, useRef, useState } from "react";
import { chatOwner } from "@/data/threads";
import { Archive, Ellipsis, RotateCcw, SquarePen, Trash2 } from "lucide-react";
import { Link, Navigate, useLocation, useParams } from "react-router";
import { archiveChat, renameChat, trashChat } from "@/chats/actions";
import { ChatTasks } from "@/chats/chat-tasks";
import { useCan } from "@/data/access";
import { useFindTask } from "@/data/find-task";
import { useReadWhenSeen } from "@/data/inbox-read";
import { useLookup, useMe, useMember, useRows, useSlug } from "@/data/selectors";
import { useTaskDetail } from "@/data/task-detail";
import { useRevealFromHash } from "@/detail/reveal-hash";
import { Timeline } from "@/detail/timeline";
import { NewSessionDialog, useFreshAgents } from "@/detail/transcript/new-session";
import { RunsAside } from "@/detail/transcript/run-aside";
import { useFileDrop } from "@/detail/file-drop";
import { placeWords } from "@/insights/agents/worktree-words";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { usePageTitle } from "@/lib/ui-state";
import { useComputers } from "@/settings/computers/data";
import { taskPath } from "@/nav/task-link";
import type { Chat } from "@/types/chats";
import { isOpenRun, type Run } from "@/types/runs";
import { Avatar } from "@/ui/avatar";
import { Button, IconButton } from "@/ui/button";
import { EmptyState } from "@/ui/empty";
import { LoadFailed } from "@/ui/load-gate";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/ui/menu";
import { ProjectGlyph } from "@/ui/project-glyph";
import { Loading } from "@/ui/spinner";

/**
 * The title, on one line at a section's size, cut with an ellipsis (a
 * chat's title starts as its first message), the whole in a tooltip; to
 * rename in place for one who may. Escape leaves it as it was.
 */
function ChatTitle({ chat, editable }: { chat: Chat; editable: boolean }) {
  const [draft, setDraft] = useState<string | null>(null);
  // Set by Escape before the box loses the focus: the blur that follows saves nothing.
  const cancelled = useRef(false);
  const type = "text-base font-semibold tracking-tight";
  if (!editable)
    return (
      <h2 title={chat.title} className={cx(type, "truncate py-0.5")}>
        {chat.title}
      </h2>
    );
  const save = () => {
    const next = (draft ?? chat.title).replace(/\s+/g, " ").trim();
    if (!cancelled.current && next && next !== chat.title) renameChat(chat, next);
    cancelled.current = false;
    setDraft(null);
  };
  return (
    <input
      aria-label={t("chats.rename")}
      title={chat.title}
      value={draft ?? chat.title}
      onChange={(e) => setDraft(e.target.value)}
      onBlur={save}
      onKeyDown={(e) => {
        if (e.key === "Enter") e.currentTarget.blur();
        if (e.key === "Escape") {
          cancelled.current = true;
          e.currentTarget.blur();
        }
      }}
      className={cx(
        type,
        "-mx-1 w-full truncate rounded-md bg-transparent px-1 py-0.5 outline-none hover:bg-hover focus:bg-hover",
      )}
    />
  );
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-h-7 items-center gap-2 text-sm">
      <span className="w-20 shrink-0 text-xs text-ink-3">{label}</span>
      <span className="flex min-w-0 items-center gap-1.5">{children}</span>
    </div>
  );
}

/**
 * What the chat's agent does with its tasks' finished branches in the main
 * checkout of the run shown (`run`, one in the main checkout only): merges
 * by itself or after the person approves, then pushes or not; as the
 * folder's settings are now on the computer (a run under way may have been
 * told others when it began), which only the computer's owner reads.
 * Nothing for anyone else.
 */
function MergePushLine({ chat, run }: { chat: Chat; run: Run | undefined }) {
  const me = useMe().user_id;
  const main = run?.runner_id && run.place?.mode === "main" ? run : undefined;
  // A run goes to the computers of the person it is for: only they may own its computer.
  const computers = useComputers(!!main && main.asked_by === me).data;
  const computer = main && computers?.find((c) => c.id === main.runner_id && c.owner_id === me);
  const folder = computer?.folders?.find((f) => f.project_id === chat.project_id && f.mode === "worktree");
  if (!folder) return null;
  return (
    <p className="text-xs text-ink-2">
      {t("chats.side.folderNow", {
        how: t(`chats.side.merge.${folder.merge ?? "auto"}.${folder.push ?? "after_merge"}`),
      })}
    </p>
  );
}

/**
 * Where the chat's agent runs: its run at work (as a task's side shows it), else where its last one ran; and
 * for that one run, chosen once here, how its folder merges and pushes.
 */
function WhereItRuns({ chat }: { chat: Chat }) {
  const runs = useRows("runs");
  const working = runs
    .filter((r) => r.thread_id === chat.thread_id && (r.state === "claimed" || r.state === "running"))
    .reduce<Run | undefined>((a, b) => (!a || b.requested_at > a.requested_at ? b : a), undefined);
  const last = runs
    .filter((r) => r.thread_id === chat.thread_id && !isOpenRun(r) && r.runner_id)
    .reduce<Run | undefined>((a, b) => (!a || (b.ended_at ?? 0) > (a.ended_at ?? 0) ? b : a), undefined);
  return (
    <section aria-labelledby="chat-where" className="flex flex-col gap-1">
      <h3 id="chat-where" className="text-xs font-medium text-ink-3">
        {t("chats.side.where")}
      </h3>
      {working ? (
        <div className="-mx-4 md:-mx-6 lg:-mx-5 [&>div]:border-t-0 [&>div]:py-1">
          <RunsAside threadId={chat.thread_id} />
        </div>
      ) : last ? (
        <p className="text-xs text-ink-2">
          {placeWords(last) || t("chats.side.ranOn", { computer: last.machine_name || t("agents.run.theComputer") })}
        </p>
      ) : (
        <p className="text-xs text-ink-2">{t("chats.side.notRunYet")}</p>
      )}
      <MergePushLine chat={chat} run={working ?? last} />
    </section>
  );
}

/** More of what the chat's person may do: the trash (the archive has its own button, and the banner takes it back out). */
function ChatActions({ chat }: { chat: Chat }) {
  return (
    <Menu>
      <MenuTrigger asChild>
        <IconButton label={t("chats.actions")} size="sm">
          <Ellipsis className="size-4" aria-hidden />
        </IconButton>
      </MenuTrigger>
      <MenuContent align="end">
        <MenuItem icon={<Trash2 />} danger onSelect={() => trashChat(chat, true)}>
          {t("chats.delete")}
        </MenuItem>
      </MenuContent>
    </Menu>
  );
}

function ChatSide({ chat }: { chat: Chat }) {
  const slug = useSlug();
  const agent = useMember(chat.agent_id);
  const project = useLookup("projects")[chat.project_id];
  const can = useCan();
  const fresh = useFreshAgents(chatOwner(chat)).filter((id) => id === chat.agent_id);
  const [renewing, setRenewing] = useState<string | null>(null);
  const keeps = can.keepChat(chat) && !chat.deleted_at;
  return (
    <div className="flex flex-col gap-4 px-4 py-4 md:px-6 lg:px-5">
      <div className="flex flex-col">
        <Fact label={t("chats.side.agent")}>
          <Avatar member={agent} size="xs" />
          <span className="truncate">{agent ? agent.name : t("common.agent")}</span>
        </Fact>
        {project && (
          <Fact label={t("chats.side.project")}>
            <ProjectGlyph project={project} />
            <Link to={`/${slug}/p/${project.key}/tasks`} className="truncate hover:underline">
              {project.name}
            </Link>
          </Fact>
        )}
      </div>
      <WhereItRuns chat={chat} />
      <ChatTasks chat={chat} />
      {(fresh.length > 0 || keeps) && (
        <div className="flex flex-wrap items-center gap-1 border-t border-line pt-3">
          {fresh.length > 0 && !chat.archived_at && (
            <Button variant="ghost" size="sm" onClick={() => setRenewing(fresh[0] ?? null)}>
              <SquarePen className="size-3.5" aria-hidden />
              {t("chats.newSession")}
            </Button>
          )}
          {keeps && !chat.archived_at && (
            <Button variant="ghost" size="sm" onClick={() => archiveChat(chat, true)}>
              <Archive className="size-3.5" aria-hidden />
              {t("chats.archive")}
            </Button>
          )}
          {keeps && <ChatActions chat={chat} />}
        </div>
      )}
      <NewSessionDialog task={chatOwner(chat)} agentId={renewing} onClose={() => setRenewing(null)} />
    </div>
  );
}

function Banner({ chat }: { chat: Chat }) {
  const can = useCan();
  const keeps = can.keepChat(chat);
  if (chat.deleted_at)
    return (
      <output className="flex shrink-0 items-center gap-2 border-b border-line bg-danger-soft px-4 py-2 text-sm text-danger md:px-6">
        <Trash2 className="size-4 shrink-0" aria-hidden />
        <span className="min-w-0 flex-1">{t("chats.trashed")}</span>
        {keeps && (
          <Button size="sm" onClick={() => trashChat(chat, false)}>
            <RotateCcw className="size-3.5" aria-hidden />
            {t("chats.restore")}
          </Button>
        )}
      </output>
    );
  if (chat.archived_at)
    return (
      <output className="flex shrink-0 items-center gap-2 border-b border-line bg-sunken px-4 py-2 text-sm text-ink-2 md:px-6">
        <Archive className="size-4 shrink-0" aria-hidden />
        <span className="min-w-0 flex-1">{t("chats.archived")}</span>
        {keeps && (
          <Button size="sm" onClick={() => archiveChat(chat, false)}>
            {t("chats.unarchive")}
          </Button>
        )}
      </output>
    );
  return null;
}

function ChatBody({ chat }: { chat: Chat }) {
  const status = useTaskDetail(chat.id);
  useRevealFromHash(chat.id);
  useReadWhenSeen({ chatId: chat.id, threadId: chat.thread_id, ready: status === "ready" && !chat.deleted_at });
  usePageTitle(chat.title);
  const drop = useFileDrop(chatOwner(chat));
  const can = useCan();
  const waiting = status === "waiting";
  const loading = status === "loading" || waiting;
  return (
    // Bounded by the page (as a task's own page is), so that its scroller scrolls; marked as a task's page, so
    // that an address's #decision-… or #comment-… is brought into view and lit.
    <div {...drop.handlers} data-task-page className="relative flex h-full min-h-0 flex-col">
      <Banner chat={chat} />
      <div data-task-scroll className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
        <div className="mx-auto max-w-[78rem] lg:grid lg:min-h-full lg:grid-cols-[minmax(0,1fr)_19rem] lg:grid-rows-[auto_1fr]">
          <div className="px-4 pt-4 pb-3 md:px-6 lg:px-10 lg:pt-7 lg:pb-5">
            <ChatTitle chat={chat} editable={can.keepChat(chat) && !chat.deleted_at} />
            {!loading && status !== "ready" && (
              <p role="alert" className="mt-2 text-sm text-danger">
                {t("detail.loadFailed")}: {status}
              </p>
            )}
          </div>
          <aside
            aria-label={chat.title}
            className="border-t border-line lg:col-start-2 lg:row-span-2 lg:row-start-1 lg:border-t-0 lg:border-l"
          >
            <div className="lg:sticky lg:top-0 lg:max-h-[calc(100dvh-5.5rem)] lg:overflow-y-auto lg:overscroll-contain">
              <ChatSide chat={chat} />
            </div>
          </aside>
          <div className="lg:col-start-1 lg:px-4">
            <Timeline
              task={chatOwner(chat)}
              loading={loading}
              waiting={waiting}
              openAtEnd
              title={t("chats.conversation")}
            />
          </div>
        </div>
      </div>
      {drop.note}
    </div>
  );
}

/** The page at /:ws/chat/:key. A task's key here goes to the task. */
export function ChatPage() {
  const key = (useParams().key ?? "").toUpperCase();
  const slug = useSlug();
  const location = useLocation();
  const find = useFindTask(key);
  if (find.task) return <Navigate to={taskPath(slug, find.task.key) + location.hash} replace />;
  if (find.chat) return <ChatBody key={find.chat.id} chat={find.chat} />;
  if (find.looking) return <Loading />;
  if (find.error) return <LoadFailed error={find.error} onRetry={find.retry} />;
  return <EmptyState title={t("chats.notFound")} hint={t("chats.notFoundHint")} />;
}
