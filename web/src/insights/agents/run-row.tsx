// One agent's run as a line that opens in place: its state first, in words;
// what started it; the computer that took it; when; and Stop for whoever
// may change its task while it is open. Under the line, always: why a
// queued run waits, which computer starts it, why one did not start or
// failed and what to do about it, who stopped one, and the question its
// agent asked since. Opened: its last message, what it did step by step,
// whom it was for and when. Used on the agents page and in the task panel.

import { useState } from "react";
import { Check, ChevronRight, CircleHelp, Clock, Loader, type LucideIcon, Minus, Square, X } from "lucide-react";
import { Link } from "react-router";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { useCan } from "@/data/access";
import { send } from "@/data/mutate";
import { useLookup, useMe, useMember, useRowEvenIfGone } from "@/data/selectors";
import { ago, exact, lengthOfHours } from "@/lib/time";
import type { Decision, Member } from "@/types/core";
import { isOpenRun, type Run, type WaitsFor } from "@/types/runs";
import { revealDecision } from "@/insights/decisions/reveal";
import { type StepLine, stepLines, toolKind } from "@/insights/agents/run-data";
import {
  programName,
  reasonWords,
  runTitle,
  type ShownState,
  stateWord,
  waitsWords,
} from "@/insights/agents/run-words";
import { useTaskLink } from "@/nav/task-link";
import { useSettingsBase } from "@/settings/base";
import { Avatar } from "@/ui/avatar";
import { Button } from "@/ui/button";
import { inDesktopApp } from "@/settings/computers/this-computer-data";

const marks: Record<ShownState, { icon: LucideIcon; tone: string; spins?: boolean }> = {
  requested: { icon: Clock, tone: "text-ink-2" },
  claimed: { icon: Loader, tone: "text-accent-text", spins: true },
  running: { icon: Loader, tone: "text-accent-text", spins: true },
  done: { icon: Check, tone: "text-ok" },
  awaiting: { icon: CircleHelp, tone: "text-wait" },
  failed: { icon: X, tone: "text-danger" },
  stopped: { icon: Square, tone: "text-ink-2" },
  not_started: { icon: Minus, tone: "text-ink-2" },
};

/** The state as a mark and its word, read first on the line. */
function StateMark({ shown }: { shown: ShownState }) {
  const { icon: Icon, tone, spins } = marks[shown];
  return (
    <span className={cx("flex shrink-0 items-center gap-1 text-xs font-medium", tone)}>
      <Icon
        className={cx("size-3.5", spins && "animate-spin [animation-duration:2.4s]")}
        strokeWidth={2.4}
        aria-hidden
      />
      {stateWord(shown)}
    </span>
  );
}

function TaskKey({ taskId }: { taskId: string }) {
  // A past run names its task even after the task is archived or trashed.
  const task = useRowEvenIfGone("tasks", taskId);
  const link = useTaskLink({ key: task?.key ?? "" });
  if (!task) return null;
  return (
    <Link
      {...link}
      title={task.title}
      className="relative z-[1] shrink-0 text-xs text-ink-3 tnum underline-offset-2 hover:text-ink hover:underline"
    >
      {task.key}
    </Link>
  );
}

function Fact({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex items-baseline gap-1.5">
      <dt className="text-ink-3">{label}</dt>
      <dd className="text-ink tnum">{children}</dd>
    </div>
  );
}

/** Why a queued run waits; for the reader's own run, the way to their computers where that is where to look. */
function Waits({ run, waits, agent, now }: { run: Run; waits: WaitsFor; agent: Member | undefined; now: number }) {
  const me = useMe();
  const person = useMember(run.asked_by);
  const project = useLookup("projects")[run.project_id];
  const settings = useSettingsBase();
  const mine = run.asked_by === me.user_id;
  const words = waitsWords(
    waits,
    {
      person: mine ? null : (person?.name ?? t("agents.run.someone")),
      agent: agent ? `@${agent.handle}` : t("common.agent"),
      program: programName(agent?.program),
      project: project?.key ?? "",
      inApp: inDesktopApp(),
    },
    now,
  );
  const fix = mine && ["no_computer", "no_folder", "offline", "paused"].includes(waits.reason);
  return (
    <>
      <span className="text-ink-2">{words}</span>
      {fix && (
        <Link to={`${settings}/computers`} className="w-fit text-accent-text underline-offset-2 hover:underline">
          {t(
            waits.reason === "no_computer" && inDesktopApp() ? "agents.computers.setUpHere" : "agents.waits.computers",
          )}
        </Link>
      )}
    </>
  );
}

/** The question the agent asked after its run, linking to it on the task. */
function Asked({ question, agent, taskKey }: { question: Decision; agent: Member | undefined; taskKey: string }) {
  const link = useTaskLink({ key: taskKey });
  return (
    <Link
      {...link}
      onClick={() => revealDecision(question.id)}
      className="w-fit text-ink-2 underline-offset-2 hover:text-ink hover:underline"
    >
      {t("agents.run.asked", {
        agent: agent ? `@${agent.handle}` : t("common.agent"),
        question: question.question,
      })}
    </Link>
  );
}

/**
 * Asks an open run to stop, for whoever may write its task's project, a
 * task in the trash too (its agent may still be at work); nothing for
 * anyone else or for a run that ended. A queued or starting run stops at
 * once; a working one when its computer has stopped the program, and until
 * then the button says it is stopping. Used on the run's line and on its
 * agent's card.
 */
export function StopRun({ run }: { run: Run }) {
  const agent = useMember(run.agent_id);
  const task = useRowEvenIfGone("tasks", run.task_id);
  const can = useCan();
  if (!isOpenRun(run) || !task || !can.edit(task.project_id)) return null;
  const stopping = !!run.stop_requested_at;
  return (
    <Button
      size="sm"
      disabled={stopping}
      aria-label={
        stopping
          ? undefined
          : t("agents.run.stopLabel", { agent: agent ? `@${agent.handle}` : t("common.agent"), key: task.key })
      }
      className="relative z-[1] text-ink-2"
      onClick={() => send({ type: "run.stop", args: { id: run.id } })}
    >
      {!stopping && <Square className="size-2.5 fill-current" aria-hidden />}
      {t(stopping ? "agents.run.stopping" : "agents.run.stop")}
    </Button>
  );
}

/**
 * Brings a run's line in the task panel or page that `from` is in into
 * view, opened, with the focus on it: a run's reply leads here.
 */
export function revealRun(from: Element, runId: string) {
  const place = from.closest("[data-task-panel], [data-task-page]") ?? document;
  const toggle = place.querySelector<HTMLButtonElement>(`[data-run="${runId}"] button[aria-expanded]`);
  if (!toggle) return;
  if (toggle.getAttribute("aria-expanded") === "false") toggle.click();
  toggle.scrollIntoView({ block: "center" });
  toggle.focus();
}

/** A tool as a person reads it: its plain name when it has one ("Command" for shell and Bash), else as the program names it. */
function toolName(tool: string): string {
  const kind = toolKind(tool);
  return kind ? t(`agents.step.tool.${kind}`) : tool;
}

/** Words with their `code` spans set as code, the way both programs mark a file or a command's name. */
function Words({ text }: { text: string }) {
  return text.split(/`([^`]+)`/).map((part, i) =>
    i % 2 ? (
      <code key={i} className="rounded-xs bg-sunken px-0.5 text-[0.92em]">
        {part}
      </code>
    ) : (
      part
    ),
  );
}

/** One line of what a run did. */
function Step({ line }: { line: StepLine }) {
  switch (line.kind) {
    case "words":
      return <Words text={line.text} />;
    case "tool":
      return (
        <span className="text-ink-2">
          <Words text={line.text} />
          <span className="ml-1.5 rounded-xs bg-sunken px-1 py-px text-xs">{toolName(line.tool)}</span>
        </span>
      );
    case "fold": {
      const kind = toolKind(line.tool);
      return (
        <span className="text-ink-2">
          {kind === "command" || kind === "webSearch"
            ? t(`agents.step.fold.${kind}`, { n: line.n })
            : t("agents.step.fold.other", { tool: toolName(line.tool), n: line.n })}
        </span>
      );
    }
  }
}

function RunBody({ run }: { run: Run }) {
  const person = useMember(run.asked_by);
  const steps = stepLines(run.steps ?? []);
  const dropped = run.steps_dropped ?? 0;
  const heading = "mb-0.5 text-xs font-medium text-ink-2";
  return (
    <div className="flex flex-col gap-2.5 pt-1 pr-2 pb-3 pl-7 text-sm">
      {run.summary && (
        <div>
          <h4 className={heading}>{t("agents.run.summary")}</h4>
          <p className="whitespace-pre-wrap text-ink">{run.summary}</p>
        </div>
      )}
      <div>
        <h4 className={heading}>{t("agents.run.steps")}</h4>
        {dropped > 0 && <p className="text-xs text-ink-3">{t("agents.run.stepsDropped", { n: dropped })}</p>}
        {steps.length === 0 ? (
          <p className="text-ink-3">{t("agents.run.noSteps")}</p>
        ) : (
          <ol className="flex flex-col gap-1">
            {steps.map((line, i) => (
              // Plain lines with no state of their own: their place is key enough.
              <li key={i} className="min-w-0 break-words">
                <Step line={line} />
              </li>
            ))}
          </ol>
        )}
      </div>
      <dl className="flex flex-wrap gap-x-4 gap-y-0.5 text-xs">
        {person && <Fact label={t("agents.run.for")}>{person.name}</Fact>}
        {run.machine_name && <Fact label={t("agents.run.computer")}>{run.machine_name}</Fact>}
        <Fact label={t("agents.run.queued")}>{exact(run.requested_at)}</Fact>
        {!!run.accepted_at && <Fact label={t("agents.run.started")}>{exact(run.accepted_at)}</Fact>}
        {!!run.ended_at && <Fact label={t("agents.run.ended")}>{exact(run.ended_at)}</Fact>}
      </dl>
    </div>
  );
}

/** When the line says it happened: since when a queued run waits, how long a working one has worked, when one ended. */
function timing(run: Run, now: number): string {
  if (run.state === "running") {
    const since = run.accepted_at ?? run.requested_at;
    if (now - since < 60_000) return t("agents.run.workingJustNow");
    return t("agents.run.working", { duration: lengthOfHours((now - since) / 3_600_000) });
  }
  if (isOpenRun(run)) return t("agents.run.queuedAgo", { time: ago(run.requested_at, now) });
  return ago(run.ended_at ?? run.requested_at, now);
}

interface Props {
  run: Run;
  now: number;
  /** Why it waits, for a queued run whose task was read with it. */
  waits?: WaitsFor;
  /** Name the agent on the line (the task panel does; an agent's own card does not). */
  showAgent?: boolean;
  /** Name the task on the line (an agent's card does; the task panel does not). */
  showTask?: boolean;
  /**
   * The open question its agent asked on the task, given for its newest
   * run there: a run done then waits for its answer.
   */
  question?: Decision;
  /** Leave Stop off the line: the page shows it elsewhere (an agent's card, on the run in hand). */
  noStop?: boolean;
}

export function RunRow({ run, now, waits, showAgent, showTask, question, noStop }: Props) {
  const [open, setOpen] = useState(false);
  const agent = useMember(run.agent_id);
  const task = useRowEvenIfGone("tasks", run.task_id);
  const title = runTitle(run, useMember(run.asked_by));
  const shown: ShownState = run.state === "done" && question ? "awaiting" : run.state;
  const stoppedBy = useMember(run.state === "stopped" ? run.stop_requested_by : undefined);
  const reason = run.state === "failed" || run.state === "not_started" ? reasonWords(run, agent) : null;
  const notes = "flex flex-col gap-0.5 pb-1.5 pl-5 text-xs text-ink-3";
  return (
    <li data-run={run.id} className="border-b border-line/70 last:border-b-0">
      <div className="relative flex min-h-8 items-center gap-1.5 py-1 text-sm max-md:min-h-10">
        <button
          type="button"
          aria-expanded={open}
          aria-label={t(open ? "agents.run.collapse" : "agents.run.expand", { title })}
          title={title}
          onClick={() => setOpen(!open)}
          className="flex min-w-0 flex-auto items-center gap-1.5 text-left outline-none after:absolute after:inset-0 after:content-[''] focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-accent"
        >
          <ChevronRight className={cx("size-3.5 shrink-0 text-ink-3", open && "rotate-90")} aria-hidden />
          <StateMark shown={shown} />
          {showAgent && agent && <Avatar member={agent} size="xs" />}
          {/* Cut to the line's room; the button's tooltip has it whole. */}
          <span className="min-w-0 truncate">{title}</span>
        </button>
        {/* Shrinks far faster than the title: the computer's name gives way before the title's words do. */}
        {run.machine_name && (
          <span className="max-w-40 min-w-0 shrink-[50] truncate text-xs text-ink-3 max-md:hidden">
            {run.machine_name}
          </span>
        )}
        {showTask && <TaskKey taskId={run.task_id} />}
        <span className="shrink-0 text-xs text-ink-3 tnum" title={exact(run.requested_at)}>
          {timing(run, now)}
        </span>
        {!noStop && <StopRun run={run} />}
      </div>
      {run.state === "requested" && waits && (
        <p className={notes}>
          <Waits run={run} waits={waits} agent={agent} now={now} />
        </p>
      )}
      {run.state === "claimed" && (
        <p className={notes}>
          {t("agents.run.starting", {
            program: programName(run.program || agent?.program),
            computer: run.machine_name || t("agents.run.theComputer"),
          })}
        </p>
      )}
      {reason && (
        <p className={notes}>
          <span className="text-ink-2">{reason.why}</span>
          {reason.todo && <span>{reason.todo}</span>}
        </p>
      )}
      {run.state === "stopped" && run.stop_requested_by && (
        <p className={notes}>{t("agents.run.stoppedBy", { name: stoppedBy?.name ?? t("common.someone") })}</p>
      )}
      {shown === "awaiting" && question && task && (
        <p className={notes}>
          <Asked question={question} agent={agent} taskKey={task.key} />
        </p>
      )}
      {open && <RunBody run={run} />}
    </li>
  );
}
