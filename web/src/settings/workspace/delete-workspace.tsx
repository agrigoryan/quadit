// Deleting the workspace: only an owner can, and only by typing its address.
// Everyone loses access at once; an admin of the install can bring it back
// for 30 days, after which it is removed for good. It is refused while its
// agents are at work, or a merge or removal is open (runners design v3.2,
// 3.5): the dialog says what, as counts, and offers to stop the runs.

import { type FormEvent, useState } from "react";
import { useNavigate } from "react-router";
import { loadSession } from "@/auth/session";
import { t } from "@/lib/i18n";
import { mutate } from "@/data/mutate";
import { useRows } from "@/data/selectors";
import { inUseOf, inUseWords } from "@/insights/agents/request-words";
import { toast } from "@/lib/toast";
import type { Workspace } from "@/types/core";
import { FormAlert, FormField, useFieldErrors } from "@/ui/form";
import type { InUse } from "@/types/host-requests";
import { Button } from "@/ui/button";
import { Dialog } from "@/ui/dialog";
import { Input } from "@/ui/input";

export function DeleteWorkspaceDialog({ workspace, onClose }: { workspace: Workspace; onClose: () => void }) {
  const navigate = useNavigate();
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const errors = useFieldErrors(["confirm"]);
  const matches = typed.trim() === workspace.slug;
  // What was at work when it was refused, and the runs stopped since.
  const [inUse, setInUse] = useState<Partial<InUse> | null>(null);
  const [stopping, setStopping] = useState<string[]>([]);
  const runs = useRows("runs");
  const atWork = runs.filter(
    (r) => (r.state === "claimed" || r.state === "running") && !r.stop_requested_at && !stopping.includes(r.id),
  );

  async function stopAll() {
    if (atWork.length === 0) return;
    setStopping(atWork.map((r) => r.id));
    await mutate(
      atWork.map((r) => ({ type: "run.stop" as const, args: { id: r.id } })),
      undefined,
      { quiet: true },
    ).catch((err: unknown) => errors.fail(err));
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!matches || busy) return;
    errors.clear();
    setInUse(null);
    setBusy(true);
    try {
      await mutate({ type: "workspace.delete", args: { confirm: workspace.slug } }, undefined, { quiet: true });
    } catch (err) {
      const busyWith = inUseOf(err);
      if (busyWith) setInUse(busyWith);
      else errors.fail(err);
      setBusy(false);
      return;
    }
    // The workspaces the person still has come with the session; "/" then opens one, or offers to make one.
    await loadSession().catch(() => {});
    toast.info(t("general.delete.done", { name: workspace.name }));
    void navigate("/", { replace: true });
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => !open && !busy && onClose()}
      title={t("general.delete.title", { name: workspace.name })}
      size="sm"
      footer={
        <>
          <Button onClick={onClose} disabled={busy}>
            {t("common.cancel")}
          </Button>
          <Button variant="danger" type="submit" form="delete-workspace" disabled={!matches || busy}>
            {busy ? t("general.delete.busy") : t("general.delete.confirm")}
          </Button>
        </>
      }
    >
      <form id="delete-workspace" onSubmit={submit} className="flex flex-col gap-3.5">
        <ul className="flex list-disc flex-col gap-1.5 pl-4 text-sm text-ink-2">
          <li>{t("general.delete.everyone")}</li>
          <li>{t("general.delete.restore")}</li>
          <li>{t("general.delete.export")}</li>
        </ul>
        <FormField
          label={t("general.delete.type", { slug: workspace.slug })}
          htmlFor="ws-delete-confirm"
          error={errors.fields.confirm}
        >
          <Input
            id="ws-delete-confirm"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            autoComplete="off"
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
            className="font-mono"
            placeholder={workspace.slug}
          />
        </FormField>
        {inUse && (
          <div role="alert" className="flex flex-col gap-2 rounded-md bg-wait-soft px-2.5 py-2 text-sm text-wait">
            <p>{t("general.delete.inUse", { what: inUseWords(inUse) || "?" })}</p>
            {(inUse.operations ?? 0) > 0 && <p>{t("general.delete.inUseOperations")}</p>}
            {/* Offered again when what waited behind a stopped run started another. */}
            {atWork.length > 0 ? (
              <div>
                <Button size="sm" onClick={() => void stopAll()}>
                  {t("general.delete.stopAll", { n: atWork.length })}
                </Button>
              </div>
            ) : (
              stopping.length > 0 && <p>{t("general.delete.stopping", { n: stopping.length })}</p>
            )}
          </div>
        )}
        <FormAlert>{errors.form}</FormAlert>
      </form>
    </Dialog>
  );
}
