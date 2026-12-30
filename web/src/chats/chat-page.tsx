// A chat's own page: a project's at /:ws/p/KEY/chat, the reader's own (the
// workspace chat) at /:ws/chat. /:ws/chat/C-N, which links in texts and the
// inbox carry, leads to the same pages. A header (the agent that answers,
// to pick another; how many tasks came from here; the side panel's switch),
// and under it the conversation (chats/conversation.tsx), which fills the
// page down to the message box docked at its foot. The side panel says
// where the agent runs, its schedules, the tasks handed off, and holds Reset context; it
// starts closed on a narrow window, and stays as the reader leaves it.

import { type ReactNode, useEffect, useState } from "react";
import { PanelRight } from "lucide-react";
import { Link, Navigate, useLocation, useParams } from "react-router";
import { ChatAgentPicker } from "@/chats/chat-agent";
import { ChatTasks } from "@/chats/chat-tasks";
import { Conversation } from "@/chats/conversation";
import { useChatTasks, useMainChat } from "@/chats/data";
import { markChatSeen } from "@/chats/marks";
import { ResetContext } from "@/chats/reset-context";
import { ChatSchedules } from "@/chats/schedules";
import { useChatNames } from "@/data/chat-name";
import { useFindTask } from "@/data/find-task";
import { useReadWhenSeen } from "@/data/inbox-read";
import { useLookup, useLookupEvenIfGone, useProjects, useRows, useSlug } from "@/data/selectors";
import { useTaskDetail } from "@/data/task-detail";
import { chatOwner } from "@/data/threads";
import { useRevealFromHash } from "@/detail/reveal-hash";
import { RunsAside } from "@/detail/transcript/run-aside";
import { useFileDrop } from "@/detail/file-drop";
import { placeWords } from "@/insights/agents/worktree-words";
import { keep, readKept } from "@/lib/kept";
import { t } from "@/lib/i18n";
import { usePageTitle } from "@/lib/ui-state";
import { useProjectSource } from "@/settings/projects/source-data";
import { projectChatPath, taskPath, workspaceChatPath } from "@/nav/task-link";
import { useTasksPath } from "@/nav/tasks-path";
import type { Chat } from "@/types/chats";
import { isOpenRun, type Run } from "@/types/runs";
import { IconButton } from "@/ui/button";
import { EmptyState } from "@/ui/empty";
import { LoadFailed } from "@/ui/load-gate";
import { NotFoundPage } from "@/ui/not-found";
import { ProjectGlyph } from "@/ui/project-glyph";
import { Loading } from "@/ui/spinner";

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-h-7 items-center gap-2 text-sm">
      <span className="w-20 shrink-0 text-xs text-ink-3">{label}</span>
      <span className="flex min-w-0 items-center gap-1.5">{children}</span>
    </div>
  );
}

/**
 * How the chat's agent merges and pushes its tasks' finished branches, as
 * its project's source says now (a run under way may have been told
 * otherwise when it began); nothing for a source that is not of worktrees.
 */
function MergePushLine({ chat }: { chat: Chat }) {
  const source = useProjectSource(chat.project_id ?? "");
  if (!source || source.mode !== "worktree") return null;
  return (
    <p className="text-xs text-ink-2">
      {t("chats.side.folderNow", {
        how: t(`chats.side.merge.${source.merge ?? "auto"}.${source.push ?? "after_merge"}`),
      })}
    </p>
  );
}

/** Where the chat's agent runs: its run at work (as a task's side shows it), else where its last one ran; and how its project's folder merges and pushes. */
function WhereItRuns({ chat }: { chat: Chat }) {
  const runs = useRows("runs");
  const working = runs
    .filter((r) => r.thread_id === chat.thread_id && (r.state === "claimed" || r.state === "running"))
    .reduce<Run | undefined>((a, b) => (!a || b.requested_at > a.requested_at ? b : a), undefined);
  const last = runs
    .filter((r) => r.thread_id === chat.thread_id && !isOpenRun(r) && !!r.claimed_at)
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
          {placeWords(last) || t(chat.project_id ? "chats.side.ranOn" : "chats.side.ranAnywhere")}
        </p>
      ) : (
        <p className="text-xs text-ink-2">{t("chats.side.notRunYet")}</p>
      )}
      <MergePushLine chat={chat} />
    </section>
  );
}

function ChatSide({ chat }: { chat: Chat }) {
  const tasksPath = useTasksPath();
  const project = useLookupEvenIfGone("projects")[chat.project_id ?? ""];
  return (
    <div className="flex flex-col gap-4 px-4 py-4 md:px-6 lg:px-5">
      {project && (
        <Fact label={t("chats.side.project")}>
          <ProjectGlyph project={project} />
          <Link to={tasksPath(project)} className="truncate hover:underline">
            {project.name}
          </Link>
        </Fact>
      )}
      <WhereItRuns chat={chat} />
      <ChatSchedules chat={chat} />
      <ChatTasks chat={chat} />
      <ResetContext chat={chat} />
    </div>
  );
}

/** Where this browser keeps whether a chat's side panel is open. */
const SIDE = "quadit.chat.side";
/** Narrower than this, the side panel starts closed: the conversation keeps the room. */
const WIDE = "(min-width: 1300px)";

/** The side panel open or closed: as the reader last left it, else open on a wide window only. */
function useSidePanel(): [boolean, () => void] {
  const [open, setOpen] = useState(
    () =>
      readKept<boolean | null>(SIDE, null) ??
      (typeof window.matchMedia === "function" && window.matchMedia(WIDE).matches),
  );
  const toggle = () => {
    keep(SIDE, !open);
    setOpen(!open);
  };
  return [open, toggle];
}

/** The chat's header: who answers in it, how many tasks came from it, and the side panel's switch. */
function ChatHeader({ chat, side, onSide }: { chat: Chat; side: boolean; onSide: () => void }) {
  const tasks = useChatTasks(chat).length;
  return (
    <header className="flex h-12 shrink-0 items-center gap-3 border-b border-line px-2 md:px-4">
      <div className="flex min-w-0 flex-1">
        <ChatAgentPicker chat={chat} />
      </div>
      {tasks > 0 && (
        <button
          type="button"
          onClick={side ? undefined : onSide}
          className="shrink-0 rounded-sm text-xs text-ink-2 tnum hover:text-ink max-sm:hidden"
        >
          {t("chats.taskCount", { n: tasks })}
        </button>
      )}
      <IconButton
        label={t(side ? "chats.sidePanel.hide" : "chats.sidePanel.show")}
        aria-pressed={side}
        aria-controls="chat-side"
        size="sm"
        className="max-md:size-9"
        onClick={onSide}
      >
        <PanelRight className="size-4" />
      </IconButton>
    </header>
  );
}

/** While the chat is open its activity is the reader's: the sidebar shows it unread once it moves after they leave. */
function useChatSeen(chat: Chat) {
  useEffect(() => markChatSeen(chat.id, chat.activity_seq), [chat.id, chat.activity_seq]);
}

function ChatBody({ chat }: { chat: Chat }) {
  const status = useTaskDetail(chat.id);
  useRevealFromHash(chat.id);
  // A chat being read reads its agent's replies as they come, while the tab is shown.
  useReadWhenSeen({
    chatId: chat.id,
    threadId: chat.thread_id,
    ready: status === "ready",
    live: true,
  });
  usePageTitle(useChatNames()(chat));
  const drop = useFileDrop(chatOwner(chat));
  const [side, toggleSide] = useSidePanel();
  useChatSeen(chat);
  const waiting = status === "waiting";
  const loading = status === "loading" || waiting;
  return (
    // Bounded by the page, so that its conversation scrolls between the header and the message box; marked as a
    // task's page, so that an address's #decision-… or #comment-… is brought into view and lit.
    <div {...drop.handlers} data-task-page className="relative flex h-full min-h-0 flex-col">
      <ChatHeader chat={chat} side={side} onSide={toggleSide} />
      {!loading && status !== "ready" && (
        <p role="alert" className="shrink-0 px-4 pt-2 text-sm text-danger md:px-6">
          {t("detail.loadFailed")}: {status}
        </p>
      )}
      <div className="relative flex min-h-0 flex-1">
        <Conversation chat={chat} loading={loading} waiting={waiting} />
        {side && (
          <aside
            id="chat-side"
            aria-label={t("chats.sidePanel.label")}
            className="w-80 shrink-0 overflow-y-auto overscroll-contain border-l border-line bg-canvas max-xl:absolute max-xl:inset-y-0 max-xl:right-0 max-xl:z-20 max-xl:max-w-[85vw] max-xl:shadow-pop"
          >
            <ChatSide chat={chat} />
          </aside>
        )}
      </div>
      {drop.note}
    </div>
  );
}

const NoChat = () => <EmptyState title={t("chats.notFound")} hint={t("chats.notFoundHint")} />;

/** The main chat of a project, or the reader's own. */
function MainChat({ projectId }: { projectId?: string }) {
  const chat = useMainChat(projectId);
  return chat ? <ChatBody key={chat.id} chat={chat} /> : <NoChat />;
}

/** A project's chat, at /:ws/p/:key/chat. */
export function ProjectChatPage() {
  const key = (useParams().key ?? "").toUpperCase();
  const project = useProjects().find((p) => p.key === key);
  return project ? <MainChat projectId={project.id} /> : <NotFoundPage />;
}

/** The reader's own chat over the whole workspace, at /:ws/chat. */
export const WorkspaceChatPage = () => <MainChat />;

/**
 * The page at /:ws/chat/:key: a chat by its key. A main chat has an address
 * of its own, and is shown there (an archived project's, which has none any
 * more, here). A task's key goes to the task.
 */
export function ChatPage() {
  const key = (useParams().key ?? "").toUpperCase();
  const slug = useSlug();
  const { hash } = useLocation();
  const projects = useLookup("projects");
  const { task, chat, looking, error, retry } = useFindTask(key);
  if (task) return <Navigate to={taskPath(slug, task.key) + hash} replace />;
  if (chat) {
    const project = projects[chat.project_id ?? ""];
    const own = !chat.main
      ? ""
      : project
        ? projectChatPath(slug, project)
        : chat.project_id
          ? ""
          : workspaceChatPath(slug);
    return own ? <Navigate to={own + hash} replace /> : <ChatBody key={chat.id} chat={chat} />;
  }
  if (looking) return <Loading />;
  if (error) return <LoadFailed error={error} onRetry={retry} />;
  return <NoChat />;
}
