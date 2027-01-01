// When an improvement stops: at a target, after so many tries or hours,
// or only when a person stops it. Used where one is approved and where one
// that runs is changed.

import { useState } from "react";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import type { LimitArgs } from "@/types/changes.gen";
import type { ImproveLimits } from "@/types/improve";
import { Input } from "@/ui/input";
import { Radio, RadioGroup } from "@/ui/radio-group";

/** As they are typed. */
interface Typed {
  endless: boolean;
  target: string;
  tries: string;
  hours: string;
}

type Field = "target" | "tries" | "hours";
/** The fields shown here, as a form's errors name them (ui/form.tsx useFieldErrors). */
export const LIMIT_FIELDS: string[] = ["target", "tries", "hours"] satisfies Field[];

const TRIES_MOST = 1000;
const HOURS_MOST = 720;

const typed = (limits: ImproveLimits): Typed => ({
  endless: !!limits.endless,
  target: limits.target === undefined ? "" : String(limits.target),
  tries: String(limits.tries ?? ""),
  hours: String(Number(((limits.minutes ?? 0) / 60).toFixed(2))),
});

/** What is typed as a number: "1,500" too. */
const number = (text: string) => (text.trim() === "" ? Number.NaN : Number(text.replaceAll(",", "")));

/** What is wrong with what is typed, by field; nothing for limits that do not hold. */
function wrong({ endless, target, tries, hours }: Typed): Partial<Record<Field, string>> {
  if (endless) return {};
  const made = number(tries);
  const long = number(hours);
  return {
    ...(target.trim() && !Number.isFinite(number(target)) ? { target: t("improve.bad.target") } : {}),
    ...(Number.isInteger(made) && made >= 1 && made <= TRIES_MOST ? {} : { tries: t("improve.bad.tries") }),
    ...(long > 0 && long <= HOURS_MOST ? {} : { hours: t("improve.bad.hours") }),
  };
}

export interface LimitsTyped {
  typed: Typed;
  set: (patch: Partial<Typed>) => void;
  errors: Partial<Record<Field, string>>;
  /** What to send; undefined while something typed is no limit. */
  args: LimitArgs | undefined;
}

/** Limits being edited, from those that hold or are suggested. */
export function useLimits(from: ImproveLimits): LimitsTyped {
  const [now, setNow] = useState(() => typed(from));
  const errors = wrong(now);
  const bad = Object.keys(errors).length > 0;
  return {
    typed: now,
    set: (patch) => setNow((was) => ({ ...was, ...patch })),
    errors,
    args: bad
      ? undefined
      : now.endless
        ? { endless: true }
        : {
            endless: false,
            target: now.target.trim() ? number(now.target) : null,
            tries: number(now.tries),
            minutes: Math.max(1, Math.round(number(now.hours) * 60)),
          },
  };
}

interface Props {
  limits: LimitsTyped;
  unit: string | undefined;
  /** Why these are suggested, in the agent's words. */
  why?: string;
  /** What the server said of them, by field. */
  refused?: Record<string, string>;
}

export function LimitFields({ limits: { typed: now, set, errors }, unit, why, refused = {} }: Props) {
  const fields: { name: Field; label: string; unit: string | undefined; width: string }[] = [
    { name: "target", label: t("improve.target"), unit, width: "w-24" },
    { name: "tries", label: t("improve.tries"), unit: t("improve.tries.unit"), width: "w-20" },
    { name: "hours", label: t("improve.hours"), unit: t("improve.hours.unit"), width: "w-20" },
  ];
  const error = errors.target ?? errors.tries ?? errors.hours ?? refused.target ?? refused.tries;
  return (
    <div className="flex flex-col gap-3">
      <RadioGroup
        label={t("improve.stops")}
        value={now.endless ? "endless" : "limit"}
        onChange={(mode) => set({ endless: mode === "endless" })}
        className="flex w-fit max-w-full items-center rounded-md bg-sunken p-0.5"
      >
        {(["limit", "endless"] as const).map((mode) => (
          <Radio
            key={mode}
            value={mode}
            className={cx(
              "h-7 rounded-sm px-2.5 text-sm font-medium max-md:h-9",
              (mode === "endless") === now.endless ? "bg-surface text-ink shadow-card" : "text-ink-2 hover:text-ink",
            )}
          >
            {t(`improve.stops.${mode}`)}
          </Radio>
        ))}
      </RadioGroup>
      {now.endless ? (
        <p className="max-w-prose text-sm text-ink-2">{t("improve.endlessHint")}</p>
      ) : (
        <>
          <div className="flex flex-wrap gap-x-5 gap-y-3">
            {fields.map((field) => (
              <label key={field.name} className="flex flex-col gap-1 text-xs text-ink-2">
                {field.label}
                <span className="flex items-center gap-1.5 text-sm">
                  <Input
                    value={now[field.name]}
                    inputMode="decimal"
                    placeholder={field.name === "target" ? t("improve.target.none") : undefined}
                    aria-invalid={!!errors[field.name]}
                    onChange={(e) => set({ [field.name]: e.target.value })}
                    className={cx(field.width, "tnum max-md:h-9")}
                  />
                  {field.unit}
                </span>
              </label>
            ))}
          </div>
          {error ? (
            <p role="alert" className="text-xs text-danger">
              {error}
            </p>
          ) : (
            <p className="max-w-prose text-xs text-ink-2">
              {why ? `${why} ` : ""}
              {t("improve.stopsHint")}
            </p>
          )}
        </>
      )}
    </div>
  );
}
