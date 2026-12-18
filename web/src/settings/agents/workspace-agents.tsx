// The workspace's use of the install's agents (workspace agents design,
// "Pages"): its admins' switch and its own runs at once, within the most the
// install's admin gave it; the folders its projects may use, to its admins;
// and, when the install's admin has not allowed agents here, a plain
// sentence saying so. Every member reads the row; only an admin changes it.

import { type FormEvent, useState } from "react";
import { errorMessage } from "@/data/api";
import { useCan } from "@/data/access";
import { mutate } from "@/data/mutate";
import { useMe, useRow, useWorkspaceId } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { NumberField } from "@/admin/setting-form";
import type { WorkspaceAgents } from "@/types/workspace-agents";
import { Button } from "@/ui/button";
import { FormAlert, FormFoot, Note, SwitchRow } from "@/ui/form";
import { Card, Rows, Section } from "@/ui/page-layout";

/** The workspace's row; none from a server before the workspace agents. */
export const useWorkspaceAgents = (): WorkspaceAgents | undefined => useRow("workspace_agents", useWorkspaceId());

/** Whether a number typed for the runs at once may be sent: empty (the ceiling), or 1 up to the ceiling when there is one. */
export function parallelWrong(value: number | undefined, ceiling: number | null): string {
  if (value === undefined) return "";
  if (value < 1) return t("agents.ws.parallelLow");
  if (ceiling !== null && value > ceiling) return t("agents.ws.parallelHigh", { n: ceiling });
  return "";
}

function RunsAtOnce({ row }: { row: WorkspaceAgents }) {
  const [value, setValue] = useState<number | undefined>(row.parallel ?? undefined);
  const [base, setBase] = useState(row.parallel);
  if (base !== row.parallel) {
    setBase(row.parallel);
    setValue(row.parallel ?? undefined);
  }
  const [wrong, setWrong] = useState("");
  const [refused, setRefused] = useState("");
  const [saving, setSaving] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setRefused("");
    const bad = parallelWrong(value, row.ceiling);
    setWrong(bad);
    if (bad) return;
    setSaving(true);
    try {
      await mutate({ type: "workspace.agents.set", args: { parallel: value ?? null } }, undefined, { quiet: true });
    } catch (err) {
      setRefused(errorMessage(err));
    } finally {
      setSaving(false);
    }
  }
  return (
    <Card>
      <form onSubmit={(e) => void submit(e)} className="flex flex-col gap-3.5" noValidate>
        <NumberField
          label={t("agents.ws.parallel")}
          value={value}
          onChange={setValue}
          min={1}
          max={row.ceiling ?? undefined}
          placeholder={String(row.ceiling ?? "")}
          hint={
            row.ceiling === null
              ? t("agents.ws.parallelHintInstall", { n: row.limit })
              : t("agents.ws.parallelHint", { ceiling: row.ceiling, n: row.limit })
          }
          error={wrong}
        />
        <FormAlert>{refused}</FormAlert>
        <FormFoot>
          <Button type="submit" variant="primary" disabled={saving || (value ?? null) === row.parallel}>
            {saving ? t("s.saving") : t("common.save")}
          </Button>
        </FormFoot>
      </form>
    </Card>
  );
}

function Folders({ roots }: { roots: string[] }) {
  return (
    <div className="flex flex-col gap-1.5">
      <h4 className="text-sm text-ink">{t("agents.ws.roots")}</h4>
      {roots.length === 0 ? (
        <p className="text-xs text-ink-3">{t("agents.ws.rootsNone")}</p>
      ) : (
        <ul className="flex flex-col gap-1" aria-label={t("agents.ws.roots")}>
          {roots.map((r) => (
            <li key={r} className="truncate font-mono text-xs" title={r}>
              {r}
            </li>
          ))}
        </ul>
      )}
      <p className="text-xs text-ink-3">{t("agents.ws.rootsHint")}</p>
    </div>
  );
}

/** The section on the workspace's Agents page; nothing when the server sends no row. */
export function WorkspaceAgentsSection() {
  const row = useWorkspaceAgents();
  const me = useMe();
  // A workspace admin who is a person without project limits changes it;
  // an agent or a project-limited admin never does.
  const admin = useCan().administer && me.kind !== "agent" && (me.scope?.projects?.length ?? 0) === 0;
  const [refused, setRefused] = useState("");
  if (!row) return null;
  if (!row.allowed) {
    return (
      <Section title={t("agents.ws")}>
        <Note tone="wait">{t("agents.ws.notAllowed")}</Note>
      </Section>
    );
  }
  const id = row.workspace_id;
  async function turn(enabled: boolean) {
    setRefused("");
    try {
      await mutate(
        { type: "workspace.agents.set", args: { enabled } },
        (tx) => tx.patch("workspace_agents", id, { enabled }),
        { quiet: true },
      );
    } catch (err) {
      setRefused(errorMessage(err));
    }
  }
  return (
    <Section title={t("agents.ws")}>
      <div className="flex flex-col gap-3">
        <Rows>
          <div className="px-3 py-2">
            <SwitchRow
              title={t("agents.ws.enabled")}
              hint={admin ? t("agents.ws.enabledHint") : t("agents.ws.enabledHintMember")}
              checked={row.enabled}
              disabled={!admin}
              onChange={(enabled) => void turn(enabled)}
            />
          </div>
        </Rows>
        <FormAlert>{refused}</FormAlert>
        {admin ? (
          <RunsAtOnce row={row} />
        ) : (
          <p className="text-sm text-ink-2">{t("agents.ws.limit", { n: row.limit })}</p>
        )}
        {admin && row.roots && <Folders roots={row.roots} />}
      </div>
    </Section>
  );
}
