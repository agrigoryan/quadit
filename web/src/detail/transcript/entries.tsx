// A run's transcript drawn: the agent's words as Markdown, the runner's own
// lines (a compaction as a divider), and each stretch of work as one line
// that counts it and opens to its rows: a command with the end of its
// output, an edit with its diff, a read or a search by what it was, a
// subagent that opens to its own words and work. What failed, and what
// still runs, stands outside the fold. A long list shows its newest part
// first, the rest behind "Show earlier".

import { memo, useState } from "react";
import {
  Bot,
  Brain,
  ChevronRight,
  FilePen,
  FileText,
  Globe,
  Info,
  Loader,
  type LucideIcon,
  Search,
  SquareTerminal,
  TriangleAlert,
  Wrench,
  X,
} from "lucide-react";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { lengthOfMs } from "@/lib/time";
import type { TranscriptItem } from "@/types/transcript";
import { Diff } from "@/detail/transcript/diff";
import { countWords, type Entry, type Stretch, type WorkKind, type WorkRow } from "@/detail/transcript/stretches";
import { Markdown } from "@/ui/markdown";

/** How many entries a long run shows at first, and how many more each "Show earlier" brings. */
const ENTRIES_AT_ONCE = 30;
/** The same for the rows of an opened stretch. */
const ROWS_AT_ONCE = 50;

/**
 * Where a long list starts showing: its newest `step` from the moment it
 * has any, earlier ones a step at a time when asked. Rows that come after
 * all show, so a list that grows while read does not move under the reader.
 */
function useNewestFirst(length: number, step: number) {
  const [from, setFrom] = useState<number | null>(length > 0 ? Math.max(0, length - step) : null);
  if (from === null && length > 0) setFrom(Math.max(0, length - step));
  const start = from ?? 0;
  return { start, earlier: () => setFrom(Math.max(0, start - step)) };
}

function ShowEarlier({ n, onClick }: { n: number; onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="w-fit rounded-sm text-xs text-ink-3 underline-offset-2 hover:text-ink hover:underline max-md:py-1.5"
    >
      {t("transcript.showEarlier", { n })}
    </button>
  );
}

const icons: Record<WorkKind, LucideIcon> = {
  command: SquareTerminal,
  edit: FilePen,
  read: FileText,
  search: Search,
  webSearch: Globe,
  fetch: Globe,
  subagent: Bot,
  thinking: Brain,
  other: Wrench,
};

/** A row's state as a mark: a spinner while it runs, a cross when it failed, nothing when it went well. */
function StateMark({ item }: { item: TranscriptItem }) {
  if (item.state === "running")
    return (
      <Loader
        className="size-3.5 shrink-0 animate-spin text-accent-text [animation-duration:2.4s]"
        aria-label={t("transcript.running")}
      />
    );
  if (item.state === "failed")
    return <X className="size-3.5 shrink-0 text-danger" aria-label={t("transcript.failed")} />;
  return null;
}

/** What a row says on its line, by what it is. */
function rowTitle(row: WorkRow): string {
  const { item } = row;
  if (row.kind === "thinking")
    return item.state === "running"
      ? t("transcript.thinking")
      : item.meta?.ms
        ? t("transcript.work.thoughtFor", { time: lengthOfMs(item.meta.ms) })
        : t("transcript.work.thought");
  if (row.kind === "subagent") return item.title || t("transcript.subagent");
  const title = item.title || item.meta?.path || "";
  if (row.work === "other" || row.work === "webSearch" || row.work === "fetch")
    return title ? `${item.tool ?? ""} ${title}`.trim() : (item.tool ?? "");
  return title || (item.tool ?? "");
}

/** The facts at the end of a row's line: lines an edit added and removed, a failed command's exit code, how long it took. */
function RowFacts({ item }: { item: TranscriptItem }) {
  const { added, removed, exit, ms } = item.meta ?? {};
  return (
    <span className="ml-auto flex shrink-0 items-center gap-2 pl-2 text-xs tnum text-ink-3">
      {(added !== undefined || removed !== undefined) && (
        <span>
          <span className="text-ok">+{added ?? 0}</span> <span className="text-danger">−{removed ?? 0}</span>
        </span>
      )}
      {item.state === "failed" && exit !== undefined && exit !== 0 && <span>{t("transcript.exit", { n: exit })}</span>}
      {!!ms && item.state !== "running" && <span className="max-md:hidden">{lengthOfMs(ms)}</span>}
    </span>
  );
}

/** A command's output, or what another tool gave back: the end of it, monospace, in a box that scrolls. */
function Output({ item }: { item: TranscriptItem }) {
  return (
    <div className="flex flex-col gap-1">
      {item.meta?.cut && <p className="text-xs text-ink-3">{t("transcript.outputCut")}</p>}
      <pre className="max-h-72 overflow-auto rounded-md border border-line bg-sunken px-2 py-1.5 font-mono text-xs leading-5 whitespace-pre-wrap text-ink-2 [overflow-wrap:anywhere]">
        {item.body}
      </pre>
    </div>
  );
}

function RowBody({ row }: { row: WorkRow }) {
  const { item } = row;
  if (row.kind === "subagent")
    return (
      <div className="flex flex-col gap-2 border-l-2 border-line pl-3">
        <Entries entries={row.entries} />
        {item.body?.trim() && (
          <div>
            <h5 className="text-xs font-medium text-ink-3">{t("transcript.subagentResult")}</h5>
            <Markdown text={item.body} tight />
          </div>
        )}
      </div>
    );
  if (row.kind === "tool" && row.work === "edit" && item.body)
    return <Diff text={item.body} label={t("transcript.diffOf", { path: item.meta?.path || item.title || "" })} />;
  return <Output item={item} />;
}

const opens = (row: WorkRow) =>
  row.kind === "subagent" ? row.entries.length > 0 || !!row.item.body?.trim() : row.kind === "tool" && !!row.item.body;

/**
 * Rows are made again with each write to the transcript; a row whose item
 * did not change is the same row (a subagent's own entries may have).
 */
const sameRow = (a: { row: WorkRow }, b: { row: WorkRow }) => a.row.item === b.row.item && b.row.kind !== "subagent";

/** One piece of work: its line, and what it gave back when opened. A failed one starts open. */
const Row = memo(function Row({ row }: { row: WorkRow }) {
  const { item } = row;
  const [open, setOpen] = useState(item.state === "failed");
  const kind: WorkKind = row.kind === "tool" ? row.work : row.kind;
  const Icon = item.kind === "tool" && item.state === "failed" ? TriangleAlert : icons[kind];
  const mono = row.kind === "tool" && (kind === "command" || kind === "edit" || kind === "read" || kind === "search");
  const line = (
    <>
      <Icon className={cx("size-3.5 shrink-0", item.state === "failed" ? "text-danger" : "text-ink-3")} aria-hidden />
      <span className={cx("min-w-0 truncate", mono && "font-mono text-xs", item.state === "failed" && "text-ink")}>
        {rowTitle(row)}
      </span>
      <StateMark item={item} />
      <RowFacts item={item} />
    </>
  );
  const look =
    "flex min-h-7 w-full min-w-0 items-center gap-1.5 rounded-sm px-1 text-left text-sm text-ink-2 max-md:min-h-9";
  return (
    <li className="min-w-0">
      {opens(row) ? (
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
          className={cx(look, "hover:bg-hover")}
        >
          <ChevronRight
            className={cx("size-3 shrink-0 text-ink-3 transition-transform", open && "rotate-90")}
            aria-hidden
          />
          {line}
        </button>
      ) : (
        <div className={cx(look, "pl-[1.375rem]")}>{line}</div>
      )}
      {open && opens(row) && (
        <div className="mt-1 mb-2 ml-5">
          <RowBody row={row} />
        </div>
      )}
    </li>
  );
}, sameRow);

function Rows({ rows }: { rows: WorkRow[] }) {
  const { start, earlier } = useNewestFirst(rows.length, ROWS_AT_ONCE);
  return (
    <div className="flex flex-col gap-0.5">
      {start > 0 && <ShowEarlier n={start} onClick={earlier} />}
      <ul className="flex flex-col">
        {rows.slice(start).map((row) => (
          <Row key={row.item.ordinal} row={row} />
        ))}
      </ul>
    </div>
  );
}

/** A stretch of work: its count, which opens to its rows where the setting lets it; what failed or runs stands under it. */
function StretchView({ stretch }: { stretch: Stretch }) {
  const [open, setOpen] = useState(false);
  const { count, rows, standing } = stretch;
  const canOpen = rows.length > 0;
  const words = count && (
    <>
      <span className="min-w-0 truncate">{countWords(count)}</span>
      {count.failed > 0 && (
        <span className="shrink-0 text-danger">{t("transcript.failedCount", { n: count.failed })}</span>
      )}
      {count.running && (
        <Loader
          className="size-3 shrink-0 animate-spin text-accent-text [animation-duration:2.4s]"
          aria-label={t("transcript.running")}
        />
      )}
    </>
  );
  const look =
    "flex min-h-7 w-fit max-w-full min-w-0 items-center gap-1.5 rounded-sm px-1 text-sm text-ink-3 max-md:min-h-9";
  return (
    <div className="flex flex-col">
      {words &&
        (canOpen ? (
          <button
            type="button"
            aria-expanded={open}
            onClick={() => setOpen(!open)}
            className={cx(look, "text-left hover:bg-hover hover:text-ink")}
          >
            <ChevronRight className={cx("size-3 shrink-0 transition-transform", open && "rotate-90")} aria-hidden />
            {words}
          </button>
        ) : (
          <p className={cx(look, "pl-[1.375rem]")}>{words}</p>
        ))}
      {open && canOpen ? (
        <div className="ml-2 border-l border-line pl-2">
          <Rows rows={rows} />
        </div>
      ) : (
        standing.length > 0 && (
          <div className={cx(words && "ml-2 border-l border-line pl-2")}>
            <Rows rows={standing} />
          </div>
        )
      )}
    </div>
  );
}

/** The runner's own line: a compaction as a divider across, anything else as a quiet note. */
function Notice({ item }: { item: TranscriptItem }) {
  const text = item.title || item.body || "";
  if (item.meta?.before !== undefined || item.meta?.after !== undefined)
    return (
      <p className="flex items-center gap-2 py-1 text-xs text-ink-3">
        <span aria-hidden className="h-px flex-1 bg-line" />
        <span className="shrink-0">{text}</span>
        <span aria-hidden className="h-px flex-1 bg-line" />
      </p>
    );
  const Icon = item.state === "failed" ? TriangleAlert : Info;
  return (
    <p className={cx("flex items-start gap-1.5 text-xs", item.state === "failed" ? "text-wait" : "text-ink-3")}>
      <Icon className="mt-0.5 size-3.5 shrink-0" aria-hidden />
      <span className="min-w-0 [overflow-wrap:anywhere]">{text}</span>
    </p>
  );
}

const TextEntry = memo(function TextEntry({ item }: { item: TranscriptItem }) {
  return <Markdown text={item.body ?? ""} tight />;
});

/** A run's entries, or a subagent's: the newest first when there are many. */
export function Entries({ entries }: { entries: Entry[] }) {
  const { start, earlier } = useNewestFirst(entries.length, ENTRIES_AT_ONCE);
  return (
    <div className="flex min-w-0 flex-col gap-2">
      {start > 0 && <ShowEarlier n={start} onClick={earlier} />}
      {entries
        .slice(start)
        .map((entry) =>
          entry.kind === "text" ? (
            <TextEntry key={entry.key} item={entry.item} />
          ) : entry.kind === "notice" ? (
            <Notice key={entry.key} item={entry.item} />
          ) : (
            <StretchView key={entry.key} stretch={entry} />
          ),
        )}
    </div>
  );
}
