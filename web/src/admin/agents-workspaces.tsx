// The install admin's grant of the agents to each workspace (workspace
// agents design, "Pages"): one line a workspace with whether it may run
// agents, its most runs at once, the folders its admins may point projects
// into (added and taken away here), its runs under way now, and a note when
// some of its projects' folders lie outside those folders. Each change is
// saved as it is made; the server answers with the workspace's row.

import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "@/data/api";
import { t } from "@/lib/i18n";
import { useChangeGrant, useWorkspaceGrants } from "@/admin/agents-data";
import { NumberField } from "@/admin/setting-form";
import type { WorkspaceGrant, WorkspaceGrantChange } from "@/types/workspace-agents";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { FormAlert, FormField, Note, SwitchRow } from "@/ui/form";
import { Input } from "@/ui/input";
import { LoadGate } from "@/ui/load-gate";
import { EmptyRow, Section } from "@/ui/page-layout";

/** Whether `path` is absolute, as the server will judge it again: a Unix path, or a Windows drive or share. */
const absolute = (path: string) => path.startsWith("/") || /^[A-Za-z]:[\\/]/.test(path) || path.startsWith("\\\\");

function GrantRow({ grant }: { grant: WorkspaceGrant }) {
  const change = useChangeGrant();
  const name = grant.workspace.name;
  const [ceiling, setCeiling] = useState<number | undefined>(grant.ceiling ?? undefined);
  const [base, setBase] = useState(grant.ceiling);
  if (base !== grant.ceiling) {
    setBase(grant.ceiling);
    setCeiling(grant.ceiling ?? undefined);
  }
  const [root, setRoot] = useState("");
  const rootId = useId();
  const [wrong, setWrong] = useState("");
  const save = (next: WorkspaceGrantChange) =>
    change.mutateAsync({ id: grant.workspace.id, change: next }).then(
      () => true,
      () => false,
    );

  function saveCeiling(e: FormEvent) {
    e.preventDefault();
    setWrong("");
    if (ceiling !== undefined && ceiling < 1) {
      setWrong(t("admin.agents.ws.ceilingBad"));
      return;
    }
    void save({ ceiling: ceiling ?? null });
  }
  function addRoot(e: FormEvent) {
    e.preventDefault();
    setWrong("");
    const path = root.trim();
    if (!absolute(path)) {
      setWrong(t("admin.agents.ws.rootBad"));
      return;
    }
    if (grant.roots.includes(path)) return setRoot("");
    void save({ roots: [...grant.roots, path] }).then((ok) => {
      if (ok) setRoot("");
    });
  }

  return (
    <li aria-label={`${name} (/${grant.workspace.slug})`} className="flex flex-col gap-2.5 px-3 py-3">
      <div className="flex flex-wrap items-center gap-2">
        <span className="min-w-0 flex-1 truncate text-sm font-medium text-ink">
          {name} <span className="font-mono text-xs font-normal text-ink-3">/{grant.workspace.slug}</span>
        </span>
        <span className="text-xs text-ink-3">{t("admin.agents.ws.runs", { n: grant.runs })}</span>
        {grant.allowed && !grant.enabled && <Badge tone="neutral">{t("admin.agents.ws.offByItsAdmins")}</Badge>}
      </div>
      <SwitchRow
        title={t("admin.agents.ws.allowed", { name })}
        hint={t("admin.agents.ws.allowedHint")}
        checked={grant.allowed}
        disabled={change.isPending}
        onChange={(allowed) => void save({ allowed })}
      />
      <form onSubmit={saveCeiling} className="flex flex-wrap items-end gap-2" noValidate>
        <NumberField
          label={t("admin.agents.ws.ceiling", { name })}
          value={ceiling}
          onChange={setCeiling}
          min={1}
          placeholder={t("admin.agents.ws.ceilingNone")}
          hint={t("admin.agents.ws.ceilingHint")}
        />
        <Button type="submit" disabled={change.isPending || (ceiling ?? null) === grant.ceiling}>
          {t("common.save")}
        </Button>
      </form>
      <div className="flex flex-col gap-1.5">
        <p className="text-sm text-ink">{t("admin.agents.ws.roots")}</p>
        {grant.roots.length === 0 ? (
          <p className="text-xs text-ink-3">{t("admin.agents.ws.rootsNone")}</p>
        ) : (
          <ul className="flex flex-col gap-1" aria-label={t("admin.agents.ws.rootsOf", { name })}>
            {grant.roots.map((r) => (
              <li key={r} className="flex items-center gap-2">
                <span className="min-w-0 flex-1 truncate font-mono text-xs" title={r}>
                  {r}
                </span>
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={change.isPending}
                  aria-label={t("admin.agents.ws.rootRemove", { path: r })}
                  onClick={() => void save({ roots: grant.roots.filter((x) => x !== r) })}
                >
                  {t("s.remove")}
                </Button>
              </li>
            ))}
          </ul>
        )}
        <form onSubmit={addRoot} className="flex flex-wrap items-end gap-2" noValidate>
          <FormField label={t("admin.agents.ws.rootAdd", { name })} htmlFor={rootId} className="min-w-64 flex-1">
            <Input
              id={rootId}
              value={root}
              onChange={(e) => setRoot(e.target.value)}
              placeholder="/srv/acme"
              className="font-mono"
            />
          </FormField>
          <Button type="submit" disabled={change.isPending || !root.trim()}>
            {t("admin.agents.ws.rootAddButton")}
          </Button>
        </form>
      </div>
      {grant.sources_outside_roots > 0 && (
        <Note tone="wait">{t("admin.agents.ws.outside", { n: grant.sources_outside_roots })}</Note>
      )}
      <FormAlert>{wrong || (change.error ? errorMessage(change.error) : "")}</FormAlert>
    </li>
  );
}

export function WorkspacesSection() {
  const grants = useWorkspaceGrants();
  return (
    <Section title={t("admin.agents.ws")} lead={t("admin.agents.wsLead")}>
      <LoadGate of={grants}>
        {(list) =>
          list.length === 0 ? (
            <EmptyRow>{t("admin.agents.ws.none")}</EmptyRow>
          ) : (
            <ul className="flex flex-col divide-y divide-line rounded-lg border border-line">
              {list.map((g) => (
                <GrantRow key={g.workspace.id} grant={g} />
              ))}
            </ul>
          )
        }
      </LoadGate>
    </Section>
  );
}
