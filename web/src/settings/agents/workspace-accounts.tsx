// Workspace-owned API-key accounts (Phase 5B): read for all workspace members
// (so agent settings can show/pick accounts), managed by full-access person admins.

import { useMutation, useQuery } from "@tanstack/react-query";
import { AccountsPanel } from "@/admin/agents-accounts";
import type { AccountCreateInput, AccountUpdateInput, AgentAccount } from "@/admin/agents-data";
import { useCan } from "@/data/access";
import { api, workspacePath } from "@/data/api";
import { useNow } from "@/data/live";
import { inWorkspace, queryClient } from "@/data/query";
import { useMe, useSlug } from "@/data/selectors";
import { t } from "@/lib/i18n";

const accountsKey = (slug: string) => [...inWorkspace(slug), "agent-accounts"] as const;

/** All API-key accounts usable by agents in the current workspace (workspace-owned + install-level). */
export function useWorkspaceAccounts() {
  const slug = useSlug();
  return useQuery({
    queryKey: accountsKey(slug),
    queryFn: ({ signal }) => api.get<AgentAccount[]>(workspacePath(slug, "/agents/accounts"), signal),
    select: (out) => (Array.isArray(out) ? out : []),
    enabled: !!slug,
  });
}

export function WorkspaceAccountsSection() {
  const slug = useSlug();
  const me = useMe();
  const now = useNow();
  const admin = useCan().administer && me.kind !== "agent" && (me.scope?.projects?.length ?? 0) === 0;
  const query = useWorkspaceAccounts();
  const invalidate = () => queryClient.invalidateQueries({ queryKey: accountsKey(slug) });

  const create = useMutation({
    mutationFn: (input: AccountCreateInput) => api.post<AgentAccount>(workspacePath(slug, "/agents/accounts"), input),
    onSuccess: invalidate,
  });
  const update = useMutation({
    mutationFn: ({ id, input }: { id: string; input: AccountUpdateInput }) =>
      api.patch<AgentAccount>(workspacePath(slug, `/agents/accounts/${encodeURIComponent(id)}`), input),
    onSuccess: invalidate,
  });
  const remove = useMutation({
    mutationFn: (id: string) => api.del(workspacePath(slug, `/agents/accounts/${encodeURIComponent(id)}`)),
    onSuccess: invalidate,
  });

  if (!query.data && !admin) return null;
  const accounts = query.data ?? [];
  if (!admin && accounts.length === 0) return null;

  return (
    <AccountsPanel
      title={t("agents.ws.accounts")}
      lead={t("agents.ws.accountsLead")}
      emptyText={t("agents.ws.accountsNone")}
      accounts={accounts}
      now={now}
      canEdit={admin}
      editableScope="workspace"
      onCreate={(input) => create.mutateAsync(input)}
      onUpdate={(id, input) => update.mutateAsync({ id, input })}
      onDelete={(id) => remove.mutateAsync(id)}
    />
  );
}
