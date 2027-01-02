// How much of each provider's plan is used: a line at the very bottom of the
// sidebar, each provider's mark with its most used limit, which opens the
// list of every limit and when it resets; and the nearest limits of one
// provider, for where a provider is chosen. Nothing is there while no number
// is known.

import { Gauge } from "lucide-react";
import { useNow } from "@/data/live";
import { nearestLimit, nearestLimits, oldSince, type Plan, type PlanLimit, usePlans } from "@/data/plans";
import { cx } from "@/lib/cx";
import { t, tMaybe } from "@/lib/i18n";
import { ago, exact, localDay, timeOfDay, weekdayName } from "@/lib/time";
import type { Program } from "@/types/core";
import { IconButton } from "@/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/ui/popover";
import { ProviderMark } from "@/ui/provider-mark";

const HOUR = 60;
const DAY = 24 * HOUR;
const WEEK = 7 * DAY;

const providerName = (program: Program) => tMaybe(`run.program.${program}`, program);
const percent = (limit: PlanLimit) => t("plans.percent", { n: Math.round(limit.used) });

/** A limit's window, in full: "Week", "5 hours". */
function windowName({ minutes = 0 }: PlanLimit): string {
  if (minutes === WEEK) return t("plans.week");
  if (minutes >= DAY) return t("plans.days", { n: Math.round(minutes / DAY) });
  if (minutes >= HOUR) return t("plans.hours", { n: Math.round(minutes / HOUR) });
  return t("plans.limit");
}

/** The same where there is little room: "wk", "5h"; "" when not known. */
function windowShort({ minutes = 0 }: PlanLimit): string {
  if (minutes === WEEK) return t("plans.weekShort");
  if (minutes >= DAY) return t("time.days", { n: Math.round(minutes / DAY) });
  if (minutes >= HOUR) return t("time.hours", { n: Math.round(minutes / HOUR) });
  return "";
}

/** When a limit resets: the time within a day, the weekday with it after that. */
function resetWords(at: number, now: number): string {
  const time = timeOfDay(at);
  return t("plans.resets", {
    when: at - now < DAY * 60_000 ? time : `${weekdayName(localDay(at))} ${time}`,
  });
}

/** How near a limit is, as a colour: of the words and of its bar. */
function nearness(limit: PlanLimit): { text: string; bar: string } {
  if (limit.used >= 90) return { text: "text-danger", bar: "bg-danger" };
  if (limit.used >= 75) return { text: "text-wait", bar: "bg-wait" };
  return { text: "", bar: "bg-accent" };
}

function LimitRow({ limit, now }: { limit: PlanLimit; now: number }) {
  const near = nearness(limit);
  return (
    <li className="text-xs">
      <div className="flex items-baseline gap-2">
        <span className="min-w-0 flex-1 truncate text-ink-2">
          {windowName(limit)}
          {limit.of && <span className="text-ink-3"> · {limit.of}</span>}
        </span>
        {!!limit.resets_at && (
          <span className="shrink-0 text-ink-3" title={exact(limit.resets_at)}>
            {resetWords(limit.resets_at, now)}
          </span>
        )}
        <span className={cx("w-9 shrink-0 text-right font-medium tnum", near.text)}>{percent(limit)}</span>
      </div>
      <div className="mt-1 h-1 overflow-hidden rounded-full bg-press" aria-hidden>
        <div className={cx("h-full rounded-full", near.bar)} style={{ width: `${limit.used}%` }} />
      </div>
    </li>
  );
}

/** What stands in place of a plan's limits when there are none to show. */
function noLimitsWords(plan: Plan): string {
  if (!plan.signed_in) return t("plans.signedOut");
  if (plan.reading) return t("plans.reading");
  return plan.read_at ? t("plans.none") : t("plans.unknown");
}

const Age = ({ plan, now }: { plan: Plan; now: number }) => {
  const old = oldSince(plan, now);
  return old ? (
    <span className="text-xs text-ink-3" title={exact(old)}>
      {t("plans.old", { ago: ago(old, now) })}
    </span>
  ) : null;
};

function PlanSection({ plan, now }: { plan: Plan; now: number }) {
  const name = providerName(plan.program);
  return (
    <section aria-label={name}>
      <div className="flex items-center gap-2 text-sm">
        <ProviderMark program={plan.program} />
        <h3 className="min-w-0 flex-1 truncate font-medium">{name}</h3>
        <Age plan={plan} now={now} />
      </div>
      {plan.limits?.length ? (
        <ul className="mt-2 flex flex-col gap-2.5">
          {plan.limits.map((limit) => (
            <LimitRow key={`${limit.of ?? ""}/${limit.minutes ?? ""}`} limit={limit} now={now} />
          ))}
        </ul>
      ) : (
        <p className="mt-1 text-xs text-ink-3">{noLimitsWords(plan)}</p>
      )}
    </section>
  );
}

/** The nearest limits of one provider's plan, above its models where one is chosen. */
export function ProviderPlan({ program }: { program: Program }) {
  const plan = usePlans().find((p) => p.program === program);
  const now = useNow();
  const limits = plan ? nearestLimits(plan) : [];
  if (!plan || limits.length === 0) return null;
  return (
    <section aria-label={t("plans.title")} className="mb-1 border-b border-line px-2 pt-1 pb-2.5">
      <ul className="flex flex-col gap-2">
        {limits.map((limit) => (
          <LimitRow key={limit.of ?? ""} limit={limit} now={now} />
        ))}
      </ul>
      <Age plan={plan} now={now} />
    </section>
  );
}

/** One provider in the line: its mark, and its most used limit. */
function PlanShort({ plan, limit, now }: { plan: Plan; limit: PlanLimit; now: number }) {
  return (
    <span className={cx("flex items-center gap-1 whitespace-nowrap", !!oldSince(plan, now) && "opacity-60")}>
      <ProviderMark program={plan.program} className="size-3" />
      <span className="sr-only">{providerName(plan.program)}</span>
      <span className={cx("tnum", nearness(limit).text)}>{percent(limit)}</span>
      <span className="-ml-0.5 text-ink-3">{windowShort(limit)}</span>
    </span>
  );
}

export function PlanUsage({ collapsed }: { collapsed: boolean }) {
  const plans = usePlans();
  const now = useNow();
  const known = plans.flatMap((plan) => {
    const limit = nearestLimit(plan);
    return limit ? [{ plan, limit }] : [];
  });
  if (known.length === 0) return null;
  return (
    <Popover>
      <div className={cx("flex shrink-0 border-t border-line px-2 py-1", collapsed && "justify-center")}>
        <PopoverTrigger asChild>
          {collapsed ? (
            <IconButton label={t("plans.title")}>
              <Gauge className="size-4" />
            </IconButton>
          ) : (
            <button
              type="button"
              className="flex min-h-6 w-full flex-wrap items-center gap-x-1.5 rounded-md pr-1 pl-2 text-2xs text-ink-2 transition-colors hover:bg-press/60 hover:text-ink aria-expanded:bg-press/60 max-md:min-h-9"
            >
              <span className="sr-only">{t("plans.title")}</span>
              {known.map(({ plan, limit }) => (
                <PlanShort key={plan.program} plan={plan} limit={limit} now={now} />
              ))}
            </button>
          )}
        </PopoverTrigger>
      </div>
      <PopoverContent side="top" aria-label={t("plans.title")} className="w-80 p-3">
        <h2 className="mb-3 text-xs font-medium text-ink-3">{t("plans.title")}</h2>
        <div className="flex flex-col gap-4">
          {plans.map((plan) => (
            <PlanSection key={plan.program} plan={plan} now={now} />
          ))}
        </div>
      </PopoverContent>
    </Popover>
  );
}
