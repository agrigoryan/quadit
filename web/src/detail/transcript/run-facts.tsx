// The facts of a run (its model, how full its context is, the tokens it
// used and what it cost when its program told, whom it was for when that is
// not the reader, its branch, and when), and the files it changed. Each
// fact shows only when it is known: Codex tells no context window, so it has no meter (D6).

import { useState } from "react";
import { useMe, useMember } from "@/data/selectors";
import { startedAt } from "@/insights/agents/run-state";
import { baseWords } from "@/insights/agents/worktree-words";
import { dollars, shortCount } from "@/lib/amounts";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { exact } from "@/lib/time";
import type { Run, RunUsage } from "@/types/runs";

/** Past this share of its window, the meter warns: the program will soon compact. */
const NEARLY_FULL = 0.85;

/** How much of its context window a run uses, as a bar and in words. */
export function ContextMeter({ used, window }: { used: number; window: number }) {
  const share = Math.min(1, Math.max(0, used / window));
  // Past the window (a program that counts its own way), the bar is full; the words still say how much.
  const words = t("transcript.facts.contextOf", {
    used: shortCount(used),
    window: shortCount(window),
    percent: Math.round(share * 100),
  });
  return (
    <span className="inline-flex items-center gap-2">
      <span
        // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- the bar is drawn to match the app; <meter> is drawn by the browser
        role="meter"
        aria-valuemin={0}
        aria-valuemax={window}
        aria-valuenow={Math.min(Math.max(0, used), window)}
        aria-valuetext={words}
        aria-label={t("transcript.facts.context")}
        className="block h-1.5 w-20 shrink-0 overflow-hidden rounded-full bg-sunken"
      >
        <span
          className={cx("block h-full rounded-full", share >= NEARLY_FULL ? "bg-wait" : "bg-accent")}
          style={{ width: `${share * 100}%` }}
        />
      </span>
      <span className={cx(share >= NEARLY_FULL && "text-wait")}>{words}</span>
    </span>
  );
}

function Fact({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="col-span-2 grid grid-cols-subgrid items-baseline">
      <dt className="text-ink-2">{label}</dt>
      <dd className="min-w-0 text-ink-2 tnum [overflow-wrap:anywhere]">{children}</dd>
    </div>
  );
}

/** The tokens a run used, in and out, and those read from its cache and written to it. */
function tokenWords(usage: RunUsage): string {
  const parts: string[] = [];
  if (usage.input_tokens !== undefined) parts.push(t("transcript.facts.in", { n: shortCount(usage.input_tokens) }));
  if (usage.output_tokens !== undefined) parts.push(t("transcript.facts.out", { n: shortCount(usage.output_tokens) }));
  if (usage.cache_read_tokens) parts.push(t("transcript.facts.cached", { n: shortCount(usage.cache_read_tokens) }));
  if (usage.cache_write_tokens)
    parts.push(t("transcript.facts.cacheWritten", { n: shortCount(usage.cache_write_tokens) }));
  return parts.join(" · ");
}

/** What a run cost: a cost under a cent is said so, never "$0.00". */
const cost = (usd: number) => (usd > 0 && usd < 0.005 ? t("transcript.facts.underCent") : dollars(usd));

interface FactsProps {
  run: Run;
  usage?: RunUsage;
  /** At the side of its task, whose own part names its branch: not named again. */
  atSide?: boolean;
  className?: string;
}

/**
 * A run's facts. `usage` is what its transcript tells as it works; once it
 * ended, the run's own final usage is read.
 */
export function RunFacts({ run, usage: live, atSide, className }: FactsProps) {
  const person = useMember(run.asked_by);
  const me = useMe().user_id;
  const began = startedAt(run);
  const usage = live ?? run.usage ?? {};
  const model = run.model || usage.model;
  const tokens = tokenWords(usage);
  return (
    <dl className={cx("grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs", className)}>
      {model && <Fact label={t("transcript.facts.model")}>{model}</Fact>}
      {usage.context_tokens !== undefined && (usage.context_window ?? 0) > 0 && (
        <Fact label={t("transcript.facts.context")}>
          <ContextMeter used={usage.context_tokens} window={usage.context_window ?? 0} />
        </Fact>
      )}
      {tokens && <Fact label={t("transcript.facts.tokens")}>{tokens}</Fact>}
      {usage.cost_usd !== undefined && <Fact label={t("transcript.facts.cost")}>{cost(usage.cost_usd)}</Fact>}
      {person && person.user_id !== me && <Fact label={t("agents.run.for")}>{person.name}</Fact>}
      {!atSide && run.place?.branch && (
        <Fact label={t("transcript.facts.branch")}>
          {t("transcript.facts.branchFrom", { branch: run.place.branch, base: baseWords(run.place.base) })}
        </Fact>
      )}
      {!!began && <Fact label={t("agents.run.started")}>{exact(began)}</Fact>}
      {!!run.ended_at && <Fact label={t("agents.run.ended")}>{exact(run.ended_at)}</Fact>}
    </dl>
  );
}

/** How many files a run's footer lists before "Show all". */
const FILES_AT_ONCE = 5;

/**
 * The files a run changed, with the lines each gained and lost; the first
 * few, the rest on asking. Totals of lines only when every file is listed:
 * those of a part would read as the whole.
 */
export function RunFiles({ run }: { run: Run }) {
  const [all, setAll] = useState(false);
  const files = run.files ?? [];
  const more = run.files_more ?? 0;
  if (files.length === 0) return null;
  const shown = all ? files : files.slice(0, FILES_AT_ONCE);
  const added = files.reduce((sum, f) => sum + f.added, 0);
  const removed = files.reduce((sum, f) => sum + f.removed, 0);
  // In the project's own folder others may have changed files too while it worked: it is said so.
  const heading =
    run.place?.mode === "main"
      ? t("transcript.filesMain", { n: files.length + more })
      : t("transcript.files", { n: files.length + more });
  return (
    <section aria-label={heading} className="flex flex-col gap-1 text-xs">
      <h4 className="flex items-baseline gap-2 font-medium text-ink-2">
        {heading}
        {more === 0 && (
          <span className="font-normal tnum">
            <span className="text-ok">+{added}</span> <span className="text-danger">−{removed}</span>
          </span>
        )}
      </h4>
      <ul className="flex flex-col">
        {shown.map((file) => (
          <li key={file.path} className="flex min-w-0 items-baseline gap-2 py-0.5">
            <span className="min-w-0 flex-1 truncate font-mono text-ink-2" title={file.path}>
              {file.path}
            </span>
            <span className="shrink-0 tnum text-ink-2">
              <span className="text-ok">+{file.added}</span> <span className="text-danger">−{file.removed}</span>
            </span>
          </li>
        ))}
      </ul>
      {files.length > FILES_AT_ONCE && (
        <button
          type="button"
          onClick={() => setAll(!all)}
          className="w-fit rounded-sm text-ink-2 underline-offset-2 hover:text-ink hover:underline max-md:py-1.5"
        >
          {all
            ? t("transcript.filesFewer")
            : t(more > 0 ? "transcript.filesListed" : "transcript.filesAll", { n: files.length })}
        </button>
      )}
      {more > 0 && (all || files.length <= FILES_AT_ONCE) && (
        <p className="text-ink-2">{t("transcript.filesMore", { n: more })}</p>
      )}
    </section>
  );
}
