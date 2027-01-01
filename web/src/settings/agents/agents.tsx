import { useState } from "react";
import { ChevronRight, Plus } from "lucide-react";
import { useNavigate } from "react-router";
import { t, tMaybe } from "@/lib/i18n";
import { useCan } from "@/data/access";
import { useMembers } from "@/data/selectors";
import { CreateAgentDialog } from "@/settings/agents/agent-create";
import { type AgentMember } from "@/settings/agents/data";
import { UnlessNotReady } from "@/insights/agents/sign-in";
import { useAgentStates } from "@/data/agent-states";
import type { AgentState } from "@/types/dashboard";
import { useSettingsBase } from "@/settings/base";
import { When } from "@/ui/when";
import { EmptyRow, Page, Rows } from "@/ui/page-layout";
import { Avatar } from "@/ui/avatar";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { lastActionWords } from "@/ui/last-action";
import { WorkspaceAgentsSection } from "@/settings/agents/workspace-agents";
import { WorkspaceAccountsSection } from "@/settings/agents/workspace-accounts";

export function StateBadge({ state }: { state: AgentState | undefined }) {
  if (!state) return null;
  const tone = state.state === "working" ? "accent" : state.state === "has_work" ? "wait" : "neutral";
  return (
    <Badge tone={tone}>
      {tMaybe(`agents.state.${state.state}`, state.state)}
      {state.task && state.state === "working" && (
        <span className="font-normal opacity-80">{t("agents.on", { task: state.task })}</span>
      )}
    </Badge>
  );
}

/** Every agent in the workspace: what it is, and what it is doing. */
export function AgentsPage() {
  const base = useSettingsBase();
  const admin = useCan().administer;
  const navigate = useNavigate();
  const agents = useMembers().filter((m) => m.kind === "agent") as AgentMember[];
  const states = useAgentStates();
  const [creating, setCreating] = useState(false);

  return (
    <Page
      title={t("agents.title")}
      lead={t("agents.lead")}
      back={base}
      wide
      actions={
        admin && (
          <Button variant="primary" onClick={() => setCreating(true)}>
            <Plus className="size-3.5" aria-hidden />
            {t("agents.new")}
          </Button>
        )
      }
    >
      <WorkspaceAgentsSection />
      <WorkspaceAccountsSection />
      {agents.length === 0 ? (
        <EmptyRow>
          <p className="font-medium text-ink">{t("agents.none")}</p>
          <p className="mt-1">{t("agents.noneHint")}</p>
        </EmptyRow>
      ) : (
        <Rows>
          {agents.map((a) => {
            const lastDid = lastActionWords(a.last_action);
            return (
              <button
                key={a.user_id}
                type="button"
                onClick={() => navigate(`${base}/agents/${a.handle}`)}
                aria-label={t("agents.open", { name: a.name })}
                className="flex w-full items-center gap-3 px-3 py-2 text-left hover:bg-hover/60"
              >
                <Avatar member={a} size="lg" />
                <span className="min-w-0 flex-1">
                  <span className="flex items-center gap-1.5">
                    <span className="truncate text-sm font-medium">{a.name}</span>
                    {a.role === "admin" && <Badge>{t("role.admin")}</Badge>}
                    {!!a.suspended_at && <Badge tone="wait">{t("agents.suspended")}</Badge>}
                    {!a.program && <Badge tone="wait">{t("agents.noProgram")}</Badge>}
                    <UnlessNotReady agent={a}>
                      <StateBadge state={states.data?.[a.user_id]} />
                    </UnlessNotReady>
                  </span>
                  <span className="block truncate text-xs text-ink-3">
                    @{a.handle}
                    {a.program ? ` · ${t(`program.${a.program}`)}` : ""}
                    {a.title ? ` · ${a.title}` : ""}
                  </span>
                </span>
                <span className="flex shrink-0 items-center gap-1 text-xs text-ink-2 max-md:hidden">
                  {lastDid && <span className="max-w-44 truncate text-ink-3">{lastDid}</span>}
                  <When ms={a.last_seen_at} />
                </span>
                <ChevronRight className="size-4 shrink-0 text-ink-3" aria-hidden />
              </button>
            );
          })}
        </Rows>
      )}
      {creating && (
        <CreateAgentDialog
          onClose={() => setCreating(false)}
          onCreated={(handle) => {
            setCreating(false);
            void navigate(`${base}/agents/${handle}`);
          }}
        />
      )}
    </Page>
  );
}
