// A burn-up in its panel, read live from the server: a cycle's page and an
// epic's page each show one. Where the project estimates, it counts in
// tasks or in points; it can also be read as a table.

import { useState } from "react";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { serverDay } from "@/lib/time";
import { useLive } from "@/data/live";
import type { CycleChart } from "@/types/dashboard";
import { DataTable, TableSwitch } from "@/insights/charts/base";
import { BurnUp, burnTable } from "@/insights/charts/burn-up";
import { Panel } from "@/insights/ui/panel";
import { Radio, RadioGroup } from "@/ui/radio-group";
import { Spinner } from "@/ui/spinner";

interface Props {
  title: string;
  /** The chart's read, a cycle's or an epic's. */
  path: string;
  /** The kinds of change in the feed that move it. */
  only: string[];
  /** The project estimates, so points are worth offering. */
  hasPoints: boolean;
  className?: string;
}

const UNITS = ["tasks", "points"] as const;

export function BurnPanel({ title, path, only, hasPoints, className }: Props) {
  const [unit, setUnit] = useState<"tasks" | "points">("tasks");
  const [table, setTable] = useState(false);
  const { data, error, loading, refreshing } = useLive<CycleChart>(path, { only });
  const shown = hasPoints ? unit : "tasks";
  return (
    <Panel
      title={title}
      className={className}
      action={
        <span className="flex items-center gap-2">
          {hasPoints && (
            <RadioGroup
              label={t("chart.unit")}
              value={shown}
              onChange={setUnit}
              className="flex items-center rounded-md bg-sunken p-0.5"
            >
              {UNITS.map((u) => (
                <Radio
                  key={u}
                  value={u}
                  className={cx(
                    "h-6 rounded-sm px-2 text-xs font-medium",
                    shown === u ? "bg-surface text-ink shadow-card" : "text-ink-2 hover:text-ink",
                  )}
                >
                  {t(`chart.${u}`)}
                </Radio>
              ))}
            </RadioGroup>
          )}
          <TableSwitch on={table} onChange={setTable} />
        </span>
      }
    >
      <div className={cx("max-w-4xl", refreshing && "opacity-70")}>
        {error && !data ? (
          <p role="alert" className="text-sm text-danger">
            {t("ins.loadFailed", { why: error })}
          </p>
        ) : loading || !data ? (
          <div className="flex h-[200px] items-center justify-center">
            <Spinner />
          </div>
        ) : table ? (
          <DataTable caption={title} {...burnTable(data.days, shown)} />
        ) : (
          <BurnUp title={title} days={data.days} unit={shown} today={serverDay()} />
        )}
      </div>
    </Panel>
  );
}
