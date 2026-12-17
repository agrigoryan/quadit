import { useState } from "react";
import { Monitor } from "lucide-react";
import { errorMessage } from "@/data/api";
import { t } from "@/lib/i18n";
import { useCan } from "@/data/access";
import { useMe, useMember } from "@/data/selectors";
import { useSettingsBase } from "@/settings/base";
import { useChangeComputer, useComputers, useRemoveComputer } from "@/settings/computers/data";
import { ThisComputerCard } from "@/settings/computers/this-computer";
import { FolderMergePush, FolderWorktrees, folderModeWords } from "@/settings/computers/worktrees";
import { inDesktopApp, useThisComputerId } from "@/settings/computers/this-computer-data";
import type { Computer } from "@/types/runners";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { FormAlert, FormField, refuse, useFieldErrors } from "@/ui/form";
import { FormDialog } from "@/ui/form-dialog";
import { Input } from "@/ui/input";
import { LoadGate } from "@/ui/load-gate";
import { EmptyRow, Page, Rows } from "@/ui/page-layout";
import { When } from "@/ui/when";

/** The longest name a computer may have, as the server holds it. */
const NAME_MOST = 64;

/** Whether it is online, or when it was last seen. */
function Seen({ computer }: { computer: Computer }) {
  if (computer.online) return <Badge tone="ok">{t("computers.online")}</Badge>;
  return (
    <span className="text-xs text-ink-3">
      {t("computers.lastSeen")} <When ms={computer.seen_at} />
    </span>
  );
}

/** One computer: what it is and what it has, with what its owner or an admin may do to it, when they may write. */
function ComputerRow({
  computer,
  here,
  onRename,
  onRemove,
}: {
  computer: Computer;
  /** It is the computer this desktop app runs agents as. */
  here: boolean;
  onRename: () => void;
  onRemove: () => void;
}) {
  const me = useMe();
  const can = useCan();
  const owner = useMember(computer.owner_id);
  const change = useChangeComputer();
  const mayChange = can.write && (computer.owner_id === me.user_id || can.administer);
  const programs = computer.programs ?? [];
  return (
    <section aria-label={computer.name} className="flex flex-col gap-2 px-3 py-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Monitor className="size-4 shrink-0 text-ink-3" aria-hidden />
        <span className="min-w-0 truncate text-sm font-medium text-ink">{computer.name}</span>
        {here && <Badge tone="accent">{t("computers.thisComputer")}</Badge>}
        <Seen computer={computer} />
        {computer.paused && <Badge tone="wait">{t("computers.paused")}</Badge>}
        <span className="flex-1" />
        {mayChange && (
          <span className="flex shrink-0 items-center gap-1">
            <Button variant="ghost" onClick={onRename}>
              {t("s.rename")}
            </Button>
            <Button
              variant="ghost"
              disabled={change.isPending}
              onClick={() => change.mutate({ id: computer.id, paused: !computer.paused })}
            >
              {computer.paused ? t("computers.resume") : t("computers.pause")}
            </Button>
            <Button variant="ghost" onClick={onRemove}>
              {t("s.remove")}
            </Button>
          </span>
        )}
      </div>
      {change.isError && <FormAlert>{errorMessage(change.error)}</FormAlert>}
      <dl className="grid gap-x-4 gap-y-1 pl-7 text-xs sm:grid-cols-[9rem_1fr]">
        {computer.owner_id !== me.user_id && (
          <>
            <dt className="text-ink-3">{t("computers.owner")}</dt>
            <dd className="text-ink-2">{owner?.name ?? t("computers.ownerGone")}</dd>
          </>
        )}
        <dt className="text-ink-3">{t("computers.parallel")}</dt>
        <dd className="text-ink-2">{computer.parallel}</dd>
        {/* Its folders and programs are its owner's and admins' to see. */}
        {computer.details && (
          <>
            <dt className="text-ink-3">{t("computers.folders")}</dt>
            <dd className="min-w-0 text-ink-2">
              {!computer.folders?.length ? (
                <span className="text-ink-3">{t("computers.noFolders")}</span>
              ) : (
                <ul className="flex flex-col gap-1">
                  {computer.folders.map((f) => (
                    <li key={f.project_id} className="flex min-w-0 flex-col gap-0.5">
                      <span>
                        <span className="font-medium">{f.project_key}</span>{" "}
                        <span className="font-mono">{f.label}</span>{" "}
                        <span className="text-ink-3">{folderModeWords(f)}</span>
                      </span>
                      <FolderMergePush folder={f} own={computer.owner_id === me.user_id} />
                      <FolderWorktrees folder={f} />
                    </li>
                  ))}
                </ul>
              )}
            </dd>
            <dt className="text-ink-3">{t("computers.programs")}</dt>
            <dd className="text-ink-2">
              {programs.length === 0 ? (
                <span className="text-ink-3">{t("computers.noPrograms")}</span>
              ) : (
                <ul>
                  {programs.map((p) => (
                    <li key={p.program}>
                      {t(`program.${p.program}`)}
                      {p.version ? ` ${p.version}` : ""} ·{" "}
                      {p.signed_in ? t("computers.signedIn") : t("computers.notSignedIn")}
                    </li>
                  ))}
                </ul>
              )}
            </dd>
          </>
        )}
      </dl>
    </section>
  );
}

/** Renames a computer. */
function RenameDialog({ computer, onClose }: { computer: Computer; onClose: () => void }) {
  const [name, setName] = useState(computer.name);
  const errors = useFieldErrors(["name"]);
  const change = useChangeComputer();

  async function submit() {
    const trimmed = name.trim();
    if (!trimmed) refuse("name", t("s.required"));
    await change.mutateAsync({ id: computer.id, name: trimmed });
  }

  return (
    <FormDialog
      title={t("computers.renameTitle", { name: computer.name })}
      submit={t("common.save")}
      errors={errors}
      onSubmit={submit}
      onClose={onClose}
    >
      <FormField label={t("s.name")} htmlFor="computer-name" error={errors.fields.name}>
        <Input id="computer-name" value={name} maxLength={NAME_MOST} onChange={(e) => setName(e.target.value)} />
      </FormField>
    </FormDialog>
  );
}

/**
 * Settings → Computers: the computers that run the person's agents (every
 * one for an admin, each with its owner). A computer adds itself when its
 * owner runs the runner on it, or sets it up in the desktop app's card
 * above the list (this-computer.tsx), so there is no other way to add one
 * here, and its token is never shown.
 */
export function ComputersPage() {
  const base = useSettingsBase();
  const can = useCan();
  const admin = can.administer;
  const list = useComputers();
  const remove = useRemoveComputer();
  const [renaming, setRenaming] = useState<Computer | null>(null);
  const [removing, setRemoving] = useState<Computer | null>(null);
  const hereId = useThisComputerId();

  return (
    <Page title={t("computers.title")} lead={admin ? t("computers.leadAdmin") : t("computers.lead")} back={base}>
      <ThisComputerCard />
      <LoadGate of={list}>
        {(computers) =>
          computers.length === 0 ? (
            <EmptyRow>
              {t(!can.write ? "computers.emptyReadOnly" : inDesktopApp() ? "computers.emptyInApp" : "computers.empty")}
            </EmptyRow>
          ) : (
            <Rows>
              {computers.map((c) => (
                <ComputerRow
                  key={c.id}
                  computer={c}
                  here={c.id === hereId}
                  onRename={() => setRenaming(c)}
                  onRemove={() => setRemoving(c)}
                />
              ))}
            </Rows>
          )
        }
      </LoadGate>
      {renaming && <RenameDialog computer={renaming} onClose={() => setRenaming(null)} />}
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(open) => !open && setRemoving(null)}
        title={t("computers.removeTitle", { name: removing?.name ?? "" })}
        body={t("computers.removeBody")}
        confirm={t("s.remove")}
        onConfirm={async () => {
          if (removing) await remove.mutateAsync(removing.id);
        }}
      />
    </Page>
  );
}
