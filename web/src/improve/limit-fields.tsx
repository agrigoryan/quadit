// When an improvement stops: at a target, after so many tries or hours,
// or only when a person stops it. Used where one is approved and where one
// that runs is changed.

import { useState } from "react";
import { t } from "@/lib/i18n";
import type { LimitArgs } from "@/types/changes.gen";
import type { ImproveLimits } from "@/types/improve";
import { Input } from "@/ui/input";
import { Segmented } from "@/ui/segmented";

/** As they are typed. */
interface Typed {
  endless: boolean;
  target: string;
  tries: string;
  time: string;
  /** What the time is in, as it was first given: a short one reads badly in hours. */
  unit: "minutes" | "hours";
}

type Field = "target" | "tries" | "time";
/** The fields shown here, as a form's errors name them (ui/form.tsx useFieldErrors). */
export const LIMIT_FIELDS: string[] = ["target", "tries", "time"] satisfies Field[];

const TRIES_MOST = 1000;
const MINUTES_MOST = 720 * 60;
const MINUTES = { minutes: 1, hours: 60 };

function typed(limits: ImproveLimits): Typed {
  const minutes = limits.minutes ?? 0;
  const unit = minutes > 0 && minutes < 60 ? "minutes" : "hours";
  return {
    endless: !!limits.endless,
    target: limits.target === undefined ? "" : String(limits.target),
    tries: String(limits.tries ?? ""),
    time: String(Number((minutes / MINUTES[unit]).toFixed(2))),
    unit,
  };
}

const THOUSANDS = /^-?[1-9]\d{0,2}(,\d{3})+(\.\d+)?$/;

/** What is typed as a number: "1,500" too, and "1,5" as it is written where the comma is the decimal one. */
const number = (text: string) => {
  const typed = text.trim();
  return typed === ""
    ? Number.NaN
    : Number(THOUSANDS.test(typed) ? typed.replaceAll(",", "") : typed.replace(",", "."));
};

/** What is wrong with what is typed, by field; nothing for limits that do not hold. */
function wrong({ endless, target, tries, time, unit }: Typed): Partial<Record<Field, string>> {
  if (endless) return {};
  const made = number(tries);
  const long = number(time) * MINUTES[unit];
  return {
    ...(target.trim() && !Number.isFinite(number(target)) ? { target: t("improve.bad.target") } : {}),
    ...(Number.isInteger(made) && made >= 1 && made <= TRIES_MOST ? {} : { tries: t("improve.bad.tries") }),
    ...(long > 0 && long <= MINUTES_MOST ? {} : { time: t("improve.bad.time") }),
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
            minutes: Math.max(1, Math.round(number(now.time) * MINUTES[now.unit])),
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
    { name: "time", label: t("improve.time"), unit: t(`improve.time.${now.unit}`), width: "w-20" },
  ];
  const error = errors.target ?? errors.tries ?? errors.time ?? refused.target ?? refused.tries;
  return (
    <div className="flex flex-col items-start gap-3">
      <Segmented
        label={t("improve.stops")}
        value={now.endless ? "endless" : "limit"}
        onChange={(mode) => set({ endless: mode === "endless" })}
        options={[
          { value: "limit", label: t("improve.stops.limit") },
          { value: "endless", label: t("improve.stops.endless") },
        ]}
      />
      {now.endless ? (
        <p className="max-w-prose text-sm text-ink-2">{t("improve.endlessHint")}</p>
      ) : (
        <>
          <div className="flex flex-wrap gap-x-5 gap-y-3">
            {fields.map((field) => (
              <label key={field.name} className="flex flex-col gap-1 text-xs text-ink-2">
                {field.label}
                <span className="flex items-center gap-1.5 text-sm">
                  <span className={field.width}>
                    <Input
                      value={now[field.name]}
                      inputMode="decimal"
                      placeholder={field.name === "target" ? t("improve.target.none") : undefined}
                      aria-invalid={!!errors[field.name]}
                      onChange={(e) => set({ [field.name]: e.target.value })}
                      className="tnum max-md:h-9"
                    />
                  </span>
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
