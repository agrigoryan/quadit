// What agents did on a task, shown in the task panel: their runs (who, in
// what state, why one waits or failed, what they did step by step), and the
// branches, commits and pull requests the work lives in, each with its state
// and whether its checks pass.

import { useMemo } from "react";
import {
  CircleDot,
  CircleCheck,
  CircleX,
  Clock,
  GitBranch,
  GitCommitHorizontal,
  GitMerge,
  GitPullRequest,
  GitPullRequestClosed,
  GitPullRequestDraft,
  X,
} from "lucide-react";
import { t, tMaybe } from "@/lib/i18n";
import { useCan } from "@/data/access";
import { useOpenDecisions, useRows } from "@/data/selectors";
import type { Decision, Task, TaskLink } from "@/types/core";
import { isOpenRun, type Run } from "@/types/runs";
import { BranchCommits } from "@/detail/branch-commits";
import { linkName, useTaskLinks } from "@/detail/data";
import { Section } from "@/detail/section";
import { useNow } from "@/data/live";
import { useRunWaits } from "@/data/task-detail";
import { newestFirst } from "@/insights/agents/run-data";
import { RunRow } from "@/insights/agents/run-row";
import { removeLink } from "@/tasks/actions";
import { Badge } from "@/ui/badge";
import { IconButton } from "@/ui/button";

type Tone = "neutral" | "accent" | "ok" | "danger" | "wait";

const kinds = { branch: GitBranch, commit: GitCommitHorizontal, pr: GitPullRequest, issue: CircleDot } as const;
const states: Record<string, { icon: typeof GitMerge; tone: Tone }> = {
  open: { icon: GitPullRequest, tone: "accent" },
  draft: { icon: GitPullRequestDraft, tone: "neutral" },
  merged: { icon: GitMerge, tone: "ok" },
  closed: { icon: GitPullRequestClosed, tone: "neutral" },
};
const checks: Record<string, { icon: typeof GitMerge; tone: Tone }> = {
  passing: { icon: CircleCheck, tone: "ok" },
  failing: { icon: CircleX, tone: "danger" },
  pending: { icon: Clock, tone: "wait" },
};

/** The links the panel's own Links section keeps: plain web addresses. */
export const plainLinks = (links: TaskLink[]) => links.filter((l) => l.kind === "url");

const isWeb = (url: string | undefined): url is string => !!url && /^https?:\/\//i.test(url);

/** A state or a check result as an icon and a word; an unknown value is shown as it came. */
function Chip({
  value,
  known,
  prefix,
}: {
  value: string;
  known: typeof states;
  prefix: "taskwork.state." | "taskwork.checks.";
}) {
  const look = known[value];
  const Icon = look?.icon;
  return (
    <Badge tone={look?.tone ?? "neutral"}>
      {Icon && <Icon className="size-3" aria-hidden />}
      {tMaybe(prefix + value, value)}
    </Badge>
  );
}

function CodeLink({ link, readOnly }: { link: TaskLink; readOnly: boolean }) {
  const Icon = kinds[link.kind as keyof typeof kinds] ?? GitBranch;
  const name = linkName(link);
  const kind = tMaybe(`taskwork.kind.${link.kind}`, link.kind);
  const text = "min-w-0 flex-1 basis-40 truncate";
  return (
    <li className="flex min-h-8 min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 border-b border-line/70 py-1 text-sm last:border-b-0 max-md:min-h-10">
      <span className="flex size-4 shrink-0 items-center justify-center text-ink-2" title={kind}>
        <Icon className="size-3.5" aria-hidden />
        <span className="sr-only">{kind}</span>
      </span>
      {isWeb(link.url) ? (
        <a
          href={link.url}
          target="_blank"
          rel="noreferrer noopener"
          title={link.url}
          className={`${text} underline-offset-2 hover:underline`}
        >
          {name}
        </a>
      ) : (
        <span className={text}>{name}</span>
      )}
      <span className="ml-auto flex shrink-0 items-center gap-2">
        {link.title && link.kind === "pr" && link.ref && <span className="text-xs text-ink-3 tnum">#{link.ref}</span>}
        {link.state && <Chip value={link.state} known={states} prefix="taskwork.state." />}
        {link.checks && <Chip value={link.checks} known={checks} prefix="taskwork.checks." />}
        {!readOnly && (
          <IconButton
            label={t("taskwork.remove", { name })}
            size="sm"
            className="-mr-1 text-ink-3 max-md:size-8"
            onClick={() => removeLink(link.id)}
          >
            <X className="size-3" />
          </IconButton>
        )}
      </span>
      <BranchCommits link={link} />
    </li>
  );
}

/** Each agent's newest run on the task, by agent; `runs` come newest first. */
function newestRuns(runs: Run[]) {
  const newest = new Map<string, string>();
  for (const run of runs) if (!newest.has(run.agent_id)) newest.set(run.agent_id, run.id);
  return newest;
}

/**
 * The task's runs, open ones first, each newest first. A run is shown
 * waiting for an answer (never stored: it is read from the task's questions
 * here) when it is its agent's newest on the task, it is done, and that
 * agent has asked a question on the task that is still open.
 */
function Runs({ runs, taskId }: { runs: Run[]; taskId: string }) {
  // The clock only has to run while a run is open.
  const ongoing = runs.some(isOpenRun);
  const now = useNow(ongoing ? 15_000 : 600_000);
  const open = useOpenDecisions()[taskId];
  const waits = useRunWaits(
    taskId,
    runs.some((run) => run.state === "requested"),
  );
  const newestRun = useMemo(() => newestRuns(runs), [runs]);
  const ordered = useMemo(() => [...runs.filter(isOpenRun), ...runs.filter((run) => !isOpenRun(run))], [runs]);
  const asked = (run: Run) =>
    newestRun.get(run.agent_id) === run.id && run.state === "done"
      ? open
          ?.filter((d) => d.created_by === run.agent_id)
          .reduce<Decision | undefined>((last, d) => (last && last.created_at > d.created_at ? last : d), undefined)
      : undefined;
  return (
    <Section title={t("taskwork.runs")} meta={<span className="text-xs text-ink-3 tnum">{runs.length}</span>}>
      <ul>
        {ordered.map((run) => (
          <RunRow key={run.id} run={run} now={now} waits={waits[run.id]} showAgent question={asked(run)} />
        ))}
      </ul>
    </Section>
  );
}

/** Agents' runs and code links of a task. Draws nothing when the task has neither. */
export function TaskWork({ task }: { task: Task }) {
  const all = useRows("runs");
  const readOnly = !useCan().editTask(task);
  const runs = useMemo(() => all.filter((run) => run.task_id === task.id).sort(newestFirst), [all, task.id]);
  const links = useTaskLinks(task.id);
  const code = useMemo(() => links.filter((l) => l.kind !== "url" && l.kind !== "doc"), [links]);

  return (
    <>
      {code.length > 0 && (
        <Section title={t("taskwork.code")} meta={<span className="text-xs text-ink-3 tnum">{code.length}</span>}>
          <ul>
            {code.map((link) => (
              <CodeLink key={link.id} link={link} readOnly={readOnly} />
            ))}
          </ul>
        </Section>
      )}
      {runs.length > 0 && <Runs runs={runs} taskId={task.id} />}
    </>
  );
}
