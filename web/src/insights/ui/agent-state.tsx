// How an agent's state is shown, on the dashboard and on the agents page:
// what it is doing. A state is always an icon and words, never colour alone.

import { CircleDashed, Hourglass, Inbox, type LucideIcon } from "lucide-react";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import type { AgentStateName } from "@/types/dashboard";
import { WorkingMark } from "@/ui/working-mark";

/** Each state's icon and colours; the one with no icon has the working mark. */
const looks: Record<AgentStateName, { icon?: LucideIcon; tone: string }> = {
  working: { tone: "bg-accent-soft text-accent-text" },
  waiting: { icon: Hourglass, tone: "bg-wait-soft text-wait" },
  has_work: { icon: Inbox, tone: "bg-sunken text-ink border-line-strong" },
  idle: { icon: CircleDashed, tone: "bg-sunken text-ink-2 border-line" },
};

/** "Working", "Waiting", "Has work", "Idle" as a small chip. */
export function AgentStateChip({ state, className }: { state: AgentStateName; className?: string }) {
  const look = looks[state] ?? looks.idle;
  const Icon = look.icon;
  return (
    <span
      className={cx(
        "inline-flex h-5 shrink-0 items-center gap-1 rounded-sm border border-transparent px-1.5 text-xs font-medium whitespace-nowrap",
        look.tone,
        className,
      )}
    >
      {Icon ? <Icon className="size-3" aria-hidden /> : <WorkingMark />}
      {t(`ins.agent.state.${state}` as "ins.agent.state.idle")}
    </span>
  );
}
