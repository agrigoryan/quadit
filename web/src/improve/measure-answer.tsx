// How an improvement is measured, proposed to a person on a decision
// (decisions/proposals.ts): what it measures now, what stays true, and the
// answer: when it stops and which agent works on it, then Start.

import "@/insights/viz.css";
import { useRow, useRows } from "@/data/selectors";
import type { AnswerProps } from "@/decisions/proposals";
import { approveMeasure, type Improving } from "@/improve/data";
import { LIMIT_FIELDS } from "@/improve/limit-fields";
import { AlwaysTrue, Readings, Script, WhichWay } from "@/improve/measure-facts";
import { amount, middle } from "@/improve/numbers";
import { SettingsFields, useSettings } from "@/improve/settings-fields";
import { t } from "@/lib/i18n";
import type { Decision } from "@/types/core";
import type { ImproveAsk } from "@/types/improve";
import { Button } from "@/ui/button";
import { FormAlert, useFieldErrors, useSubmit } from "@/ui/form";
import { Markdown } from "@/ui/markdown";

/** The improvement a decision asks about, while it asks. */
function useAsked(decision: Decision): { of: Improving; asked: ImproveAsk } | undefined {
  const imp = useRows("improvements").find((one) => one.asked?.decision_id === decision.id);
  const task = useRow("tasks", imp?.task_id);
  return imp?.asked && task ? { of: { imp, task }, asked: imp.asked } : undefined;
}

export function MeasureAbout({ decision }: { decision: Decision }) {
  const asking = useAsked(decision);
  // Answered, it reads as the words it was asked with.
  if (!asking) return decision.details ? <Markdown text={decision.details} by="shared" className="text-ink-2" /> : null;
  const { measure } = asking.asked;
  const values = asking.of.imp.start_values ?? [];
  return (
    <div className="flex flex-col gap-4 pt-1.5">
      <div className="flex flex-wrap items-end gap-x-8 gap-y-3">
        <div>
          <p className="text-xs text-ink-2">{t("improve.now")}</p>
          <p className="text-3xl font-semibold tracking-tight tnum">{amount(middle(values) ?? 0, measure.unit)}</p>
        </div>
        <div className="min-w-0 flex-1 basis-56">
          <Readings values={values} unit={measure.unit} />
        </div>
      </div>
      <div className="flex flex-col gap-1.5">
        <WhichWay measure={measure} />
        <AlwaysTrue measure={measure} />
      </div>
      <Script measure={measure} />
    </div>
  );
}

export function MeasureAnswer(props: AnswerProps) {
  const asking = useAsked(props.decision);
  return asking ? <Answer {...props} {...asking} /> : null;
}

function Answer({ viewer, onAskChanges, of, asked }: AnswerProps & { of: Improving; asked: ImproveAsk }) {
  const typed = useSettings(of, asked.limits);
  const errors = useFieldErrors(LIMIT_FIELDS);
  const { busy, run } = useSubmit(errors, { once: true });
  const { settings } = typed;
  return (
    <form
      className="mt-4 flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        if (settings && !busy) void run(() => approveMeasure(of, settings));
      }}
    >
      <SettingsFields of={typed} unit={asked.measure.unit} why={asked.why} refused={errors.fields} />
      <FormAlert>{errors.form}</FormAlert>
      <div className="flex flex-wrap items-center gap-2">
        <Button
          type="submit"
          variant={viewer.mine ? "move" : "secondary"}
          className="max-sm:h-10 max-sm:flex-1"
          disabled={!settings || busy}
          data-answer
        >
          {t("improve.start")}
        </Button>
        <Button className="max-sm:h-10 max-sm:flex-1" onClick={onAskChanges}>
          {t("decision.askChanges")}
        </Button>
      </div>
    </form>
  );
}
