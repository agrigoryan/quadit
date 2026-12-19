// The sidebar's "Agents", under Chats: one row per agent of the workspace
// that is on (not suspended), by name, each opening the agent's own page,
// with one mark at its right (insights/agents/agent-marks.ts): a question of it waits
// on the reader, it is at work (and on how many runs, when more than one),
// or it cannot run (no program). Hovering a row shows "+", a new chat with
// that agent, in the project of the reader's last chat with it. The
// suspended ones are behind "Show all". The heading leads to the Agents
// page, and folds the list away, which the sidebar remembers. Folded to
// icons, only the way to the Agents page.

import { useMemo, useState } from "react";
import { Bot, ChevronDown, Plus } from "lucide-react";
import { Link, NavLink } from "react-router";
import { useMayStartChat } from "@/chats/data";
import { useMe, useMembers, useProjects, useRows } from "@/data/selectors";
import { type AgentMark, splitAgents, useAgentMarks } from "@/insights/agents/agent-marks";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { keep, readKept } from "@/lib/kept";
import { ui } from "@/lib/ui-state";
import type { Member } from "@/types/core";
import { Avatar } from "@/ui/avatar";
import { NavItem } from "@/ui/nav-item";

/** Where the sidebar keeps whether the Agents are folded away. */
const FOLDED = "quadit.sidebar.agents.folded";

/** An agent's own page. */
export const agentPath = (slug: string, handle: string) => `/${slug}/agents/${handle}`;

function markWords(mark: AgentMark): string {
  if (!mark) return "";
  if (mark.kind === "needs") return t("agents.side.needs");
  if (mark.kind === "cannot") return t("agents.side.cannot");
  return mark.runs > 1 ? t("agents.side.workingOn", { n: mark.runs }) : t("agents.side.working");
}

function Mark({ mark }: { mark: AgentMark }) {
  if (!mark) return null;
  return (
    <span
      className={cx(
        "shrink-0 text-2xs font-medium tnum",
        mark.kind === "needs" && "rounded-sm bg-move px-1 text-move-ink",
        mark.kind === "working" && "text-accent-text",
        mark.kind === "cannot" && "text-ink-3",
      )}
    >
      {markWords(mark)}
    </span>
  );
}

/** The new chat's address with this agent: in the project of the reader's last chat with it, if any. */
function useNewChatWith(agent: Member, slug: string): string {
  const project = useLastProjectWith(agent);
  // With no chat with it yet, New chat opens on the project last used.
  return `/${slug}/chats/new?agent=${agent.handle}${project ? `&project=${project}` : ""}`;
}

/** The key of the project of the reader's last chat with the agent, if any. */
export function useLastProjectWith(agent: Member): string | null {
  const me = useMe().user_id;
  const chats = useRows("chats");
  const projects = useProjects();
  return useMemo(() => {
    let last: { project_id: string; activity_seq: number } | undefined;
    for (const c of chats)
      if (
        c.project_id &&
        c.agent_id === agent.user_id &&
        c.created_by === me &&
        (!last || c.activity_seq > last.activity_seq)
      )
        last = c;
    return projects.find((p) => p.id === last?.project_id)?.key ?? null;
  }, [chats, projects, agent.user_id, me]);
}

function AgentRow({
  agent,
  mark,
  slug,
  mayStart,
}: {
  agent: Member;
  mark: AgentMark;
  slug: string;
  mayStart: boolean;
}) {
  const newChat = useNewChatWith(agent, slug);
  const words = markWords(mark);
  return (
    <div className="group/agent relative flex items-center">
      <NavLink
        to={agentPath(slug, agent.handle)}
        onClick={() => ui.setDrawer(false)}
        aria-label={words ? `${agent.name}, ${words}` : agent.name}
        className={cx(
          "flex h-7 min-w-0 flex-1 items-center gap-2 rounded-md px-2 text-sm text-ink-2 transition-colors hover:bg-press/60 hover:text-ink",
          "aria-[current=page]:bg-press aria-[current=page]:text-ink",
          mayStart && "group-focus-within/agent:pr-8 group-hover/agent:pr-8 [@media(hover:none)]:pr-8",
          !!agent.suspended_at && "opacity-60",
        )}
      >
        <Avatar member={agent} size="xs" />
        <span className="min-w-0 flex-1 truncate">{agent.name}</span>
        <Mark mark={mark} />
      </NavLink>
      {mayStart && !agent.suspended_at && (
        <Link
          to={newChat}
          onClick={() => ui.setDrawer(false)}
          aria-label={t("chats.newWith", { agent: agent.name })}
          title={t("chats.newWith", { agent: agent.name })}
          className="absolute right-1 flex size-5 items-center justify-center rounded-sm bg-sunken text-ink-3 opacity-0 group-hover/agent:opacity-100 hover:bg-press hover:text-ink focus-visible:opacity-100 [@media(hover:none)]:opacity-100"
        >
          <Plus className="size-3.5" aria-hidden />
        </Link>
      )}
    </div>
  );
}

export function SidebarAgents({ slug, collapsed }: { slug: string; collapsed: boolean }) {
  const members = useMembers();
  const { on, off } = useMemo(() => splitAgents(members), [members]);
  const [folded, setFolded] = useState(() => readKept<boolean>(FOLDED, false) === true);
  const [all, setAll] = useState(false);
  const shown = useMemo(() => (all ? [...on, ...off] : on), [all, on, off]);
  const marks = useAgentMarks(shown, !collapsed && !folded);
  const mayStart = useMayStartChat();
  if (collapsed)
    return (
      <section className="mt-4 flex flex-col items-center">
        <div className="mx-auto mb-1.5 h-px w-5 bg-line" />
        <NavItem to={`/${slug}/agents`} label={t("nav.agents")} icon={<Bot />} collapsed hint="G A" end />
      </section>
    );
  const fold = () => {
    setFolded(!folded);
    keep(FOLDED, !folded);
  };
  return (
    <section className="mt-4" aria-labelledby="sidebar-agents">
      <div className="group/head mb-1 flex items-center pr-1">
        <NavLink
          id="sidebar-agents"
          to={`/${slug}/agents`}
          end
          onClick={() => ui.setDrawer(false)}
          className="flex-1 rounded-sm px-2 text-xs font-medium text-ink-3 hover:text-ink aria-[current=page]:text-ink"
        >
          {t("nav.agents")}
        </NavLink>
        <button
          type="button"
          aria-expanded={!folded}
          aria-controls={folded ? undefined : "sidebar-agents-list"}
          aria-label={t(folded ? "agents.side.unfold" : "agents.side.fold")}
          onClick={fold}
          className="flex size-5 items-center justify-center rounded-sm text-ink-3 hover:bg-press hover:text-ink"
        >
          <ChevronDown className={cx("size-3.5 transition-transform", folded && "-rotate-90")} aria-hidden />
        </button>
      </div>
      {!folded && (
        <div id="sidebar-agents-list" className="flex flex-col gap-px">
          {shown.map((agent) => (
            <AgentRow
              key={agent.user_id}
              agent={agent}
              mark={marks.get(agent.user_id) ?? null}
              slug={slug}
              mayStart={mayStart}
            />
          ))}
          {on.length === 0 && off.length === 0 && (
            <p className="px-2 py-1 text-xs text-ink-3">{t("agents.side.none")}</p>
          )}
          {off.length > 0 && (
            <button
              type="button"
              onClick={() => setAll(!all)}
              className="flex h-7 items-center rounded-md px-2 pl-8 text-left text-sm text-ink-3 hover:bg-press/60 hover:text-ink"
            >
              {all ? t("agents.side.showOn") : t("agents.side.showAll", { n: off.length })}
            </button>
          )}
        </div>
      )}
    </section>
  );
}
