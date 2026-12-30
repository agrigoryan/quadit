// A run's transcript drawn: the agent's words as Markdown, the runner's own
// lines (a compaction as a divider), and each stretch of work as one line
// that counts it and opens to its rows: a command with the end of its
// output, an edit with its diff, a read or a search by what it was, a
// subagent that opens to its own words and work. The call a stretch is at
// is named on its line, and what failed stands outside the fold; a call that
// fails while watched opens. While a run works its entries only grow:
// nothing drawn is taken away again, so what is above and below keeps its
// place. A long list shows its newest part first, the rest behind "Show
// earlier". Output and diffs scroll in boxes the keyboard can reach. Images
// in the agent's words are links: the page loads nothing from a host the
// agent named.

import { memo, useEffect, useMemo, useRef, useState } from "react";
import {
  Bot,
  Brain,
  ChevronRight,
  CircleSlash,
  CircleHelp,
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
import { useNow } from "@/data/live";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { lengthOfMs } from "@/lib/time";
import type { TranscriptItem } from "@/types/transcript";
import { Diff } from "@/detail/transcript/diff";
import { settleTail, splitGrowing } from "@/detail/transcript/growing";
import { scrollBox } from "@/detail/transcript/scroll-box";
import { countWords, type Entry, type Stretch, type WorkKind, type WorkRow } from "@/detail/transcript/stretches";
import { Markdown, MarkdownParts } from "@/ui/markdown";
import { PlanCard } from "@/detail/transcript/plan-card";

/** How many entries a long run shows at first, and how many more each "Show earlier" brings. */
const ENTRIES_AT_ONCE = 30;
/** The same for the rows of an opened stretch. */
const ROWS_AT_ONCE = 50;

/**
 * Where a long list starts showing: its newest `step` while it is still
 * being read (`settled` false: pages of an earlier part are coming), then,
 * fixed to the entry it starts at, so that what comes after all shows and a
 * list that grows while read does not move under the reader. Earlier ones
 * come a step at a time when asked. A list whose first shown entry is gone
 * (the setting changed what it holds) starts again at its newest. Once the
 * last earlier step is shown, `box` takes the cursor its button had.
 */
function useNewestFirst(keys: readonly string[], step: number, settled: boolean) {
  const [from, setFrom] = useState<string | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const at = from === null ? -1 : keys.indexOf(from);
  const start = at >= 0 ? at : Math.max(0, keys.length - step);
  const want = settled && keys.length > 0 ? (keys[start] ?? null) : from;
  if (want !== from && (at < 0 || from === null)) setFrom(want);
  const earlier = () => {
    const next = Math.max(0, start - step);
    setFrom(keys[next] ?? null);
    if (next === 0) requestAnimationFrame(() => box.current?.focus());
  };
  return { start, earlier, box };
}

function ShowEarlier({ n, onClick }: { n: number; onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="w-fit rounded-sm text-xs text-ink-2 underline-offset-2 hover:text-ink hover:underline max-md:py-1.5"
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

/** A row's state as a mark: a spinner while it runs, a cross when it failed, nothing when it went well; one still running when its run ended did not finish. */
function StateMark({ row }: { row: WorkRow }) {
  const { item } = row;
  if (row.unfinished)
    return (
      <span className="flex shrink-0 items-center gap-1 text-xs text-ink-2">
        <CircleSlash className="size-3.5" aria-hidden />
        {t("transcript.unfinished")}
      </span>
    );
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

/**
 * A thinking still under way, with how long so far, ticking. From when the
 * program began it, by the server's clock; a server clock ahead of this
 * one counts from when the page first saw it. Chosen once, so that the count
 * never falls back when this clock catches up.
 */
function ThinkingNow({ item }: { item: TranscriptItem }) {
  const now = useNow(1000);
  const [since] = useState(() => {
    const seen = Date.now();
    return item.started_at && item.started_at <= seen ? item.started_at : seen;
  });
  const time = lengthOfMs(now - since);
  return <>{time ? t("transcript.thinkingFor", { time }) : t("transcript.thinking")}</>;
}

/** What a row says on its line, by what it is; never nothing. */
function rowTitle(row: WorkRow): string {
  return namedRow(row) || t("transcript.untitled");
}

function namedRow(row: WorkRow): string {
  const { item } = row;
  if (row.kind === "thinking")
    return item.state === "running" && !row.unfinished
      ? t("transcript.thinking")
      : (item.meta?.ms ?? 0) > 0
        ? t("transcript.work.thoughtFor", { time: lengthOfMs(item.meta?.ms ?? 0) })
        : t("transcript.work.thought");
  if (row.kind === "subagent") return item.title || t("transcript.subagent");
  const title = item.title || item.meta?.path || "";
  if (row.work === "other" || row.work === "webSearch" || row.work === "fetch")
    return title ? `${item.tool ?? ""} ${title}`.trim() : (item.tool ?? "");
  return title || (item.tool ?? "");
}

/** Whether a row's title is a command or a path: monospace. */
const isMono = (row: WorkRow) => row.kind === "tool" && ["command", "edit", "read", "search"].includes(row.work);

/** The facts at the end of a row's line: lines an edit added and removed, a failed command's exit code, how long it took. */
function RowFacts({ item }: { item: TranscriptItem }) {
  const { added, removed, exit, ms } = item.meta ?? {};
  return (
    <span className="ml-auto flex shrink-0 items-center gap-2 pl-2 text-xs tnum text-ink-2">
      {(added !== undefined || removed !== undefined) && (
        <span>
          <span className="text-ok">+{added ?? 0}</span> <span className="text-danger">−{removed ?? 0}</span>
        </span>
      )}
      {item.state === "failed" && exit !== undefined && exit !== 0 && <span>{t("transcript.exit", { n: exit })}</span>}
      {(ms ?? 0) > 0 && item.state !== "running" && <span className="max-md:hidden">{lengthOfMs(ms ?? 0)}</span>}
    </span>
  );
}

/** A command's output, or what another tool gave back: the end of it, monospace, in a box that scrolls. */
function Output({ item, title }: { item: TranscriptItem; title: string }) {
  return (
    <div className="flex flex-col gap-1">
      {item.meta?.cut && <p className="text-xs text-ink-2">{t("transcript.outputCut")}</p>}
      <pre
        {...scrollBox(t("transcript.outputOf", { title }))}
        className="max-h-72 overflow-auto rounded-md border border-line bg-sunken px-2 py-1.5 font-mono text-xs leading-5 whitespace-pre-wrap text-ink-2 [overflow-wrap:anywhere] focus-visible:outline-2 focus-visible:outline-accent"
      >
        {item.body}
      </pre>
    </div>
  );
}

function RowBody({ row, title }: { row: WorkRow; title: string }) {
  const { item } = row;
  // A long title is cut on the row's line: opened, it is there whole.
  const whole = title.length > 60 && (
    <p className="font-mono text-xs break-all whitespace-pre-wrap text-ink-2">{title}</p>
  );
  if (row.kind === "subagent")
    return (
      <div className="flex flex-col gap-2 border-l-2 border-line pl-3">
        {whole}
        <Entries entries={row.entries} />
        {item.body?.trim() && (
          <div>
            <h5 className="text-xs font-medium text-ink-2">{t("transcript.subagentResult")}</h5>
            <Markdown text={item.body} tight by="agent" />
          </div>
        )}
      </div>
    );
  return (
    <div className="flex flex-col gap-1">
      {whole}
      {row.kind === "tool" && row.work === "edit" && item.body ? (
        <Diff text={item.body} label={t("transcript.diffOf", { path: item.meta?.path || item.title || "" })} />
      ) : (
        item.body && <Output item={item} title={title} />
      )}
    </div>
  );
}

const opens = (row: WorkRow) =>
  row.kind === "subagent"
    ? row.entries.length > 0 || !!row.item.body?.trim()
    : !!row.item.body || rowTitle(row).length > 60;

/**
 * Rows are made again with each write to the transcript; a row whose item
 * did not change is the same row (a subagent's own entries may have), until
 * its run ends: a call still running then did not finish, with no new word
 * of the item.
 */
const sameRow = (a: { row: WorkRow }, b: { row: WorkRow }) =>
  a.row.item === b.row.item &&
  a.row.unfinished === b.row.unfinished &&
  a.row.failed === b.row.failed &&
  b.row.kind !== "subagent";

/**
 * One piece of work: its line, and what it gave back when opened. One that
 * failed (or holds a failure) starts open, and one that fails while watched
 * opens then; closed by the reader after that, it stays closed.
 */
const Row = memo(function Row({ row }: { row: WorkRow }) {
  const { item } = row;
  const [open, setOpen] = useState(row.failed);
  const [failed, setFailed] = useState(row.failed);
  if (failed !== row.failed) {
    setFailed(row.failed);
    if (row.failed) setOpen(true);
  }
  const kind: WorkKind = row.kind === "tool" ? row.work : row.kind;
  const Icon = item.kind === "tool" && item.state === "failed" ? TriangleAlert : icons[kind];
  const title = rowTitle(row);
  const line = (
    <>
      <Icon className={cx("size-3.5 shrink-0", row.failed ? "text-danger" : "text-ink-3")} aria-hidden />
      <span
        className={cx("min-w-0 truncate", isMono(row) && "font-mono text-xs", row.failed && "text-ink")}
        title={title}
      >
        {row.kind === "thinking" && item.state === "running" && !row.unfinished ? <ThinkingNow item={item} /> : title}
      </span>
      <StateMark row={row} />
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
          <RowBody row={row} title={title} />
        </div>
      )}
    </li>
  );
}, sameRow);

function Rows({ rows }: { rows: WorkRow[] }) {
  const keys = useMemo(() => rows.map((row) => String(row.item.ordinal)), [rows]);
  const { start, earlier, box } = useNewestFirst(keys, ROWS_AT_ONCE, true);
  return (
    <div ref={box} tabIndex={-1} className="flex flex-col gap-0.5 outline-none">
      {start > 0 && <ShowEarlier n={start} onClick={earlier} />}
      <ul className="flex flex-col">
        {rows.slice(start).map((row) => (
          <Row key={row.item.ordinal} row={row} />
        ))}
      </ul>
    </div>
  );
}

/** What a stretch is at, on its line: the call that runs, by its title, or a thinking and how long it has gone on. */
function AtNow({ row }: { row: WorkRow }) {
  if (row.kind === "thinking")
    return (
      <span className="shrink-0">
        <ThinkingNow key={row.item.ordinal} item={row.item} />
      </span>
    );
  const title = rowTitle(row);
  return (
    <span className={cx("min-w-0 truncate", isMono(row) && "font-mono text-xs")} title={title}>
      {title}
    </span>
  );
}

/** A stretch of work: its count and what it is at, which opens to its rows where the setting lets it; what failed stands under it. */
function StretchView({ stretch }: { stretch: Stretch }) {
  const [open, setOpen] = useState(false);
  const { count, rows, standing, now } = stretch;
  // A thinking with no other work beside it is said by what it is at alone.
  const counted = !(now?.kind === "thinking" && count && Object.keys(count.counts).length === 1);
  const canOpen = rows.length > 0;
  const words = count && (
    <>
      {counted && <span className="min-w-0 shrink-0 truncate max-md:shrink">{countWords(count)}</span>}
      {count.failed > 0 && (
        <span className="shrink-0 text-danger">{t("transcript.failedCount", { n: count.failed })}</span>
      )}
      {now && (
        <>
          {counted && <span aria-hidden>·</span>}
          <AtNow row={now} />
          <Loader
            className="size-3 shrink-0 animate-spin text-accent-text [animation-duration:2.4s]"
            aria-label={t("transcript.running")}
          />
        </>
      )}
    </>
  );
  const look =
    "flex min-h-7 w-fit max-w-full min-w-0 items-center gap-1.5 rounded-sm px-1 text-sm text-ink-2 max-md:min-h-9";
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
          <Rows key="all" rows={rows} />
        </div>
      ) : (
        standing.length > 0 && (
          <div className={cx(words && "ml-2 border-l border-line pl-2")}>
            <Rows key="standing" rows={standing} />
          </div>
        )
      )}
    </div>
  );
}

/** The runner's own line: a compaction as a divider across, anything else as a quiet note; an item of a kind this page does not know, the same. */
function Notice({ item, unknown }: { item: TranscriptItem; unknown?: boolean }) {
  const text = item.title || item.body || (unknown ? t("transcript.unknownItem") : "");
  if (!unknown && (item.meta?.before !== undefined || item.meta?.after !== undefined))
    return (
      <p className="flex items-center gap-2 py-1 text-xs text-ink-2">
        <span aria-hidden className="h-px flex-1 bg-line" />
        <span className="shrink-0">{text}</span>
        <span aria-hidden className="h-px flex-1 bg-line" />
      </p>
    );
  const Icon = item.state === "failed" ? TriangleAlert : unknown ? CircleHelp : Info;
  return (
    <p className={cx("flex items-start gap-1.5 text-xs", item.state === "failed" ? "text-wait" : "text-ink-2")}>
      <Icon className="mt-0.5 size-3.5 shrink-0" aria-hidden />
      <span className="min-w-0 [overflow-wrap:anywhere]">{text}</span>
    </p>
  );
}

/**
 * How large the agent's words are: as its reply is said where they are
 * shown (small on a task, reading size in a chat), so that its last words
 * do not change when they become the reply.
 */
type WordsSize = "tight" | "reading";

/** A block being written longer than this is drawn again at most once a second: reading it costs more than a frame. */
const OVERSIZED = 8 * 1024;
const OVERSIZED_EVERY_MS = 1000;

/**
 * The agent's words while it says them: its finished blocks, each read once,
 * and the one it is in, tidied so it does not jump (growing.ts). Nothing is
 * put under them that would go again once they are said. Not read aloud as
 * it grows.
 * A block in progress past OVERSIZED (a long list or fence) is drawn again
 * at most once a second, the newest words then; once said, the text is
 * drawn whole at once (TextEntry).
 */
function GrowingText({ body, size }: { body: string; size: WordsSize }) {
  const grown = useMemo(() => splitGrowing(body), [body]);
  const oversized = grown.tail.length > OVERSIZED;
  const [drawn, setDrawn] = useState(body);
  if (!oversized && drawn !== body) setDrawn(body);
  const latest = useRef(body);
  const drawnAt = useRef(0);
  useEffect(() => {
    latest.current = body;
  });
  useEffect(() => {
    drawnAt.current = Date.now();
  }, [drawn]);
  const behind = oversized && drawn !== body;
  useEffect(() => {
    if (!behind) return;
    const id = setTimeout(
      () => setDrawn(latest.current),
      Math.max(0, drawnAt.current + OVERSIZED_EVERY_MS - Date.now()),
    );
    return () => clearTimeout(id);
  }, [behind]);
  const { done, tail } = useMemo(() => (oversized ? splitGrowing(drawn) : grown), [oversized, drawn, grown]);
  const shown = useMemo(() => settleTail(tail), [tail]);
  return (
    <div aria-busy="true">
      <MarkdownParts parts={shown.trim() ? [...done, shown] : done} tight={size === "tight"} by="agent" />
    </div>
  );
}

interface TextEntryProps {
  item: TranscriptItem;
  writing: boolean;
  size: WordsSize;
}

const TextEntry = memo(function TextEntry({ item, writing, size }: TextEntryProps) {
  if (writing) return <GrowingText body={item.body ?? ""} size={size} />;
  return <Markdown text={item.body ?? ""} tight={size === "tight"} by="agent" />;
});

interface EntriesProps {
  entries: Entry[];
  /** False while an earlier part is still being read. */
  settled?: boolean;
  size?: WordsSize;
}

/** A run's entries, or a subagent's: the newest first when there are many. */
export function Entries({ entries, settled = true, size = "tight" }: EntriesProps) {
  const keys = useMemo(() => entries.map((entry) => entry.key), [entries]);
  const { start, earlier, box } = useNewestFirst(keys, ENTRIES_AT_ONCE, settled);
  return (
    <div ref={box} tabIndex={-1} className="flex min-w-0 flex-col gap-2 outline-none">
      {start > 0 && <ShowEarlier n={start} onClick={earlier} />}
      {entries
        .slice(start)
        .map((entry) =>
          entry.kind === "text" ? (
            <TextEntry key={entry.key} item={entry.item} writing={entry.writing} size={size} />
          ) : entry.kind === "plan" ? (
            <PlanCard key={entry.key} item={entry.item} />
          ) : entry.kind === "notice" || entry.kind === "unknown" ? (
            <Notice key={entry.key} item={entry.item} unknown={entry.kind === "unknown"} />
          ) : (
            <StretchView key={entry.key} stretch={entry} />
          ),
        )}
    </div>
  );
}
