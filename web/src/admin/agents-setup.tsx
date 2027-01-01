// Whose settings the agents' programs work with (core.Setup*): only what
// Quadit gives them, or the ones the computer's own person uses them with.
// One choice for every program, saved as it is picked.

import { type AgentsAdmin, useChangeAgents } from "@/admin/agents-data";
import type { AgentSetup } from "@/data/agents-host";
import { errorMessage } from "@/data/api";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { Badge } from "@/ui/badge";
import { FormAlert } from "@/ui/form";
import { Section } from "@/ui/page-layout";
import { Radio, RadioGroup } from "@/ui/radio-group";

const SETUPS: readonly AgentSetup[] = ["clean", "personal"];

export function SetupSection({ data }: { data: AgentsAdmin }) {
  const change = useChangeAgents();
  const picked = (change.isPending && change.variables?.setup) || data.setup;
  if (!picked) return null;
  return (
    <Section title={t("admin.agents.setup")} lead={t("admin.agents.setupLead")}>
      <div className="flex flex-col gap-2">
        <RadioGroup
          label={t("admin.agents.setup")}
          value={picked}
          onChange={(setup) => change.mutate({ setup })}
          disabled={change.isPending}
          className="grid gap-2 sm:grid-cols-2"
        >
          {SETUPS.map((setup) => (
            <Radio
              key={setup}
              value={setup}
              aria-labelledby={`setup-${setup}`}
              aria-describedby={`setup-${setup}-what`}
              className={cx(
                "flex flex-col gap-1 rounded-md border px-3 py-2.5 text-left transition-colors",
                picked === setup ? "border-accent bg-accent-soft" : "border-line bg-surface hover:bg-hover/60",
              )}
            >
              <span className="flex items-center gap-2 text-sm font-medium text-ink">
                <span id={`setup-${setup}`}>{t(`admin.agents.setup.${setup}`)}</span>
                {setup === "clean" && <Badge>{t("admin.agents.setup.recommended")}</Badge>}
              </span>
              <span id={`setup-${setup}-what`} className="text-sm text-ink-2">
                {t(`admin.agents.setup.${setup}What`)}
              </span>
            </Radio>
          ))}
        </RadioGroup>
        <p className="text-xs text-ink-3">{t("admin.agents.setup.switching")}</p>
        <FormAlert>{change.error ? errorMessage(change.error) : ""}</FormAlert>
      </div>
    </Section>
  );
}
