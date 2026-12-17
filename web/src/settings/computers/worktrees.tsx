// A computer's folder as its owner and admins see it, on Settings →
// Computers and in "Agents on this computer": how agents work in it, the
// branch its new worktrees are made from, for a worktree folder whether a
// chat's agent merges by itself and whether it pushes, and under it its
// worktrees, each with its task (a link), its branch and the base it was
// made from (which may differ from the folder's: the folder's may have
// changed since, or be empty, origin's default branch), what it holds in
// the words a run's block uses (insights/agents/worktree-words.ts), its
// size, why it is kept, and when its computer last told, when that is long
// ago; and, to the computer's owner, the line that goes on with each
// agent's current session there in a terminal (not while a run works there). "Agents on this computer"
// adds Remove to each.

import { Link } from "react-router";
import { useNow } from "@/data/live";
import { useMember } from "@/data/selectors";
import { ResumeCopy, useWorkingIn } from "@/detail/transcript/run-place";
import { fileSize } from "@/data/files";
import { t } from "@/lib/i18n";
import { ago, dayAndMonth } from "@/lib/time";
import { baseWords, keptWords, worktreeState } from "@/insights/agents/worktree-words";
import { useTaskLink } from "@/nav/task-link";
import type { ComputerFolder, ComputerWorktree, MergeMode, PushMode, WorktreeSession } from "@/types/runners";
import { Button } from "@/ui/button";

/** Past this, when its computer last told of a worktree is said: its look runs every 10 minutes while it serves. */
const TOLD_LONG_AGO_MS = 30 * 60_000;
const WEEK_MS = 7 * 24 * 3_600_000;

/** How agents work in a folder, and for a worktree folder the branch its worktrees are made from. */
export function folderModeWords(folder: Pick<ComputerFolder, "mode" | "base">): string {
  const mode = t(`computers.mode.${folder.mode}`);
  if (folder.mode !== "worktree") return mode;
  return `${mode}, ${folder.base ? t("computers.fromBase", { base: folder.base }) : t("computers.fromDefault")}`;
}

/** A worktree folder's merge as the server has it: auto when its computer has not said. */
const mergeOf = (folder: Pick<ComputerFolder, "merge">): MergeMode => folder.merge ?? "auto";

/** A worktree folder's push as the server has it: after_merge when its computer has not said. */
const pushOf = (folder: Pick<ComputerFolder, "push">): PushMode => folder.push ?? "after_merge";

/**
 * What a chat's agent does with a worktree folder's finished branches, in
 * two plain lines: whether it merges by itself or asks first, and whether
 * it then pushes; each with the command that changes it on the computer,
 * and, where `onChange` is given (the desktop app, for the computer it
 * runs on), a button that changes it through the app, which asks first.
 * `own`: the reader is the computer's owner, the one asked and the one who
 * pushes; else the words say its owner. Nothing for a folder in place.
 */
export function FolderMergePush({
  folder,
  own,
  onChange,
}: {
  folder: ComputerFolder;
  own: boolean;
  onChange?: (merge: MergeMode, push: PushMode) => void;
}) {
  if (folder.mode !== "worktree") return null;
  const merge = mergeOf(folder);
  const push = pushOf(folder);
  const otherMerge: MergeMode = merge === "auto" ? "ask" : "auto";
  const otherPush: PushMode = push === "after_merge" ? "never" : "after_merge";
  // The one flag changed: the command keeps the folder's other settings.
  const command = (flag: string) => `quadit runner add ${folder.project_key} ${shellQuoted(folder.label)} ${flag}`;
  const whose = own ? "" : "Others";
  const line = (words: string, flag: string, button: string, label: string, change: () => void) => (
    <p className="flex flex-wrap items-baseline gap-x-2 text-xs text-ink-2">
      <span>{words}</span>
      <span className="text-ink-3">
        {t("computers.changeWith")} <code className="font-mono select-all">{command(flag)}</code>
      </span>
      {onChange && (
        <Button variant="ghost" size="sm" aria-label={label} onClick={change}>
          {button}
        </Button>
      )}
    </p>
  );
  return (
    <div className="flex flex-col gap-0.5">
      {line(
        t(`computers.merge${whose}.${merge}`),
        `--merge ${otherMerge}`,
        t(`computers.mergeTo.${otherMerge}`),
        t("computers.mergeToFor", { action: t(`computers.mergeTo.${otherMerge}`), project: folder.project_key }),
        () => onChange?.(otherMerge, push),
      )}
      {line(
        t(`computers.push${whose}.${push}`),
        `--push ${otherPush}`,
        t(`computers.pushTo.${otherPush}`),
        t("computers.mergeToFor", { action: t(`computers.pushTo.${otherPush}`), project: folder.project_key }),
        () => onChange?.(merge, otherPush),
      )}
    </div>
  );
}

/** A word for a POSIX shell, in single quotes: a label with spaces or ' is one argument (quadit expands a leading ~/ itself). */
export function shellQuoted(word: string): string {
  return `'${word.replaceAll("'", `'\\''`)}'`;
}

/** When a worktree's computer last told what it holds, when that is long ago; "" otherwise. */
function toldWords(toldAt: number | undefined, now: number): string {
  if (!toldAt || now - toldAt < TOLD_LONG_AGO_MS) return "";
  return now - toldAt < WEEK_MS
    ? t("computers.toldAgo", { time: ago(toldAt, now) })
    : t("computers.toldOn", { date: dayAndMonth(toldAt) });
}

function TaskKey({ taskKey }: { taskKey: string }) {
  const link = useTaskLink({ key: taskKey });
  return (
    <Link {...link} className="shrink-0 font-medium text-ink underline-offset-2 hover:underline">
      {taskKey}
    </Link>
  );
}

/** Each agent's current session in a worktree: of its conversation's latest generation. */
function currentSessions(sessions: readonly WorktreeSession[] = []): WorktreeSession[] {
  const latest = new Map<string, WorktreeSession>();
  for (const s of sessions) {
    const was = latest.get(s.agent_id);
    if (!was || s.generation >= was.generation) latest.set(s.agent_id, s);
  }
  return [...latest.values()];
}

/** The line that goes on with an agent's session in the worktree, labelled with the agent. */
function SessionLine({ tree, session }: { tree: ComputerWorktree; session: WorktreeSession }) {
  const agent = useMember(session.agent_id);
  return (
    <ResumeCopy
      label={t("worktree.resumeOf", { agent: agent ? `@${agent.handle}` : t("common.agent") })}
      path={tree.path}
      program={session.program}
      session={session.session}
    />
  );
}

function WorktreeRow({
  tree,
  now,
  onRemove,
}: {
  tree: ComputerWorktree;
  now: number;
  onRemove?: (tree: ComputerWorktree) => void;
}) {
  const working = useWorkingIn(tree);
  const facts = [
    worktreeState(tree, working),
    tree.bytes !== undefined ? fileSize(tree.bytes) : "",
    tree.kept ? t("computers.kept", { why: keptWords(tree) }) : "",
    toldWords(tree.told_at, now),
  ].filter(Boolean);
  return (
    <li className="flex min-w-0 flex-col gap-1">
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
        <TaskKey taskKey={tree.task_key} />
        <span className="min-w-0 truncate font-mono text-ink-2" title={tree.branch}>
          {t("computers.treeFrom", { branch: tree.branch, base: baseWords(tree.base) })}
        </span>
        <span className="text-ink-3">{facts.join(" · ")}</span>
        {onRemove && (
          <Button
            variant="ghost"
            size="sm"
            aria-label={t("thisComputer.removeWorktreeFor", { key: tree.task_key })}
            onClick={() => onRemove(tree)}
          >
            {t("thisComputer.removeWorktree")}
          </Button>
        )}
      </div>
      {/* Given to the computer's owner alone (GET /runners); not while a run works there: its agent is using the session. */}
      {!working &&
        currentSessions(tree.sessions).map((session) => (
          <SessionLine key={session.agent_id} tree={tree} session={session} />
        ))}
    </li>
  );
}

/**
 * A folder's worktrees, each with Remove when `onRemove` is given, but
 * those in `removed` (removed here a moment ago: the server learns it with
 * the computer's next look); nothing for a folder with none.
 */
export function FolderWorktrees({
  folder,
  onRemove,
  removed,
}: {
  folder: ComputerFolder;
  onRemove?: (tree: ComputerWorktree) => void;
  removed?: ReadonlySet<string>;
}) {
  const now = useNow();
  const trees = (folder.worktrees ?? []).filter((w) => !removed?.has(w.id));
  if (trees.length === 0) return null;
  return (
    <ul aria-label={t("computers.worktreesOf", { project: folder.project_key })} className="flex flex-col gap-0.5 pl-4">
      {trees.map((tree) => (
        <WorktreeRow key={tree.id} tree={tree} now={now} onRemove={onRemove} />
      ))}
    </ul>
  );
}
