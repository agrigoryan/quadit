// All chats, at /:ws/chats, and a project's chats, at /:ws/p/KEY/chats (the
// same list with the project fixed; while it has no chat, the new chat's
// box for it in its place): every chat the reader may read (GET /chats),
// newest activity first. A row: its agent's avatar, its title, and under it
// the last message's first words, its project and agent; at its right one
// mark (needs you, working, failed, as the sidebar says it). Filtered by
// project and by agent and searched by title, here in the page (the list's
// read takes no such filters: with one set, the newest 500 are read and
// filtered); the archived ones on request. Each row's menu renames,
// archives and trashes the chat, for its person. Fifty at a time, "Load
// more" for the next. Read again as the feed moves.

import { useMemo, useState } from "react";
import { Archive, Ellipsis, MessagesSquare, Pencil, RotateCcw, Search, Trash2 } from "lucide-react";
import { Link, useParams } from "react-router";
import { archiveChat, renameChat, trashChat } from "@/chats/actions";
import { useMayStartChat } from "@/chats/data";
import { type ChatMark, useChatMarks } from "@/chats/list-state";
import { MarkWord } from "@/chats/sidebar-chats";
import { useCan } from "@/data/access";
import { useLive } from "@/data/live";
import {
  useLookupEvenIfGone,
  useMe,
  useMembers,
  useProjectByKey,
  useProjects,
  useRows,
  useSlug,
} from "@/data/selectors";
import { NewChat } from "@/chats/new-chat";
import type { Member, Project } from "@/types/core";
import { NotFoundPage } from "@/ui/not-found";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { usePageTitle } from "@/lib/ui-state";
import { chatPath } from "@/nav/task-link";
import type { Chat, ChatView } from "@/types/chats";
import { Avatar } from "@/ui/avatar";
import { Button, buttonLook, IconButton } from "@/ui/button";
import { EmptyState } from "@/ui/empty";
import { FormField, Switch, useFieldErrors } from "@/ui/form";
import { FormDialog } from "@/ui/form-dialog";
import { Input } from "@/ui/input";
import { LoadFailed } from "@/ui/load-gate";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/ui/menu";
import { Select } from "@/ui/picker";
import { ProjectGlyph } from "@/ui/project-glyph";
import { Loading } from "@/ui/spinner";

/** How many chats a page of the list holds: "Load more" asks for as many again. */
export const CHAT_PAGE = 50;

/** The most the server lists at once. */
const MOST = 500;

const ANY = "any";
const NO_PROJECT = "__none__";

function RenameDialog({ chat, onClose }: { chat: Chat; onClose: () => void }) {
  const [title, setTitle] = useState(chat.title);
  const errors = useFieldErrors();
  const next = title.replace(/\s+/g, " ").trim();
  return (
    <FormDialog
      title={t("chats.renameTitle")}
      submit={t("common.save")}
      ready={!!next && next !== chat.title}
      errors={errors}
      onSubmit={() => renameChat(chat, next)}
      onClose={onClose}
    >
      <FormField label={t("chats.rename")} htmlFor="chat-title">
        <Input id="chat-title" value={title} onChange={(e) => setTitle(e.target.value)} maxLength={80} />
      </FormField>
    </FormDialog>
  );
}

/** Rename, archive and the trash, for the chat's person. */
function RowActions({ chat }: { chat: Chat }) {
  const [renaming, setRenaming] = useState(false);
  return (
    <>
      <Menu>
        <MenuTrigger asChild>
          <IconButton
            label={t("chats.actionsOf", { title: chat.title })}
            size="sm"
            className="relative z-[1] max-md:size-9"
          >
            <Ellipsis className="size-4" aria-hidden />
          </IconButton>
        </MenuTrigger>
        <MenuContent align="end">
          <MenuItem icon={<Pencil />} onSelect={() => setRenaming(true)}>
            {t("chats.renameTitle")}
          </MenuItem>
          <MenuItem
            icon={chat.archived_at ? <RotateCcw /> : <Archive />}
            onSelect={() => archiveChat(chat, !chat.archived_at)}
          >
            {chat.archived_at ? t("chats.unarchive") : t("chats.archive")}
          </MenuItem>
          <MenuItem icon={<Trash2 />} danger onSelect={() => trashChat(chat, true)}>
            {t("chats.delete")}
          </MenuItem>
        </MenuContent>
      </Menu>
      {renaming && <RenameDialog chat={chat} onClose={() => setRenaming(false)} />}
    </>
  );
}

interface RowProps {
  view: ChatView;
  /** The chat's row in the copy, when it holds it. */
  chat: Chat | undefined;
  /** Its mark from the copy. */
  held: ChatMark | undefined;
  slug: string;
  asksMe: boolean;
  /** Listed in its project's own chats. */
  inProject?: boolean;
}

function ChatRow({ view, chat, held, slug, asksMe, inProject }: RowProps) {
  const can = useCan();
  const members = useMembers();
  // The list names its agent by @handle.
  const agent = members.find((m) => `@${m.handle}` === view.agent);
  // The copy's mark where it holds the chat; else what the list says of it.
  const mark =
    held ?? (asksMe ? "needs" : view.run === "working" ? "working" : view.run === "queued" ? "starting" : null);
  return (
    <li className="relative flex min-h-14 items-center gap-3 border-b border-line/70 px-4 py-2 text-sm hover:bg-hover">
      <Avatar member={agent} size="sm" />
      <div className="min-w-0 flex-1">
        <p className="flex min-w-0 items-center gap-2">
          <Link
            to={chatPath(slug, view.key)}
            className={cx(
              "min-w-0 truncate outline-none after:absolute after:inset-0 after:content-[''] focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-accent",
              view.archived_at ? "text-ink-2" : "text-ink",
              mark === "unread" && "font-medium",
            )}
          >
            {/* The copy's, where it holds the chat: a rename shows at once. */}
            {chat?.title ?? view.title}
          </Link>
          {view.standing && <span className="shrink-0 text-xs text-ink-3">{t("chats.standing")}</span>}
          {view.archived_at && <span className="shrink-0 text-xs text-ink-3">{t("chats.list.archived")}</span>}
        </p>
        <p className="mt-0.5 flex min-w-0 gap-1.5 text-xs text-ink-3">
          {view.last && (
            <span className="min-w-0 truncate text-ink-2">
              {view.last.author}: {view.last.text}
            </span>
          )}
          <span className="shrink-0">
            {/* A project's own list leaves its project out: every row is its. */}
            {inProject
              ? view.agent
              : view.project
                ? t("chats.list.where", { project: view.project, agent: view.agent })
                : t("chats.list.where", { project: t("chats.noProject"), agent: view.agent })}
          </span>
        </p>
      </div>
      <MarkWord mark={mark} />
      {chat && can.keepChat(chat) && !chat.deleted_at && <RowActions chat={chat} />}
    </li>
  );
}

export function ChatsPage() {
  usePageTitle(t("chats.list.title"));
  return <ChatList />;
}

/** A project's chats, at /:ws/p/KEY/chats. */
export function ProjectChatsPage() {
  const project = useProjectByKey(useParams().key);
  return project ? <ProjectChats project={project} /> : <NotFoundPage />;
}

function ProjectChats({ project }: { project: Project }) {
  usePageTitle(t("palette.projectChats", { project: project.name }));
  return <ChatList fixed={project} />;
}

interface ListProps {
  /** One project's chats: no project filter then. */
  fixed?: Project;
  /** One agent's chats (an agent's page): no agent filter then. */
  agent?: Member;
  /** A part of a page (an agent's), under its own heading: it does not scroll by itself. */
  embedded?: boolean;
}

/** The list of chats: every project's, one project's, or one agent's; each without the filter it is fixed by. */
export function ChatList({ fixed, agent: fixedAgent, embedded = false }: ListProps) {
  const slug = useSlug();
  const can = useCan();
  const mayStart = useMayStartChat() && (!fixed || can.edit(fixed.id));
  const projects = useProjects();
  const agents = useMembers().filter((m) => m.kind === "agent");
  const [archived, setArchived] = useState(false);
  const [picked, setProject] = useState(ANY);
  const project = fixed?.key ?? picked;
  const [pickedAgent, setAgent] = useState(ANY);
  const agent = fixedAgent ? `@${fixedAgent.handle}` : pickedAgent;
  const [query, setQuery] = useState("");
  // Narrowed by what the reader chose; a project's or an agent's own list is narrowed by it from the start.
  const narrowed = pickedAgent !== ANY || query.trim() !== "";
  const filtered = project !== ANY || agent !== ANY || narrowed;
  // Pages loaded: read as one list (limit), so that every loaded row is read again together as the feed moves.
  const [pages, setPages] = useState(1);
  const limit = filtered ? MOST : Math.min(pages * CHAT_PAGE, MOST);
  const list = useLive<{ chats: ChatView[] }>(`/chats?limit=${limit}${archived ? "&archived=1" : ""}`, {
    // What changes a row: its chat, a message, a run, a question, an outcome, a name, a project's key.
    only: ["chat", "message", "run", "decision", "handoff", "member", "project"],
  });
  // While the next page loads, the rows already there stay.
  const [shown, setShown] = useState<ChatView[]>([]);
  if (list.data && list.data.chats !== shown) setShown(list.data.chats);
  const words = query.trim().toLowerCase();
  const filteredChats = (list.data?.chats ?? shown).filter(
    (c) =>
      (archived || !c.archived_at) &&
      (project === ANY || (project === NO_PROJECT ? c.project === "" : c.project === project)) &&
      (agent === ANY || c.agent === agent) &&
      (!words || c.title.toLowerCase().includes(words) || c.key.toLowerCase() === words),
  );
  // On an agent's page, the standing chat stays the top row of that agent's chats (C18h).
  const chats = fixedAgent
    ? [...filteredChats].sort((a, b) => Number(!!b.standing) - Number(!!a.standing))
    : filteredChats;
  const more = !filtered && !!list.data && list.data.chats.length >= limit && limit < MOST;
  // Archived ones too: the list shows them on request.
  const rows = useLookupEvenIfGone("chats");
  // Each listed chat's mark, from the copy where it holds the chat.
  const held = useMemo(() => chats.flatMap((view) => rows[view.id] ?? []), [chats, rows]);
  const marks = useChatMarks(held);
  // Questions in a chat waiting on me, from the copy.
  const me = useMe().user_id;
  const decisions = useRows("decisions");
  const asksMe = useMemo(
    () => new Set(decisions.filter((d) => d.state === "open" && d.asked_id === me).map((d) => d.thread_id)),
    [decisions, me],
  );
  const flip = (on: boolean) => {
    setArchived(on);
    setPages(1);
    setShown([]);
  };

  return (
    <div className={embedded ? "flex flex-col" : "flex h-full flex-col overflow-y-auto"}>
      <header
        className={cx(
          "flex min-h-12 flex-wrap items-center gap-2 border-b border-line bg-surface px-4 py-2",
          !embedded && "sticky top-0 z-[2]",
        )}
      >
        {embedded ? (
          <h2 className="mr-2 text-sm font-semibold">{t("chats.nav")}</h2>
        ) : (
          <h1 className="mr-2 text-base font-semibold">
            {fixed ? t("palette.projectChats", { project: fixed.name }) : t("chats.list.title")}
          </h1>
        )}
        <label className="flex h-7 min-w-40 flex-1 items-center gap-1.5 rounded-md border border-line-strong px-2 focus-within:border-accent sm:max-w-64">
          <Search className="size-3.5 shrink-0 text-ink-3" aria-hidden />
          <input
            type="search"
            aria-label={t("chats.list.search")}
            placeholder={t("chats.list.search")}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-ink-3"
          />
        </label>
        {!fixed && (
          <Select
            label={t("chats.project")}
            value={project}
            items={[
              { id: ANY, label: t("chats.list.anyProject") },
              { id: NO_PROJECT, label: t("chats.noProject") },
              ...projects.map((p) => ({ id: p.key, label: p.name, icon: <ProjectGlyph project={p} />, hint: p.key })),
            ]}
            onPick={setProject}
            buttonProps={{ size: "sm", "aria-label": t("chats.list.byProject") }}
          />
        )}
        {!fixedAgent && (
          <Select
            label={t("chats.agent")}
            value={agent}
            items={[
              { id: ANY, label: t("chats.list.anyAgent") },
              ...agents.map((a) => ({
                id: `@${a.handle}`,
                label: a.name,
                icon: <Avatar member={a} size="xs" />,
                hint: `@${a.handle}`,
              })),
            ]}
            onPick={setAgent}
            buttonProps={{ size: "sm", "aria-label": t("chats.list.byAgent") }}
          />
        )}
        <label className="ml-auto flex items-center gap-2 text-xs text-ink-2">
          {t("chats.list.showArchived")}
          <Switch checked={archived} onChange={flip} />
        </label>
        {/* An agent's page has the new chat's box itself, above. */}
        {mayStart && !fixedAgent && (
          <Link
            to={`/${slug}/chats/new${fixed ? `?project=${fixed.key}` : ""}`}
            className={buttonLook("primary", "sm")}
          >
            {t("chats.new")}
          </Link>
        )}
      </header>
      {list.error && list.data && (
        <p role="alert" className="px-4 py-2 text-xs text-danger">
          {t("chats.list.refreshFailed")}
        </p>
      )}
      {list.loading && chats.length === 0 ? (
        <Loading />
      ) : list.error && !list.data && chats.length === 0 ? (
        <LoadFailed error={list.error} onRetry={list.refetch} />
      ) : chats.length === 0 && fixed && mayStart && !narrowed && !archived ? (
        // A project with no chat yet: the new chat for it, here.
        <div className="min-h-0 flex-1">
          <NewChat askedProject={fixed.key} fixed />
        </div>
      ) : chats.length === 0 ? (
        <EmptyState
          icon={<MessagesSquare />}
          title={
            narrowed || (filtered && !fixed)
              ? t("chats.list.noneFound")
              : archived
                ? t("chats.noneArchived")
                : t("chats.noneYet")
          }
          hint={narrowed || (filtered && !fixed) ? undefined : t("chats.what")}
        />
      ) : (
        <>
          <ul className={embedded ? undefined : "pb-10"}>
            {chats.map((view) => (
              <ChatRow
                inProject={!!fixed}
                key={view.id}
                view={view}
                chat={rows[view.id]}
                held={marks.get(view.id)}
                slug={slug}
                asksMe={asksMe.has(view.thread_id)}
              />
            ))}
          </ul>
          {(more || (list.loading && !filtered)) && (
            <div className="flex justify-center py-3">
              <Button size="sm" disabled={list.loading} onClick={() => setPages((n) => n + 1)}>
                {t("chats.list.more")}
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  );
}
