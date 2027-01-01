// An improvement before its first try: where it stands on the way to its
// result, what its agent and Quadit do meanwhile, and what its person is
// asked.

import { Check, Circle } from "lucide-react";
import type { ReactNode } from "react";
import { useMember } from "@/data/selectors";
import { nameOf } from "@/decisions/data";
import type { Facts, Improving } from "@/improve/data";
import { Waiting } from "@/improve/waiting";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { WorkingMark } from "@/ui/working-mark";

const ROAD = ["prepare", "approve", "run", "result"] as const;

function Road({ at }: { at: number }) {
  return (
    <ol aria-label={t("improve.road")} className="grid grid-cols-4 gap-2 text-xs">
      {ROAD.map((step, i) => (
        <li
          key={step}
          aria-current={i === at ? "step" : undefined}
          className={cx(
            "border-t-2 pt-1.5",
            i < at && "border-accent text-ink-2",
            i === at && "border-accent font-medium text-ink",
            i > at && "border-line text-ink-3",
          )}
        >
          {t(`improve.road.${step}`)}
        </li>
      ))}
    </ol>
  );
}

type Stage = "done" | "now" | "asked" | "later";

function Step({ stage, title, hint }: { stage: Stage; title: string; hint: ReactNode }) {
  return (
    <li className={cx("flex gap-3 text-sm", stage === "later" && "text-ink-3")}>
      <span className="flex h-5 w-4 shrink-0 items-center justify-center">
        {stage === "done" ? (
          <Check className="size-4 text-ok" aria-hidden />
        ) : stage === "now" ? (
          <WorkingMark className="size-3 text-accent" />
        ) : (
          <Circle className="size-3.5 text-ink-3" aria-hidden />
        )}
      </span>
      <div>
        <p className="font-medium">{title}</p>
        <p className={cx("text-xs", stage !== "later" && "text-ink-2")}>{hint}</p>
      </div>
    </li>
  );
}

export function Preparing({ of, facts }: { of: Improving; facts: Facts }) {
  const { imp, task } = of;
  const agent = nameOf(useMember(task.assignee_id), t("common.someone"));
  const asked = imp.state === "asked";
  const broken = !!imp.asked?.broken;
  const measuring = !!imp.asked && !broken;
  const waits = facts.standing === "waits" || facts.standing === "halted";
  return (
    <div className="flex max-w-2xl flex-col gap-6">
      <Road at={asked ? 1 : 0} />
      {!asked && (
        <ol className="flex flex-col gap-4">
          <Step
            stage={measuring ? "done" : waits ? "asked" : "now"}
            title={t("improve.prep.find", { agent })}
            hint={
              facts.asks.length > 0
                ? t("improve.prep.asked")
                : broken
                  ? t("improve.prep.again")
                  : (imp.asked?.measure.what ?? t("improve.prep.finding"))
            }
          />
          <Step
            stage={measuring ? (waits ? "asked" : "now") : "later"}
            title={t("improve.prep.measure")}
            hint={t("improve.prep.measureHint")}
          />
          <Step stage="later" title={t("improve.prep.approve")} hint={t("improve.prep.approveHint")} />
        </ol>
      )}
      <Waiting of={of} facts={facts} />
      {!waits && <p className="text-xs text-ink-2">{t("improve.prep.leave")}</p>}
    </div>
  );
}
