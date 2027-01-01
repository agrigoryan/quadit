// How far an improvement that runs came: the number as it is now and was at
// the start, how much of its limits is used, and what is under way.

import { useMember } from "@/data/selectors";
import { nameOf } from "@/decisions/data";
import { bestOf, type Facts, type Improving } from "@/improve/data";
import { amount, figure, gain, gainWords, middle } from "@/improve/numbers";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { lengthOfMs } from "@/lib/time";
import type { Improvement, Measure, Try } from "@/types/improve";
import { WorkingMark } from "@/ui/working-mark";

/** How much of a limit is used: in words, and as a bar. */
function Used({ label, used, of, share }: { label: string; used: string; of?: string; share?: number }) {
  return (
    <div className="min-w-28">
      <dt className="text-xs text-ink-2">{label}</dt>
      <dd className="text-sm font-medium tnum">
        {used} {of && <span className="font-normal text-ink-2">{t("improve.limit.of", { n: of })}</span>}
      </dd>
      {share !== undefined && (
        <div aria-hidden className="mt-1 h-1 overflow-hidden rounded-full bg-sunken">
          <div className="h-full rounded-full bg-ink-3" style={{ width: `${Math.min(1, share) * 100}%` }} />
        </div>
      )}
    </div>
  );
}

/** How many tries ended: they are numbered, and the copy may not hold the first ones. */
const made = (tries: readonly Try[]) => tries.findLast((one) => one.ended_at)?.n ?? 0;

export function Progress({ imp, measure, tries }: { imp: Improvement; measure: Measure; tries: readonly Try[] }) {
  const { limits } = imp;
  const start = middle(imp.start_values) ?? 0;
  const best = bestOf(imp, tries) ?? start;
  const target = limits.endless ? undefined : limits.target;
  const left = target === undefined ? 0 : gain(measure.better, best, target);
  const worked = imp.worked_ms ?? 0;
  const most = (limits.minutes ?? 0) * 60_000;
  const time = lengthOfMs(worked) || "0m";
  return (
    <div className="flex flex-wrap items-end gap-x-10 gap-y-4">
      <p className="text-4xl leading-none font-semibold tracking-tight tnum">{amount(best, measure.unit)}</p>
      <div className="text-sm">
        <p className="font-medium">{gainWords(measure, start, best) || t("improve.justStarted")}</p>
        <p className="text-xs text-ink-2 tnum">
          {[
            t("improve.atStart", { amount: amount(start, measure.unit) }),
            left > 0 && t("improve.toTarget", { amount: amount(left, measure.unit) }),
          ]
            .filter(Boolean)
            .join(", ")}
        </p>
      </div>
      <dl className="flex flex-wrap gap-x-8 gap-y-3 md:ml-auto">
        {limits.endless ? (
          <>
            <Used label={t("improve.limit.tries")} used={figure(made(tries))} />
            <Used label={t("improve.limit.time")} used={time} />
            <Used label={t("improve.limit")} used={t("improve.limit.none")} />
          </>
        ) : (
          <>
            <Used
              label={t("improve.limit.tries")}
              used={figure(made(tries))}
              of={figure(limits.tries ?? 0)}
              share={made(tries) / (limits.tries || 1)}
            />
            <Used label={t("improve.limit.time")} used={time} of={lengthOfMs(most)} share={worked / (most || 1)} />
          </>
        )}
      </dl>
    </div>
  );
}

const STAGES = ["changing", "measuring"] as const;

/** The try under way and how far it is, or the last measuring; nothing while nothing is at it. */
export function UnderWay({ of, tries, facts }: { of: Improving; tries: readonly Try[]; facts: Facts }) {
  const agent = nameOf(useMember(of.task.assignee_id), t("common.someone"));
  const now = tries.findLast((one) => !one.ended_at);
  if (facts.standing === "finishing")
    return (
      <div className="flex items-start gap-3 rounded-lg border border-line px-4 py-3">
        <WorkingMark className="mt-1 size-3 text-accent" />
        <div>
          <p className="text-sm font-medium">{t("improve.standing.finishing")}</p>
          <p className="text-xs text-ink-2">{t("improve.finishingHint")}</p>
        </div>
      </div>
    );
  if (facts.standing !== "working" || !now) return null;
  const at = now.state === "measuring" ? 1 : 0;
  return (
    <div className="flex flex-wrap items-center gap-x-8 gap-y-3 rounded-lg border border-line px-4 py-3">
      <div className="flex min-w-0 flex-1 basis-72 items-start gap-3">
        <WorkingMark className="mt-1 size-3 text-accent" />
        <div className="min-w-0">
          <p className="line-clamp-2 text-sm font-medium [overflow-wrap:anywhere]">
            {t("improve.try.named", { n: now.n, idea: now.idea || t("improve.try.thinking") })}
          </p>
          {!!now.idea && (
            <p className="text-xs text-ink-2">
              {t(at === 0 ? "improve.try.changingHint" : "improve.try.measuringHint", { agent })}
            </p>
          )}
        </div>
      </div>
      <ol className="grid w-84 max-w-full grid-cols-2 gap-2 text-xs">
        {STAGES.map((stage, i) => (
          <li
            key={stage}
            aria-current={i === at ? "step" : undefined}
            className={cx(
              "border-t-2 pt-1",
              i <= at ? "border-accent" : "border-line",
              i === at ? "font-medium text-ink" : "text-ink-3",
            )}
          >
            {t(`improve.try.${stage}`)}
          </li>
        ))}
      </ol>
    </div>
  );
}
