// Which machine runs the agents (runners design v3.2, 3.1): none yet, this
// server, this machine without this server holding them, or another
// machine. From another machine's hold, "Run agents here" moves them, once
// the person has read what that does: runs there end interrupted, its
// worktrees and open merges stay there of an earlier machine, the folders
// are checked again here, and nothing starts for 30 seconds. Sent with the
// hold as the page saw it, so a hold that moved meanwhile is refused.

import { useState } from "react";
import { ApiError, errorMessage } from "@/data/api";
import { t } from "@/lib/i18n";
import { exact } from "@/lib/time";
import { type AgentHold, useRunHere } from "@/admin/agents-data";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { Note } from "@/ui/form";
import { Card, Section } from "@/ui/page-layout";

/** Nothing starts for this long after the agents move (3.1). */
const QUIET_MS = 30_000;

/** A machine's id, short: enough to tell two apart. */
const shortId = (id: string) => id.slice(0, 8);

/** The hold in words. */
function holdWords(hold: AgentHold): string {
  const since = hold.taken_at ? exact(hold.taken_at) : "";
  if (!hold.host_id) return t("admin.agents.host.none");
  if (hold.host_id !== hold.this_host) return t("admin.agents.host.elsewhere", { time: since });
  return hold.holder_here ? t("admin.agents.host.here", { time: since }) : t("admin.agents.host.hereIdle");
}

/** Why moving them here was refused, in words; the server's own for anything else. */
function hereRefusal(err: unknown): string {
  if (err instanceof ApiError && (err.code === "holder_alive" || err.code === "hold_changed"))
    return t(`admin.agents.here.${err.code}`);
  return errorMessage(err);
}

/** Where agents run; "Run agents here" only when this server was started to run them (`canHold`). */
export function HostSection({ hold, canHold, now }: { hold: AgentHold; canHold: boolean; now: number }) {
  const [asking, setAsking] = useState(false);
  const here = useRunHere();
  const elsewhere = !!hold.host_id && hold.host_id !== hold.this_host;
  const quietUntil = hold.bound_at ? hold.bound_at + QUIET_MS : 0;
  return (
    <Section title={t("admin.agents.host")}>
      <Card className="flex flex-col gap-3">
        <p className="text-sm">{holdWords(hold)}</p>
        {hold.host_id && (
          <p className="text-xs text-ink-3">
            {elsewhere
              ? t("admin.agents.host.ids", { there: shortId(hold.host_id), here: shortId(hold.this_host) })
              : t("admin.agents.host.id", { id: shortId(hold.host_id) })}
          </p>
        )}
        {quietUntil > now && <Note tone="wait">{t("admin.agents.host.quiet", { time: exact(quietUntil) })}</Note>}
        {elsewhere &&
          (canHold ? (
            <div>
              <Button onClick={() => setAsking(true)}>{t("admin.agents.here")}</Button>
            </div>
          ) : (
            <p className="text-xs text-ink-3">{t("admin.agents.host.cannotHold")}</p>
          ))}
      </Card>
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={t("admin.agents.here.title")}
        body={t("admin.agents.here.lead")}
        confirm={t("admin.agents.here.confirm")}
        onConfirm={() =>
          here.mutateAsync({ host_id: hold.host_id, fence: hold.fence }).catch((err: unknown) => {
            throw new Error(hereRefusal(err));
          })
        }
      >
        <ul className="mt-2 flex list-disc flex-col gap-1.5 pl-5 text-sm text-ink-2">
          <li>{t("admin.agents.here.stops")}</li>
          <li>{t("admin.agents.here.trees")}</li>
          <li>{t("admin.agents.here.folders")}</li>
          <li>{t("admin.agents.here.programs")}</li>
          <li>{t("admin.agents.here.quiet")}</li>
        </ul>
      </ConfirmDialog>
    </Section>
  );
}
