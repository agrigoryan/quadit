// A project's settings for goals and reviews: whether its larger work starts
// with promises a person approves, and, of reviews before merging, which changes another
// agent checks first, what counts as a small one, and which agent checks.
// Reviews are of a task's branch: a project whose agents work straight in
// its folder has none, and says so.

import { ChevronDown, Shuffle } from "lucide-react";
import { Link } from "react-router";
import { useRows } from "@/data/selectors";
import { programName } from "@/insights/agents/run-words";
import { t } from "@/lib/i18n";
import { useAgentsFor } from "@/tasks/prompt-task";
import type { Project, ProjectSettings } from "@/types/core";
import type { ReviewRule } from "@/types/rows.gen";
import { Avatar } from "@/ui/avatar";
import { NativeSelect, SwitchRow } from "@/ui/form";
import { Card, Section } from "@/ui/page-layout";
import { Picker } from "@/ui/picker";

const RULES: { value: ReviewRule; label: () => string }[] = [
  { value: "", label: () => t("reviews.rule.asked") },
  { value: "large", label: () => t("reviews.rule.large") },
  { value: "every", label: () => t("reviews.rule.every") },
];

/** The sizes offered for a small change; one set another way is offered besides. */
const SIZES = [5, 10, 20, 50, 100, 200];
/** What the server takes a project that names none to mean (core.ReviewSmallDefault). */
const SMALL = 20;

/** The picker's word for "Quadit picks", where an agent's id would be. */
const ANY = "any";

interface Props {
  project: Project;
  disabled: boolean;
  onChange: (patch: ProjectSettings) => void;
  /** Where the project's source is set. */
  sourcePath: string;
}

export function ProjectReviews({ project, disabled, onChange, sourcePath }: Props) {
  const source = useRows("project_sources").find((s) => s.project_id === project.id);
  const agents = useAgentsFor(project.id);
  const settings = project.settings ?? {};
  const rule = settings.review ?? "";
  const small = settings.review_small || SMALL;
  const reviewer = agents.find((a) => a.user_id === settings.reviewer);
  const programs = new Set(agents.map((a) => a.program));

  const first = (
    <SwitchRow
      title={t("goals.first")}
      hint={t("goals.firstHint")}
      checked={!!settings.goals}
      disabled={disabled}
      onChange={(goals) => onChange({ goals })}
    />
  );

  if (source?.mode === "in_place") {
    const [before, after = ""] = t("reviews.inPlace", { source: "\u0000" }).split("\u0000");
    return (
      <Section title={t("goals.settings")}>
        <Card className="flex flex-col gap-3">
          {first}
          <p className="border-t border-line pt-3 text-sm text-ink-2">
            {before}
            <Link to={sourcePath} className="font-medium text-accent-text hover:underline">
              {t("project.tab.source")}
            </Link>
            {after}
          </p>
        </Card>
      </Section>
    );
  }
  return (
    <Section title={t("goals.settings")}>
      <Card className="flex flex-col gap-3">
        {first}
        <div className="border-t border-line pt-3">
          <Row id="review-rule" title={t("reviews.rule")} hint={t("reviews.ruleHint")}>
            <NativeSelect
              id="review-rule"
              aria-describedby="review-rule-hint"
              value={rule}
              disabled={disabled}
              onChange={(v) => onChange({ review: RULES.find((r) => r.value === v)?.value })}
              options={RULES.map((r) => ({ value: r.value, label: r.label() }))}
            />
          </Row>
        </div>
        {rule === "large" && (
          <Row id="review-small" title={t("reviews.small")} hint={t("reviews.smallHint")}>
            <NativeSelect
              id="review-small"
              aria-describedby="review-small-hint"
              value={String(small)}
              disabled={disabled}
              onChange={(v) => onChange({ review_small: Number(v) })}
              options={[...new Set([...SIZES, small])]
                .sort((a, b) => a - b)
                .map((n) => ({ value: String(n), label: t("reviews.lines", { n }) }))}
            />
          </Row>
        )}
        <div className="border-t border-line pt-3">
          <Row
            id="review-reviewer"
            title={t("reviews.reviewer")}
            hint={
              programs.size === 1
                ? t("reviews.reviewerSame", { program: programName(agents[0]?.program) })
                : t("reviews.reviewerHint")
            }
          >
            <Picker
              label={t("reviews.reviewer")}
              value={reviewer?.user_id ?? ANY}
              empty={t("prompt.noneHere")}
              items={[
                {
                  id: ANY,
                  label: t("reviews.reviewerAny"),
                  icon: <Shuffle className="size-3.5 text-ink-3" aria-hidden />,
                  hint: t("reviews.reviewerAnyHint"),
                },
                ...agents.map((m) => ({
                  id: m.user_id,
                  label: m.name,
                  icon: <Avatar member={m} size="xs" />,
                  hint: programName(m.program),
                  keywords: `@${m.handle}`,
                })),
              ]}
              onPick={(id) => onChange({ reviewer: id === ANY ? "" : id })}
            >
              <button
                id="review-reviewer"
                type="button"
                disabled={disabled}
                aria-describedby="review-reviewer-hint"
                className="flex h-8 min-w-0 items-center gap-1.5 rounded-md px-2 text-sm hover:bg-hover disabled:opacity-60 data-[state=open]:bg-hover max-md:h-9"
              >
                {reviewer && <Avatar member={reviewer} size="xs" />}
                <span className="truncate font-medium text-ink">{reviewer?.name ?? t("reviews.reviewerAny")}</span>
                <ChevronDown className="size-3.5 shrink-0 text-ink-3" aria-hidden />
              </button>
            </Picker>
          </Row>
        </div>
      </Card>
    </Section>
  );
}

/** A setting by its name and a line about it, its control at the right. */
function Row({ id, title, hint, children }: { id: string; title: string; hint: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-1">
      <div className="min-w-0 max-w-md flex-1 basis-60">
        <label htmlFor={id} className="block text-sm font-medium text-ink">
          {title}
        </label>
        <p id={`${id}-hint`} className="text-xs text-ink-3">
          {hint}
        </p>
      </div>
      {children}
    </div>
  );
}
