// The sidebar's "Agents", under the top places: one row per agent of the workspace
// that is on (not suspended), by name, each opening the agent's own page,
// with one mark at its right (insights/agents/agent-marks.ts), drawn as a
// chat's is: questions of it wait on the reader, it is at work (each with
// how many, when more than one), or it cannot run (no program). The suspended ones are behind "Show all". The heading leads to the Agents
// page, and folds the list away, which the sidebar remembers. Folded to
// icons, only the way to the Agents page.

import { useMemo, useState } from "react";
import { Bot, ChevronDown } from "lucide-react";
import { NavLink } from "react-router";
import { useMembers } from "@/data/selectors";
import { type AgentMark, splitAgents, useAgentMarks } from "@/insights/agents/agent-marks";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { keep, readKept } from "@/lib/kept";
import { ui } from "@/lib/ui-state";
import type { Member } from "@/types/core";
import { Avatar } from "@/ui/avatar";
import { NavItem, type NavMark } from "@/ui/nav-item";

/** Where the sidebar keeps whether the Agents are folded away. */
const FOLDED = "quadit.sidebar.agents.folded";

/** An agent's own page. */
export const agentPath = (slug: string, handle: string) => `/${slug}/agents/${handle}`;

/** The mark as the sidebar draws them all (ui/nav-item.tsx): the same as a chat's. */
function navMark(mark: AgentMark): NavMark | undefined {
  switch (mark?.kind) {
    case "needs":
      return { kind: "needs", count: mark.questions, label: t("agents.side.needs", { n: mark.questions }) };
    case "working":
      return { kind: "working", count: mark.runs, label: t("agents.side.working", { n: mark.runs }) };
    case "cannot":
      return { kind: "off", label: t("agents.side.cannot") };
    default:
      return undefined;
  }
}

function AgentRow({ agent, mark, slug }: { agent: Member; mark: AgentMark; slug: string }) {
  return (
    <div className={cx(!!agent.suspended_at && "opacity-60")}>
      <NavItem
        to={agentPath(slug, agent.handle)}
        label={agent.name}
        icon={<Avatar member={agent} size="xs" />}
        mark={navMark(mark)}
      />
    </div>
  );
}

export function SidebarAgents({ slug, collapsed }: { slug: string; collapsed: boolean }) {
  const members = useMembers();
  const { on, off } = useMemo(() => splitAgents(members), [members]);
  const [folded, setFolded] = useState(() => readKept<boolean>(FOLDED, false) === true);
  const [all, setAll] = useState(false);
  const shown = useMemo(() => (all ? [...on, ...off] : on), [all, on, off]);
  const marks = useAgentMarks(shown);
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
            <AgentRow key={agent.user_id} agent={agent} mark={marks.get(agent.user_id) ?? null} slug={slug} />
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
