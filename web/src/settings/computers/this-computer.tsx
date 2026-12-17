// "Agents on this computer": the card at the top of Settings → Computers,
// shown only inside the Quadit desktop app (this-computer-data.ts). It sets
// this computer up to run the workspace's agents, chooses a folder for each
// project, and shows the programs, what runs now, and what needs fixing.

import { type RefObject, useRef, useState } from "react";
import { errorMessage } from "@/data/api";
import { useCan } from "@/data/access";
import { useMe, useMember, useProjects } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { useComputers } from "@/settings/computers/data";
import {
  BASE_BRANCH,
  type Changed,
  ComputerError,
  inDesktopApp,
  useChangingThisComputer,
  useComputerActions,
  useOnlineSoon,
  usePauseThisComputer,
  useProbeOnOpen,
  useSetUpThisComputer,
  useThisComputer,
} from "@/settings/computers/this-computer-data";
import type { ComputerStatus, ComputerView, FolderMode } from "@/types/desktop";
import type { Computer, ComputerFolder, ComputerWorktree, MergeMode, PushMode } from "@/types/runners";
import { FolderMergePush, FolderWorktrees, folderModeWords } from "@/settings/computers/worktrees";
import { FormField, refuse, useFieldErrors } from "@/ui/form";
import { FormDialog } from "@/ui/form-dialog";
import { Input } from "@/ui/input";
import { Radio, RadioGroup } from "@/ui/radio-group";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { FormAlert } from "@/ui/form";
import { Card } from "@/ui/page-layout";

type Here = Extract<ComputerStatus, { for: "here" }>;

/**
 * What the card shows of a computer set up here: the app's state, paused
 * as the server has it, and connecting while the app's runner serves but
 * the server does not show the computer online yet.
 */
type Shown = Here["state"] | "paused" | "connecting";

const tones: Record<Shown, "ok" | "wait" | "neutral" | "danger"> = {
  serving: "ok",
  connecting: "neutral",
  paused: "wait",
  starting: "neutral",
  off: "neutral",
  terminal: "neutral",
  waiting: "neutral",
  removed: "danger",
  failed: "danger",
  not_stopped: "danger",
};

/** The card, inside the desktop app only; nothing in a browser. */
export function ThisComputerCard() {
  if (!inDesktopApp()) return null;
  return <ThisComputer />;
}

/** Runs one of the card's changes, its failure shown on the card; gives the handler for a button. */
type Doing = (request: () => Promise<unknown>) => () => void;

function ThisComputer() {
  const status = useThisComputer();
  // The last change's failure: kept here, above the card's branches, so it outlives one that a change or a poll
  // swaps for another (moved here, removed, set up again).
  const [failure, setFailure] = useState<unknown>(null);
  // Where the cursor goes when what had it is gone with the computer (removed): the card's title.
  const title = useRef<HTMLHeadingElement>(null);
  useProbeOnOpen();

  const doing: Doing = (request) => () => {
    setFailure(null);
    request().catch((err: unknown) => setFailure(err));
  };

  const shown = status.data;
  const oldRemoved = failure instanceof ComputerError && failure.failure === "old_removed";
  return (
    <Card className="flex flex-col gap-3">
      <h3 ref={title} tabIndex={-1} className="text-sm font-semibold outline-none">
        {t("thisComputer.title")}
      </h3>
      {!shown ? (
        <FormAlert>{status.error ? errorMessage(status.error) : ""}</FormAlert>
      ) : shown.status.for === "here" ? (
        <HereCard status={shown.status} kept={shown.kept} doing={doing} title={title} />
      ) : (
        <NotHere status={shown.status} kept={shown.kept} doing={doing} again={oldRemoved} />
      )}
      <FormAlert>{failure ? errorMessage(failure) : ""}</FormAlert>
    </Card>
  );
}

/** Not set up for this workspace: set it up (again, after a move that removed the old setup), or move it here. */
function NotHere({
  status,
  kept,
  doing,
  again,
}: {
  status: Exclude<ComputerStatus, { for: "here" }>;
  kept: boolean;
  doing: Doing;
  again: boolean;
}) {
  const can = useCan();
  const setUp = useSetUpThisComputer();
  const busy = useChangingThisComputer();
  const words =
    status.for === "none"
      ? t(can.write ? "thisComputer.none" : "thisComputer.noneReadOnly")
      : status.for === "workspace"
        ? t("thisComputer.otherWorkspace", { workspace: status.workspace })
        : t("thisComputer.otherServer");
  return (
    <>
      <p className="max-w-prose text-sm text-ink-2">{words}</p>
      {kept && <p className="text-sm text-wait">{t("thisComputer.kept")}</p>}
      {can.write && !kept && (
        <div>
          <Button variant="primary" disabled={busy} onClick={doing(() => setUp.mutateAsync(status.name))}>
            {t(
              status.for !== "none"
                ? "thisComputer.moveHere"
                : again
                  ? "thisComputer.setUpAgain"
                  : "thisComputer.setUp",
            )}
          </Button>
        </div>
      )}
    </>
  );
}

/** Set up for this workspace: its state, what it can do now, its programs, folders and runs. */
function HereCard({
  status,
  kept,
  doing,
  title,
}: {
  status: Here;
  kept: boolean;
  doing: Doing;
  title: RefObject<HTMLHeadingElement | null>;
}) {
  const can = useCan();
  const actions = useComputerActions();
  const setUp = useSetUpThisComputer();
  const pause = usePauseThisComputer();
  const busy = useChangingThisComputer();
  const [removing, setRemoving] = useState(false);
  const [unreachable, setUnreachable] = useState(false);
  const removed = useRef(false);
  const { view } = status;
  const computer = view.computer;
  const onServer = useComputers().data?.find((c) => c.id === computer.id);
  const paused = !!onServer?.paused && (status.state === "serving" || status.state === "starting");
  // On: the runner serves here, and the server shows the computer online (GET /runners).
  const state: Shown = paused
    ? "paused"
    : status.state === "serving" && !onServer?.online
      ? "connecting"
      : status.state;
  const on = state === "serving" || state === "paused" || state === "starting" || state === "connecting";
  useOnlineSoon(state === "connecting");
  // Who may do what, by the server's row for this computer: its owner all of it; an admin who is not its owner
  // also pauses and resumes it; anyone also turns the agents here off and on, and looks at the log. Not known
  // yet (the list not loaded, or the computer gone from it), only what is this computer's own.
  const me = useMe();
  const owner = useMember(onServer?.owner_id ?? "");
  const mine = !!onServer && onServer.owner_id === me.user_id && can.write;
  const pauses = !!onServer && can.write && (mine || can.administer);
  // What it said last, kept: nothing is offered to change until it answers.
  const local = !kept;
  const write = mine && !kept;
  const name = computer.name;

  const buttons = (
    <>
      {on && pauses && (
        <Button disabled={busy} onClick={doing(() => pause.mutateAsync({ id: computer.id, paused: !paused }))}>
          {t(paused ? "thisComputer.resume" : "thisComputer.pause")}
        </Button>
      )}
      {(on || state === "waiting") && (
        <Button disabled={busy} onClick={doing(actions.turnOff)}>
          {t("thisComputer.turnOff")}
        </Button>
      )}
      {(state === "off" || state === "terminal") && (
        <Button variant="primary" disabled={busy} onClick={doing(actions.turnOn)}>
          {t("thisComputer.turnOn")}
        </Button>
      )}
      {(state === "failed" || state === "not_stopped") && (
        <>
          <Button variant="primary" disabled={busy} onClick={doing(actions.turnOn)}>
            {t("thisComputer.tryAgain")}
          </Button>
          <Button disabled={busy} onClick={doing(actions.showLog)}>
            {t("thisComputer.showLog")}
          </Button>
        </>
      )}
      {state === "removed" && can.write && (
        <Button variant="primary" disabled={busy} onClick={doing(() => setUp.mutateAsync(name))}>
          {t("thisComputer.setUpAgain")}
        </Button>
      )}
      {mine && state !== "terminal" && state !== "waiting" && (
        <Button variant="ghost" disabled={busy} onClick={() => setRemoving(true)}>
          {t("thisComputer.remove")}
        </Button>
      )}
    </>
  );

  return (
    <>
      {/* Read out as it changes (On, Connecting…, Needs attention). */}
      <output className="flex flex-wrap items-center gap-2">
        <Badge tone={tones[state]}>{t(`thisComputer.state.${state}`)}</Badge>
        <span className="text-sm text-ink-2">
          {state === "serving"
            ? t("thisComputer.serving", { name })
            : state === "failed"
              ? t(status.trouble ? `thisComputer.trouble.${status.trouble}` : "thisComputer.failed")
              : t(`thisComputer.${state}`)}
        </span>
      </output>
      {onServer && !mine && (
        <p className="text-sm text-ink-3">
          {t("thisComputer.setUpBy", { owner: owner?.name ?? t("computers.ownerGone") })}
        </p>
      )}
      {kept && <p className="text-sm text-wait">{t("thisComputer.kept")}</p>}
      {local && <div className="flex flex-wrap gap-2">{buttons}</div>}
      {state !== "removed" && (
        <>
          <Programs view={view} checking={busy} onCheck={doing(actions.probe)} />
          <Folders
            view={view}
            onServer={onServer}
            write={write && state !== "terminal" && state !== "waiting"}
            doing={doing}
          />
          <Runs view={view} />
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
        finalFocus={() => (removed.current ? title.current : null)}
        onConfirm={async () => {
          try {
            await actions.forget(unreachable);
            removed.current = true;
          } catch (err) {
            // Not removed on the server, which could not be reached: removing it here only is offered.
            if (err instanceof ComputerError && err.failure === "unreachable") setUnreachable(true);
            throw err;
          }
        }}
      />
    </>
  );
}

/** The agent programs found here, each signed in or with the one line that fixes it. */
function Programs({ view, checking, onCheck }: { view: ComputerView; checking: boolean; onCheck: () => void }) {
  const looked = view.programs.some((p) => p.checked);
  return (
    <section className="flex flex-col gap-1">
      <div className="flex items-center gap-2">
        <h4 className="text-xs font-medium text-ink-3">{t("thisComputer.programs")}</h4>
        <Button variant="ghost" size="sm" disabled={checking} onClick={onCheck}>
          {t("thisComputer.checkAgain")}
        </Button>
      </div>
      {!looked && view.programs.every((p) => !p.found) ? (
        <p className="text-sm text-ink-3">{t("thisComputer.notChecked")}</p>
      ) : (
        <ul className="text-sm text-ink-2">
          {view.programs.map((p) => (
            <li key={p.program}>{programLine(p)}</li>
          ))}
        </ul>
      )}
    </section>
  );
}

/** A program's line: how it is signed in, or what to do about it. Billed by use is said only for an API key. */
export function programLine(p: ComputerView["programs"][number]): string {
  const program = t(`program.${p.program}`);
  const named = p.version ? `${program} ${p.version}` : program;
  if (!p.found) return t("thisComputer.notFound", { program });
  if (!p.signed_in)
    return t("thisComputer.notSignedIn", { program: named, command: p.program === "codex" ? "codex login" : "claude" });
  if (p.sign_in === "subscription") return t("thisComputer.subscription", { program: named });
  if (p.sign_in === "api_key") return t("thisComputer.apiKey", { program: named });
  return t("thisComputer.signedIn", { program: named });
}

/**
 * A folder for each project the person works in: chosen in the app's folder
 * dialog in the mode asked, changed, its mode changed, or removed; how
 * agents work in it and its worktrees as the server has them (GET
 * /runners), each of those removable here.
 */
function Folders({
  view,
  onServer,
  write,
  doing,
}: {
  view: ComputerView;
  onServer: Computer | undefined;
  write: boolean;
  doing: Doing;
}) {
  const can = useCan();
  const me = useMe();
  const actions = useComputerActions();
  const busy = useChangingThisComputer();
  const projects = useProjects().filter((p) => !p.archived_at && can.edit(p.id));
  const [choosing, setChoosing] = useState<{ key: string; folder?: ComputerFolder } | null>(null);
  const [moding, setModing] = useState<{ key: string; folder: ComputerFolder } | null>(null);
  const [discarding, setDiscarding] = useState<{ tree: ComputerWorktree; words: string } | null>(null);
  // The worktrees removed here, hidden until the server learns it (the computer's next look), and what the
  // quadit command said it did.
  const [removed, setRemoved] = useState<ReadonlySet<string>>(new Set());
  const [said, setSaid] = useState("");
  const gone = (tree: ComputerWorktree, answer: Changed) => {
    setRemoved((was) => new Set([...was, tree.id]));
    setSaid(answer.said ?? "");
  };

  const removeTree = (tree: ComputerWorktree) =>
    doing(async () => {
      setSaid("");
      try {
        gone(tree, await actions.removeWorktree(tree.task_id));
      } catch (err) {
        // It holds work found nowhere else: asked again, with what removing it loses; the app asks once more.
        if (err instanceof ComputerError && err.failure === "worktree_holds") {
          setDiscarding({ tree, words: err.words });
          return;
        }
        throw err;
      }
    })();

  const other = (mode: FolderMode): FolderMode => (mode === "worktree" ? "in_place" : "worktree");
  return (
    <section className="flex flex-col gap-1">
      <h4 className="text-xs font-medium text-ink-3">{t("thisComputer.folders")}</h4>
      {projects.length === 0 ? (
        <p className="text-sm text-ink-3">{t("thisComputer.noProjects")}</p>
      ) : (
        <ul className="flex flex-col gap-1 text-sm">
          {projects.map((project) => {
            // By id; by key (what the folder was tied with) where the status has no id for it.
            const folder = view.folders.find(
              (f) => f.project_id === project.id || (!f.project_id && f.project === project.key),
            );
            // How agents work in it, as the server has it.
            const held = folder && onServer?.folders?.find((f) => f.project_id === project.id);
            return (
              <li key={project.id} className="flex flex-col gap-0.5">
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                  <span className="w-16 shrink-0 font-medium">{project.key}</span>
                  <span className="min-w-0 flex-1 truncate text-ink-2">
                    {!folder ? (
                      <span className="text-ink-3">{t("thisComputer.noFolder")}</span>
                    ) : folder.tied ? (
                      <span className="font-mono">{folder.label}</span>
                    ) : (
                      <span className="text-wait">{t("thisComputer.moved", { label: folder.label })}</span>
                    )}
                    {held && <span className="text-ink-3"> · {folderModeWords(held)}</span>}
                  </span>
                  {write && (
                    <span className="flex shrink-0 gap-1">
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={busy}
                        aria-label={t(folder ? "thisComputer.changeFor" : "thisComputer.chooseFolderFor", {
                          project: project.key,
                        })}
                        onClick={() => setChoosing({ key: project.key, folder: held })}
                      >
                        {t(folder ? "thisComputer.change" : "thisComputer.chooseFolder")}
                      </Button>
                      {held && folder?.tied && (
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={busy}
                          aria-label={t("thisComputer.changeModeFor", { project: project.key })}
                          onClick={() => setModing({ key: project.key, folder: held })}
                        >
                          {t("thisComputer.changeMode")}
                        </Button>
                      )}
                      {folder && (
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={busy}
                          aria-label={t("thisComputer.removeFolderFor", { project: project.key })}
                          onClick={doing(() => actions.removeFolder(project.id))}
                        >
                          {t("thisComputer.removeFolder")}
                        </Button>
                      )}
                    </span>
                  )}
                </div>
                {held && (
                  <FolderMergePush
                    folder={held}
                    own={onServer?.owner_id === me.user_id}
                    onChange={
                      write && folder?.tied && !busy
                        ? (merge: MergeMode, push: PushMode) =>
                            doing(() => actions.setMerging(held.project_id, merge, push))()
                        : undefined
                    }
                  />
                )}
                {held && <FolderWorktrees folder={held} onRemove={write ? removeTree : undefined} removed={removed} />}
              </li>
            );
          })}
        </ul>
      )}
      {choosing && (
        <FolderDialog
          project={choosing.key}
          folder={choosing.folder}
          onPick={(place) => actions.pickFolder(choosing.key, place)}
          onClose={() => setChoosing(null)}
        />
      )}
      <ConfirmDialog
        open={!!moding}
        onOpenChange={(open) => !open && setModing(null)}
        title={
          moding ? t("thisComputer.changeModeTitle", { mode: t(`computers.mode.${other(moding.folder.mode)}`) }) : ""
        }
        body={
          moding
            ? t("thisComputer.changeModeBody", {
                project: moding.key,
                mode: t(`computers.mode.${other(moding.folder.mode)}`),
              })
            : ""
        }
        confirm={t("thisComputer.changeMode")}
        onConfirm={async () => {
          if (!moding) return;
          const mode = other(moding.folder.mode);
          await actions.setMode(moding.folder.project_id, mode, mode === "worktree" ? moding.folder.base : undefined);
        }}
      />
      <ConfirmDialog
        open={!!discarding}
        onOpenChange={(open) => !open && setDiscarding(null)}
        title={t("thisComputer.discardTitle", { key: discarding?.tree.task_key ?? "" })}
        body={t("thisComputer.discardBody", { words: discarding?.words ?? "" })}
        confirm={t("thisComputer.discard")}
        onConfirm={async () => {
          if (discarding) gone(discarding.tree, await actions.removeWorktree(discarding.tree.task_id, true));
        }}
      />
      {said && <output className="block text-xs text-ink-2">{said}</output>}
    </section>
  );
}

/** How a folder is chosen: in which mode, from which base, then in the app's folder dialog. */
type Mode = FolderMode | "auto";

function FolderDialog({
  project,
  folder,
  onPick,
  onClose,
}: {
  project: string;
  /** The folder it has, as the server has it: its mode and base are where the dialog starts. */
  folder?: ComputerFolder;
  onPick: (place: { mode?: FolderMode; base?: string }) => Promise<unknown>;
  onClose: () => void;
}) {
  const [mode, setMode] = useState<Mode>(folder?.mode ?? "auto");
  const [base, setBase] = useState(folder?.base ?? "");
  const errors = useFieldErrors(["base"]);
  const modes: Mode[] = ["auto", "worktree", "in_place"];
  const hint = mode === "auto" ? "thisComputer.mode.autoHint" : (`thisComputer.mode.${mode}Hint` as const);
  return (
    <FormDialog
      title={t("thisComputer.folderTitle", { project })}
      description={t("thisComputer.folderLead", { project })}
      submit={t("thisComputer.choose")}
      errors={errors}
      onClose={onClose}
      onSubmit={async () => {
        const branch = base.trim();
        if (mode !== "in_place" && branch && !BASE_BRANCH.test(branch)) refuse("base", t("thisComputer.baseBad"));
        await onPick({
          ...(mode === "auto" ? {} : { mode }),
          ...(mode !== "in_place" && branch ? { base: branch } : {}),
        });
      }}
    >
      <FormField label={t("thisComputer.mode")} hint={t(hint)}>
        <RadioGroup label={t("thisComputer.mode")} value={mode} onChange={setMode} className="flex flex-col gap-1">
          {modes.map((m) => (
            <Radio
              key={m}
              value={m}
              className="rounded-md border border-line px-2.5 py-1.5 text-left text-sm text-ink-2 data-[state=checked]:border-accent data-[state=checked]:text-ink"
            >
              {t(m === "auto" ? "thisComputer.mode.auto" : `computers.mode.${m}`)}
            </Radio>
          ))}
        </RadioGroup>
      </FormField>
      {mode !== "in_place" && (
        <FormField
          label={t("thisComputer.base")}
          htmlFor="folder-base"
          hint={t("thisComputer.baseHint")}
          error={errors.fields.base}
        >
          <Input
            id="folder-base"
            value={base}
            maxLength={200}
            placeholder="main"
            onChange={(e) => setBase(e.target.value)}
          />
        </FormField>
      )}
    </FormDialog>
  );
}

/** What agents work on here now, and the folders closed until someone looks. */
function Runs({ view }: { view: ComputerView }) {
  return (
    <section className="flex flex-col gap-1">
      <h4 className="text-xs font-medium text-ink-3">{t("thisComputer.runs")}</h4>
      {view.runs.length === 0 && view.closed.length === 0 ? (
        <p className="text-sm text-ink-3">{t("thisComputer.noRuns")}</p>
      ) : (
        <ul className="text-sm text-ink-2">
          {view.runs.map((run) => (
            <li key={run.task}>
              {[run.task, run.agent && `@${run.agent}`, t(`thisComputer.runState.${run.state}`)]
                .filter(Boolean)
                .join(" · ")}
            </li>
          ))}
          {view.closed.map((closed) => (
            <li key={`${closed.folder} ${closed.task}`} className="text-wait">
              {t(`thisComputer.closed.${closed.why}`, { folder: closed.folder || closed.task })}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
