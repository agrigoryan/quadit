// "Agents on this computer": the card at the top of Settings → Computers,
// shown only inside the Quadit desktop app (this-computer-data.ts). It sets
// this computer up to run the workspace's agents, chooses a folder for each
// project, and shows the programs, what runs now, and what needs fixing.

import { useState } from "react";
import { errorMessage } from "@/data/api";
import { useCan } from "@/data/access";
import { useProjects } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { useChangeComputer, useComputers } from "@/settings/computers/data";
import {
  inDesktopApp,
  useComputerActions,
  useProbeOnOpen,
  useSetUpThisComputer,
  useThisComputer,
} from "@/settings/computers/this-computer-data";
import type { ComputerDetail, ComputerStatus } from "@/types/desktop";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { FormAlert } from "@/ui/form";
import { Card } from "@/ui/page-layout";

type Here = Extract<ComputerStatus, { for: "here" }>;

/** What the card shows of a computer set up here: the app's state, and paused as the server has it. */
type Shown = Here["state"] | "paused";

const tones: Record<Shown, "ok" | "wait" | "neutral" | "danger"> = {
  serving: "ok",
  paused: "wait",
  starting: "neutral",
  off: "neutral",
  elsewhere: "neutral",
  removed: "danger",
  failed: "danger",
};

/** The card, inside the desktop app only; nothing in a browser. */
export function ThisComputerCard() {
  if (!inDesktopApp()) return null;
  return <ThisComputer />;
}

function ThisComputer() {
  const status = useThisComputer();
  const [error, setError] = useState("");
  useProbeOnOpen();

  /** Runs a request to the app, showing its refusal. */
  const doing = (request: () => Promise<unknown>) => () => {
    setError("");
    request().catch((err: unknown) => setError(errorMessage(err)));
  };

  const shown = status.data;
  return (
    <Card className="flex flex-col gap-3">
      <h3 className="text-sm font-semibold">{t("thisComputer.title")}</h3>
      {!shown ? (
        <FormAlert>{status.error ? errorMessage(status.error) : ""}</FormAlert>
      ) : shown.for === "here" ? (
        <HereCard status={shown} doing={doing} />
      ) : (
        <NotHere status={shown} />
      )}
      <FormAlert>{error}</FormAlert>
    </Card>
  );
}

/** Not set up for this workspace: set it up, or move it here from where it is. */
function NotHere({ status }: { status: Exclude<ComputerStatus, { for: "here" }> }) {
  const can = useCan();
  const setUp = useSetUpThisComputer();
  const words =
    status.for === "none"
      ? t(can.write ? "thisComputer.none" : "thisComputer.noneReadOnly")
      : status.for === "workspace"
        ? t("thisComputer.otherWorkspace", { workspace: status.workspace })
        : t("thisComputer.otherServer");
  return (
    <>
      <p className="max-w-prose text-sm text-ink-2">{words}</p>
      {can.write && (
        <div>
          <Button variant="primary" disabled={setUp.isPending} onClick={() => setUp.mutate(status.name)}>
            {t(status.for === "none" ? "thisComputer.setUp" : "thisComputer.moveHere")}
          </Button>
        </div>
      )}
      {setUp.isError && <FormAlert>{errorMessage(setUp.error)}</FormAlert>}
    </>
  );
}

/** Set up for this workspace: its state, what it can do now, its programs, folders and runs. */
function HereCard({ status, doing }: { status: Here; doing: (request: () => Promise<unknown>) => () => void }) {
  const can = useCan();
  const actions = useComputerActions();
  const setUp = useSetUpThisComputer();
  const change = useChangeComputer();
  const [removing, setRemoving] = useState(false);
  const [unreachable, setUnreachable] = useState(false);
  const { detail } = status;
  const computer = detail.setup?.computer;
  const onServer = useComputers().data?.find((c) => c.id === computer?.id);
  const paused = !!onServer?.paused && (status.state === "serving" || status.state === "starting");
  const state: Shown = paused ? "paused" : status.state;
  const busy = actions.pending || change.isPending;
  const write = can.write;
  const name = computer?.name ?? "";

  const buttons = (
    <>
      {(state === "serving" || state === "paused" || state === "starting") && computer && (
        <Button disabled={busy} onClick={() => change.mutate({ id: computer.id, paused: !paused })}>
          {t(paused ? "thisComputer.resume" : "thisComputer.pause")}
        </Button>
      )}
      {(state === "serving" || state === "paused" || state === "starting") && (
        <Button disabled={busy} onClick={doing(actions.turnOff)}>
          {t("thisComputer.turnOff")}
        </Button>
      )}
      {state === "off" && (
        <Button variant="primary" disabled={busy} onClick={doing(actions.turnOn)}>
          {t("thisComputer.turnOn")}
        </Button>
      )}
      {state === "failed" && (
        <>
          <Button variant="primary" disabled={busy} onClick={doing(actions.turnOn)}>
            {t("thisComputer.tryAgain")}
          </Button>
          <Button disabled={busy} onClick={doing(actions.showLog)}>
            {t("thisComputer.showLog")}
          </Button>
        </>
      )}
      {state === "removed" && (
        <Button variant="primary" disabled={setUp.isPending} onClick={() => setUp.mutate(name)}>
          {t("thisComputer.setUpAgain")}
        </Button>
      )}
      {state !== "elsewhere" && (
        <Button variant="ghost" disabled={busy} onClick={() => setRemoving(true)}>
          {t("thisComputer.remove")}
        </Button>
      )}
    </>
  );

  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={tones[state]}>{t(`thisComputer.state.${state}`)}</Badge>
        <span className="text-sm text-ink-2">
          {state === "serving"
            ? t("thisComputer.serving", { name })
            : state === "failed"
              ? t("thisComputer.failed", { reason: status.reason })
              : t(`thisComputer.${state}`)}
        </span>
      </div>
      {state === "failed" && status.log.length > 0 && (
        <pre className="max-h-40 overflow-auto rounded-md bg-sunken px-2.5 py-2 font-mono text-xs text-ink-2">
          {status.log.join("\n")}
        </pre>
      )}
      {write && <div className="flex flex-wrap gap-2">{buttons}</div>}
      {change.isError && <FormAlert>{errorMessage(change.error)}</FormAlert>}
      {setUp.isError && <FormAlert>{errorMessage(setUp.error)}</FormAlert>}
      {state !== "removed" && (
        <>
          <Programs detail={detail} checking={actions.pending} onCheck={doing(actions.probe)} />
          <Folders detail={detail} write={write && state !== "elsewhere"} doing={doing} />
          <Runs detail={detail} />
        </>
      )}
      <ConfirmDialog
        open={removing}
        onOpenChange={(open) => {
          setRemoving(open);
          if (!open) setUnreachable(false);
        }}
        title={t("thisComputer.removeTitle")}
        body={t(unreachable ? "thisComputer.removeLocalBody" : "thisComputer.removeBody", { name })}
        confirm={t(unreachable ? "thisComputer.removeLocal" : "s.remove")}
        onConfirm={async () => {
          try {
            await actions.forget(unreachable);
          } catch (err) {
            // Not removed on the server (it could not be reached, say): removing it here only is offered.
            setUnreachable(true);
            throw err;
          }
        }}
      />
    </>
  );
}

/** The agent programs found here, each signed in or with the one line that fixes it. */
function Programs({ detail, checking, onCheck }: { detail: ComputerDetail; checking: boolean; onCheck: () => void }) {
  const looked = detail.programs.some((p) => p.probed_at);
  return (
    <section className="flex flex-col gap-1">
      <div className="flex items-center gap-2">
        <h4 className="text-xs font-medium text-ink-3">{t("thisComputer.programs")}</h4>
        <Button variant="ghost" size="sm" disabled={checking} onClick={onCheck}>
          {t("thisComputer.checkAgain")}
        </Button>
      </div>
      {!looked && detail.programs.every((p) => !p.found) ? (
        <p className="text-sm text-ink-3">{t("thisComputer.notChecked")}</p>
      ) : (
        <ul className="text-sm text-ink-2">
          {detail.programs.map((p) => (
            <li key={p.program}>{programLine(p)}</li>
          ))}
        </ul>
      )}
    </section>
  );
}

/** A program's line: how it is signed in, or what to do about it. Billed by use is said only for an API key. */
export function programLine(p: ComputerDetail["programs"][number]): string {
  const program = p.program === "claude" || p.program === "codex" ? t(`program.${p.program}`) : p.program;
  const named = p.version ? `${program} ${p.version}` : program;
  if (!p.found) return t("thisComputer.notFound", { program });
  if (!p.signed_in)
    return t("thisComputer.notSignedIn", { program: named, command: p.program === "codex" ? "codex login" : "claude" });
  if (p.sign_in === "subscription") return t("thisComputer.subscription", { program: named });
  if (p.sign_in === "api_key") return t("thisComputer.apiKey", { program: named });
  return t("thisComputer.signedIn", { program: named });
}

/** A folder for each project the person works in: chosen in the app's folder dialog, changed or removed. */
function Folders({
  detail,
  write,
  doing,
}: {
  detail: ComputerDetail;
  write: boolean;
  doing: (request: () => Promise<unknown>) => () => void;
}) {
  const can = useCan();
  const actions = useComputerActions();
  const projects = useProjects().filter((p) => !p.archived_at && can.edit(p.id));
  return (
    <section className="flex flex-col gap-1">
      <h4 className="text-xs font-medium text-ink-3">{t("thisComputer.folders")}</h4>
      {projects.length === 0 ? (
        <p className="text-sm text-ink-3">{t("thisComputer.noProjects")}</p>
      ) : (
        <ul className="flex flex-col gap-1 text-sm">
          {projects.map((project) => {
            // By id; by key (what the folder was tied with) where the status has no id for it.
            const folder = detail.folders.find(
              (f) => f.project_id === project.id || (!f.project_id && f.project === project.key),
            );
            return (
              <li key={project.id} className="flex flex-wrap items-center gap-x-2 gap-y-1">
                <span className="w-16 shrink-0 font-medium">{project.key}</span>
                <span className="min-w-0 flex-1 truncate text-ink-2">
                  {!folder ? (
                    <span className="text-ink-3">{t("thisComputer.noFolder")}</span>
                  ) : folder.tied ? (
                    <span className="font-mono">{folder.label}</span>
                  ) : (
                    <span className="text-wait">{t("thisComputer.moved", { label: folder.label })}</span>
                  )}
                </span>
                {write && (
                  <span className="flex shrink-0 gap-1">
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={actions.pending}
                      onClick={doing(() => actions.pickFolder(project.key))}
                    >
                      {t(folder ? "thisComputer.change" : "thisComputer.chooseFolder")}
                    </Button>
                    {folder && (
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={actions.pending}
                        onClick={doing(() => actions.removeFolder(project.id))}
                      >
                        {t("thisComputer.removeFolder")}
                      </Button>
                    )}
                  </span>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

/** What agents work on here now, and the folders closed until someone looks. */
function Runs({ detail }: { detail: ComputerDetail }) {
  return (
    <section className="flex flex-col gap-1">
      <h4 className="text-xs font-medium text-ink-3">{t("thisComputer.runs")}</h4>
      {detail.runs.length === 0 && detail.closed.length === 0 ? (
        <p className="text-sm text-ink-3">{t("thisComputer.noRuns")}</p>
      ) : (
        <ul className="text-sm text-ink-2">
          {detail.runs.map((run) => (
            <li key={run.run}>
              {[run.task, run.agent && `@${run.agent}`, run.words || run.state].filter(Boolean).join(" · ")}
            </li>
          ))}
          {detail.closed.map((closed) => (
            <li key={`${closed.folder} ${closed.run}`} className="text-wait">
              {t("thisComputer.closed", { folder: closed.folder, words: closed.words })}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
