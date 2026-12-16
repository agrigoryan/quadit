// The live view of agents: one card per agent, the computers that start
// their runs, then the shared resources they take turns on. States, and why
// each queued run waits, come from the server, read again as runs and
// members change and on a beat (a computer coming or going is no event);
// everything else is read from the store, so the page moves as the feed
// does. With no computer yet, the computers come first: setting one up is
// what to do next.

import { useMemo, useState } from "react";
import { Bot, Plus } from "lucide-react";
import { useNavigate } from "react-router";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { useCan } from "@/data/access";
import { useMembers } from "@/data/selectors";
import type { Dict } from "@/data/store";
import type { Run, WaitsFor } from "@/types/runs";
import { usePageTitle } from "@/lib/ui-state";
import { useLive, useNow } from "@/data/live";
import type { AgentState } from "@/types/dashboard";
import { PageBar } from "@/insights/ui/panel";
import { AgentCard } from "@/insights/agents/agent-card";
import { NO_WORK, useAgentWork, useClaims, useResources } from "@/insights/agents/agent-data";
import { Computers } from "@/insights/agents/computers";
import { Resources } from "@/insights/agents/resources";
import { useRuns } from "@/insights/agents/run-data";
import { CreateAgentDialog } from "@/settings/agents/agent-create";
import { useSettingsBase } from "@/settings/base";
import { useComputers } from "@/settings/computers/data";
import { Button } from "@/ui/button";
import { EmptyState } from "@/ui/empty";

const NO_RUNS: Run[] = [];
const NO_WAITS: Record<string, WaitsFor> = {};
const everyRun = () => true;

/** Adds an agent, for an admin: the dialog Settings makes one with, then the new agent's page there. */
function AddAgent({ main }: { main?: boolean }) {
  const admin = useCan().administer;
  const settings = useSettingsBase();
  const navigate = useNavigate();
  const [creating, setCreating] = useState(false);
  if (!admin) return null;
  return (
    <>
      <Button variant={main ? "primary" : "secondary"} size={main ? "md" : "sm"} onClick={() => setCreating(true)}>
        <Plus className="size-3.5" aria-hidden />
        {t("agents.add")}
      </Button>
      {creating && (
        <CreateAgentDialog
          onClose={() => setCreating(false)}
          onCreated={(handle) => {
            setCreating(false);
            void navigate(`${settings}/agents/${handle}`);
          }}
        />
      )}
    </>
  );
}

/** Working first, then those with work queued, then waiting, then idle. */
const ORDER = { working: 0, has_work: 1, waiting: 2, idle: 3 } as const;

export function AgentsPage() {
  usePageTitle(t("nav.agents"));
  const can = useCan();
  const members = useMembers();
  const now = useNow(15_000);
  const live = useLive<{ agents: AgentState[]; waits_for?: Record<string, WaitsFor> }>("/agents", {
    everyMs: 30_000,
  });
  const computers = useComputers();
  const noComputer = computers.data?.length === 0;
  const { runs, error: runsError } = useRuns("limit=300", everyRun);
  const claims = useClaims();
  const resources = useResources();
  const work = useAgentWork(claims);

  const states = useMemo(() => {
    const out: Dict<AgentState> = {};
    for (const a of live.data?.agents ?? []) out[a.user_id] = a;
    return out;
  }, [live.data]);

  const agents = useMemo(
    () =>
      members
        .filter((m) => m.kind === "agent")
        .sort(
          (a, b) =>
            (ORDER[states[a.user_id]?.state ?? "idle"] ?? 3) - (ORDER[states[b.user_id]?.state ?? "idle"] ?? 3) ||
            a.name.localeCompare(b.name),
        ),
    [members, states],
  );

  const byAgent = useMemo(() => {
    const out: Dict<Run[]> = {};
    for (const run of runs) (out[run.agent_id] ??= []).push(run);
    return out;
  }, [runs]);

  const resourceNames = useMemo(() => Object.fromEntries(resources.map((r) => [r.id, r.name])), [resources]);
  const working = agents.filter((a) => states[a.user_id]?.state === "working").length;

  return (
    <div className="flex h-full flex-col">
      <PageBar>
        <p className="flex-1 text-xs text-ink-2 tnum">
          {t("agents.count", { n: agents.length })}
          {live.data && agents.length > 0 && (
            <span className="text-ink-3">, {t("agents.workingCount", { n: working })}</span>
          )}
        </p>
        {(live.error || runsError) && (
          <p role="alert" className="text-xs text-danger">
            {t("ins.loadFailed", { why: live.error || runsError })}
          </p>
        )}
        <AddAgent />
      </PageBar>
      <div className="@container min-h-0 flex-1 overflow-y-auto bg-canvas pb-10">
        {noComputer && agents.length > 0 && (
          <div className="border-b border-line">
            <Computers computers={computers} />
          </div>
        )}
        {agents.length === 0 ? (
          <div className="border-b border-line bg-surface">
            <EmptyState
              icon={<Bot />}
              title={t("agents.empty")}
              hint={t(can.administer ? "agents.emptyHint" : "agents.emptyHintMember")}
              action={<AddAgent main />}
            />
          </div>
        ) : (
          // As many columns as there are cards, up to as many as the page has room for beside the sidebar, open
          // or not: a card is never narrower than 28rem, which its runs' lines need, and no column stands empty.
          // A last row left short shows the cards' own background, not the page's.
          <div
            className={cx(
              "grid items-stretch bg-surface",
              agents.length > 1 && "@4xl:grid-cols-2",
              agents.length > 2 && "@[84rem]:grid-cols-3",
            )}
          >
            {agents.map((member) => (
              <AgentCard
                key={member.user_id}
                member={member}
                state={states[member.user_id]}
                work={work[member.user_id] ?? NO_WORK}
                runs={byAgent[member.user_id] ?? NO_RUNS}
                waitsFor={live.data?.waits_for ?? NO_WAITS}
                resourceNames={resourceNames}
                now={now}
              />
            ))}
          </div>
        )}
        {!noComputer && agents.length > 0 && (
          <div className="mt-4 border-y border-line">
            <Computers computers={computers} />
          </div>
        )}
        <div className="mt-4 border-y border-line">
          <Resources resources={resources} claims={claims} now={now} />
        </div>
      </div>
    </div>
  );
}
