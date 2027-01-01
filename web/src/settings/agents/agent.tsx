import type { Changes } from "@/types/changes.gen";
import { useQuery } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { useCan } from "@/data/access";
import { t } from "@/lib/i18n";
import { type ChangeSpec, mutate, send } from "@/data/mutate";
import { api, workspacePath } from "@/data/api";
import { inWorkspace } from "@/data/query";
import { useMembers, useSlug } from "@/data/selectors";
import { toast } from "@/lib/toast";
import {
  AGENT_FIELDS,
  type AgentDraft,
  AgentLimitFields,
  AgentProfileFields,
  AgentRunFields,
  draftOf,
  limitsOf,
  runOf,
} from "@/settings/agents/agent-form";
import { StateBadge } from "@/settings/agents/agents";
import { type AgentMember } from "@/settings/agents/data";
import { ProgramNotice, UnlessNotReady } from "@/insights/agents/sign-in";
import { useAgentStates } from "@/data/agent-states";
import { AgentTokens } from "@/settings/agents/tokens";
import { useSettingsBase } from "@/settings/base";
import { Fact } from "@/ui/fact";
import { lastActionWords } from "@/ui/last-action";
import { When } from "@/ui/when";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { RemoveAgentDialog } from "@/settings/agents/remove-agent";
import { FormAlert, FormFoot, Note, useFieldErrors, useSubmit } from "@/ui/form";
import { Card, Page, Section } from "@/ui/page-layout";
import { Avatar } from "@/ui/avatar";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { EmptyState } from "@/ui/empty";
import { LoadGate } from "@/ui/load-gate";

/**
 * An agent's instructions, which are in no member row: admins read them
 * with the agent's settings, asked for once each time the page opens.
 */
function useAgentInstructions(agentId: string, admin: boolean) {
  const slug = useSlug();
  return useQuery({
    queryKey: [...inWorkspace(slug), "agent-settings", agentId],
    queryFn: ({ signal }) =>
      api.get<{ instructions?: string }>(workspacePath(slug, `/agents/${agentId}/settings`), signal),
    select: (out) => out.instructions ?? "",
    enabled: admin,
    staleTime: 0,
    gcTime: 0,
  });
}

/** One agent: what it is, what it may do, its tokens, and the way to stop it. */
export function AgentPage() {
  const { handle = "" } = useParams();
  const base = useSettingsBase();
  const admin = useCan().administer;
  const agent = useMembers().find((m) => m.kind === "agent" && m.handle === handle);
  const instructions = useAgentInstructions(agent?.user_id ?? "", admin && !!agent);
  if (!agent) {
    return (
      <EmptyState
        title={t("agent.notFound")}
        action={
          <Link to={`${base}/agents`} className="text-sm font-medium text-accent-text hover:underline">
            {t("agent.back")}
          </Link>
        }
      />
    );
  }
  if (!admin) return <AgentBody key={agent.user_id} agent={agent} />;
  return (
    <LoadGate of={instructions}>
      {(text) => <AgentBody key={agent.user_id} agent={agent} instructions={text} />}
    </LoadGate>
  );
}

function AgentBody({ agent, instructions }: { agent: AgentMember; instructions?: string }) {
  const base = useSettingsBase();
  const admin = useCan().administer;
  const navigate = useNavigate();
  const states = useAgentStates();
  const [draft, setDraft] = useState<AgentDraft>(() => draftOf(agent, instructions));
  // The run fields as last saved: only those changed since are sent.
  const [saved, setSaved] = useState<AgentDraft>(draft);
  const [ask, setAsk] = useState<"suspend" | "remove" | null>(null);
  const errors = useFieldErrors(AGENT_FIELDS);
  const { busy, run } = useSubmit(errors);
  const set = (patch: Partial<AgentDraft>) => setDraft((d) => ({ ...d, ...patch }));
  const state = states.data?.[agent.user_id];
  const lastDid = lastActionWords(agent.last_action);

  async function save(e: FormEvent) {
    e.preventDefault();
    errors.clear();
    if (!draft.name.trim()) return errors.set("name", t("s.required"));
    const limits = limitsOf(draft);
    if ("bad" in limits) return errors.set(limits.bad, t("agent.handoffLimitBad"));
    const runs = runOf(draft, saved);
    if ("bad" in runs) return errors.set(runs.bad, runs.message);
    const args: Changes["agent.update"] = {
      id: agent.user_id,
      name: draft.name.trim(),
      description: draft.description.trim(),
      avatar: draft.avatar,
      scope: limits.scope,
      handoff_limit: limits.handoffLimit,
      ...runs,
    };
    const changes: ChangeSpec[] = [{ type: "agent.update", args }];
    if (draft.role !== agent.role)
      changes.push({ type: "member.update", args: { id: agent.user_id, role: draft.role } });
    const sent = draft;
    await run(async () => {
      await mutate(changes, undefined, { quiet: true });
      setSaved(sent);
      toast.info(t("s.saved"));
    });
  }

  const resume = () =>
    send({ type: "member.update", args: { id: agent.user_id, suspended: false } }, (tx) =>
      tx.patch("members", agent.user_id, { suspended_at: null }),
    );

  return (
    <Page
      title={agent.name}
      back={`${base}/agents`}
      backLabel={t("agent.back")}
      lead={
        <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span>@{agent.handle}</span>
          <UnlessNotReady agent={agent}>
            <StateBadge state={state} />
          </UnlessNotReady>
          {!!agent.suspended_at && <Badge tone="wait">{t("agents.suspended")}</Badge>}
        </span>
      }
      actions={<Avatar member={agent} size="lg" />}
    >
      {!agent.program && <Note tone="wait">{admin ? t("agent.noProgramHint") : t("agent.noProgramAsk")}</Note>}

      <ProgramNotice agent={agent} />

      <Section title={t("agent.status")}>
        <Card className="flex flex-wrap gap-x-6 gap-y-1.5 text-sm">
          <Fact label={t("agent.seen")}>
            <When ms={agent.last_seen_at} />
          </Fact>
          {lastDid && <Fact label={t("agents.lastAction")}>{lastDid}</Fact>}
          {state?.doing && <Fact label={state.task ?? ""}>{state.doing}</Fact>}
        </Card>
      </Section>

      <AgentTokens agent={agent} canEdit={admin} />

      <form onSubmit={save} className="flex flex-col gap-8">
        <Section title={t("agent.profile")}>
          <Card>
            <AgentProfileFields draft={draft} set={set} errors={errors} disabled={!admin} seed={agent.user_id} />
          </Card>
        </Section>
        <Section title={t("agent.run")} lead={t("agent.runLead")}>
          <Card>
            <AgentRunFields draft={draft} set={set} errors={errors} disabled={!admin} instructions={admin} />
          </Card>
        </Section>
        <Section title={t("agent.limits")} lead={t("agent.limitsLead")}>
          <Card>
            <AgentLimitFields draft={draft} set={set} errors={errors} disabled={!admin} />
          </Card>
        </Section>
        {admin && (
          <div className="-mt-4 flex flex-col gap-2">
            <FormAlert>{errors.form}</FormAlert>
            <FormFoot>
              <Button type="submit" variant="primary" disabled={busy}>
                {busy ? t("s.saving") : t("agent.save")}
              </Button>
            </FormFoot>
          </div>
        )}
      </form>

      {admin && (
        <Section title={t("agent.danger")}>
          <Card className="flex flex-col gap-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p className="max-w-md text-sm text-ink-2">{t("agent.suspendLead")}</p>
              {agent.suspended_at ? (
                <Button onClick={resume}>{t("agent.resume")}</Button>
              ) : (
                <Button onClick={() => setAsk("suspend")}>{t("agent.suspend")}</Button>
              )}
            </div>
            <div className="flex flex-wrap items-center justify-between gap-3 border-t border-line pt-4">
              <p className="max-w-md text-sm text-ink-2">{t("agent.removeLead")}</p>
              <Button variant="danger-quiet" onClick={() => setAsk("remove")}>
                {t("agent.remove")}
              </Button>
            </div>
          </Card>
        </Section>
      )}

      <ConfirmDialog
        open={ask === "suspend"}
        onOpenChange={(open) => !open && setAsk(null)}
        title={t("agent.suspend.title", { name: agent.name })}
        body={t("agent.suspendLead")}
        confirm={t("members.suspend")}
        onConfirm={() =>
          mutate({ type: "member.update", args: { id: agent.user_id, suspended: true } }, undefined, { quiet: true })
        }
      />
      <RemoveAgentDialog
        agent={agent}
        open={ask === "remove"}
        onOpenChange={(open) => !open && setAsk(null)}
        onRemoved={() => void navigate(`${base}/agents`)}
      />
    </Page>
  );
}
