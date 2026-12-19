// Reusable API-key accounts list and create/rotate/remove dialogs, shared by
// Admin -> Agents (install-level accounts) and Workspace Settings -> Agents
// (workspace-owned accounts).

import { useState } from "react";
import { Plus } from "lucide-react";
import {
  type AccountCreateInput,
  type AccountUpdateInput,
  type AgentAccount,
  useCreateInstallAccount,
  useDeleteInstallAccount,
  useUpdateInstallAccount,
} from "@/admin/agents-data";
import { programName } from "@/insights/agents/run-words";
import { t } from "@/lib/i18n";
import { exact } from "@/lib/time";
import type { Program } from "@/types/core";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { FormField, NativeSelect, refuse, useFieldErrors } from "@/ui/form";
import { FormDialog } from "@/ui/form-dialog";
import { Input } from "@/ui/input";
import { EmptyRow, Row, Rows, Section } from "@/ui/page-layout";

const PROGRAMS: Program[] = ["claude", "codex"];
const FIELDS = ["program", "name", "api_key", "container_image"];

interface AccountsPanelProps {
  title: string;
  lead: string;
  emptyText: string;
  accounts: AgentAccount[];
  now: number;
  canEdit: boolean;
  /** Which scope rows may be edited/removed here ("install" or "workspace"). */
  editableScope: "install" | "workspace";
  onCreate: (input: AccountCreateInput) => Promise<unknown>;
  onUpdate: (id: string, input: AccountUpdateInput) => Promise<unknown>;
  onDelete: (id: string) => Promise<unknown>;
}

export function AccountsPanel({
  title,
  lead,
  emptyText,
  accounts,
  now,
  canEdit,
  editableScope,
  onCreate,
  onUpdate,
  onDelete,
}: AccountsPanelProps) {
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<AgentAccount | null>(null);
  const [removing, setRemoving] = useState<AgentAccount | null>(null);

  return (
    <Section
      title={title}
      lead={lead}
      actions={
        canEdit && (
          <Button onClick={() => setAdding(true)}>
            <Plus className="size-3.5" aria-hidden />
            {t("agents.accounts.add")}
          </Button>
        )
      }
    >
      <div className="flex flex-col gap-3">
        {accounts.length === 0 ? (
          <EmptyRow>{emptyText}</EmptyRow>
        ) : (
          <Rows>
            {accounts.map((acc) => {
              const held = acc.held_until && acc.held_until > now ? acc.held_until : null;
              const ownedHere = acc.scope === editableScope;
              return (
                <Row
                  key={acc.id}
                  title={acc.name}
                  sub={[
                    programName(acc.program),
                    acc.scope === "install" ? t("agents.accounts.scope.install") : t("agents.accounts.scope.workspace"),
                    acc.container_image ? acc.container_image : "",
                    acc.agents > 0 ? t("agents.accounts.agentsCount", { n: acc.agents }) : "",
                    held ? t("admin.agents.login.held", { time: exact(held) }) : "",
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                  meta={
                    <>
                      {held ? (
                        <Badge tone="wait">{t("agents.accounts.held")}</Badge>
                      ) : (
                        <Badge tone="ok">{t("agents.accounts.ready")}</Badge>
                      )}
                      {canEdit && ownedHere && (
                        <>
                          <Button size="sm" onClick={() => setEditing(acc)}>
                            {t("agents.accounts.edit")}
                          </Button>
                          <Button size="sm" onClick={() => setRemoving(acc)}>
                            {t("agents.accounts.remove")}
                          </Button>
                        </>
                      )}
                    </>
                  }
                />
              );
            })}
          </Rows>
        )}
      </div>

      {adding && <AddAccountDialog onClose={() => setAdding(false)} onCreate={onCreate} />}
      {editing && <EditAccountDialog account={editing} onClose={() => setEditing(null)} onUpdate={onUpdate} />}
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(open) => {
          if (!open) setRemoving(null);
        }}
        title={removing ? t("agents.accounts.removeTitle", { name: removing.name }) : ""}
        body={t("agents.accounts.removeBody")}
        confirm={t("agents.accounts.remove")}
        onConfirm={async () => {
          if (removing) await onDelete(removing.id);
        }}
      />
    </Section>
  );
}

function AddAccountDialog({
  onClose,
  onCreate,
}: {
  onClose: () => void;
  onCreate: (input: AccountCreateInput) => Promise<unknown>;
}) {
  const [program, setProgram] = useState<Program>("claude");
  const [name, setName] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [containerImage, setContainerImage] = useState("");
  const errors = useFieldErrors(FIELDS);

  async function submit() {
    if (!name.trim()) refuse("name", t("s.required"));
    if (!apiKey.trim()) refuse("api_key", t("s.required"));
    await onCreate({
      program,
      name: name.trim(),
      api_key: apiKey.trim(),
      ...(containerImage.trim() ? { container_image: containerImage.trim() } : {}),
    });
    onClose();
  }

  return (
    <FormDialog
      title={t("agents.accounts.addTitle")}
      submit={t("agents.accounts.add")}
      errors={errors}
      onSubmit={submit}
      onClose={onClose}
    >
      <div className="flex flex-col gap-3.5">
        <FormField label={t("agent.program")} htmlFor="acc-program" error={errors.fields.program}>
          <NativeSelect
            id="acc-program"
            value={program}
            onChange={(v) => setProgram(v as Program)}
            options={PROGRAMS.map((p) => ({ value: p, label: t(`program.${p}`) }))}
          />
        </FormField>
        <FormField label={t("agents.accounts.name")} htmlFor="acc-name" error={errors.fields.name}>
          <Input
            id="acc-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={t("agents.accounts.namePlaceholder")}
            maxLength={100}
          />
        </FormField>
        <FormField
          label={t("agents.accounts.apiKey")}
          htmlFor="acc-key"
          hint={t("agents.accounts.apiKeyHint")}
          error={errors.fields.api_key}
        >
          <Input
            id="acc-key"
            type="password"
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
            autoComplete="off"
            spellCheck={false}
          />
        </FormField>
        <FormField
          label={t("agents.accounts.containerImage")}
          htmlFor="acc-image"
          hint={t("agents.accounts.containerImageHint")}
          error={errors.fields.container_image}
        >
          <Input
            id="acc-image"
            value={containerImage}
            onChange={(e) => setContainerImage(e.target.value)}
            placeholder="ghcr.io/org/quadit-agent:latest"
            autoComplete="off"
            spellCheck={false}
            className="font-mono"
          />
        </FormField>
      </div>
    </FormDialog>
  );
}

function EditAccountDialog({
  account,
  onClose,
  onUpdate,
}: {
  account: AgentAccount;
  onClose: () => void;
  onUpdate: (id: string, input: AccountUpdateInput) => Promise<unknown>;
}) {
  const [name, setName] = useState(account.name);
  const [apiKey, setApiKey] = useState("");
  const [containerImage, setContainerImage] = useState(account.container_image ?? "");
  const errors = useFieldErrors(FIELDS);

  async function submit() {
    if (!name.trim()) refuse("name", t("s.required"));
    const input: AccountUpdateInput = { name: name.trim(), container_image: containerImage.trim() };
    if (apiKey.trim()) input.api_key = apiKey.trim();
    await onUpdate(account.id, input);
    onClose();
  }

  return (
    <FormDialog
      title={t("agents.accounts.editTitle", { name: account.name })}
      submit={t("common.save")}
      errors={errors}
      onSubmit={submit}
      onClose={onClose}
    >
      <div className="flex flex-col gap-3.5">
        <FormField label={t("agents.accounts.name")} htmlFor="acc-edit-name" error={errors.fields.name}>
          <Input id="acc-edit-name" value={name} onChange={(e) => setName(e.target.value)} maxLength={100} />
        </FormField>
        <FormField
          label={t("agents.accounts.rotateKey")}
          htmlFor="acc-edit-key"
          hint={t("agents.accounts.rotateKeyHint")}
          error={errors.fields.api_key}
        >
          <Input
            id="acc-edit-key"
            type="password"
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
            autoComplete="off"
            spellCheck={false}
          />
        </FormField>
        <FormField
          label={t("agents.accounts.containerImage")}
          htmlFor="acc-edit-image"
          hint={t("agents.accounts.containerImageHint")}
          error={errors.fields.container_image}
        >
          <Input
            id="acc-edit-image"
            value={containerImage}
            onChange={(e) => setContainerImage(e.target.value)}
            placeholder="ghcr.io/org/quadit-agent:latest"
            autoComplete="off"
            spellCheck={false}
            className="font-mono"
          />
        </FormField>
      </div>
    </FormDialog>
  );
}

/** Install-level API-key accounts section for Admin -> Agents. */
export function InstallAccountsSection({ accounts, now }: { accounts: AgentAccount[]; now: number }) {
  const create = useCreateInstallAccount();
  const update = useUpdateInstallAccount();
  const remove = useDeleteInstallAccount();
  return (
    <AccountsPanel
      title={t("admin.agents.accounts")}
      lead={t("admin.agents.accountsLead")}
      emptyText={t("admin.agents.accountsNone")}
      accounts={accounts}
      now={now}
      canEdit
      editableScope="install"
      onCreate={(input) => create.mutateAsync(input)}
      onUpdate={(id, input) => update.mutateAsync({ id, input })}
      onDelete={(id) => remove.mutateAsync(id)}
    />
  );
}
