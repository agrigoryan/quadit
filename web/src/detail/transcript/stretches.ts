// What a run's transcript reads as: the agent's words, each on its own, and
// between two of them its work as one stretch, folded behind a line that
// counts it ("Ran 6 commands, edited 3 files, and read 12 files") and
// names the call it is at, on that same line: a call that begins and ends
// moves nothing. A
// subagent is one row of its stretch that opens to its own words and work,
// folded the same way. A failed call, and one that did not finish, stand
// outside the fold; a subagent with a failure inside it stands as failed, so that
// the failure is one click away in every setting. A call still running when
// its run ended did not finish, and says so. How much shows follows the
// person's setting: everything; the counts only, with what failed or runs
// (`quiet`); or only the words and what failed, the runner's failed notices
// among it (`messages`). The run's plan is a card of its own at its place in
// every setting, never counted as work. An item of a kind this page does
// not know is a neutral line, never counted as work.

import { joinPhrases, t } from "@/lib/i18n";
import { lengthOfMs } from "@/lib/time";
import type { TranscriptItem, TranscriptShows } from "@/types/transcript";

/** What a piece of work is to a person, whatever the program calls its tool. */
export type WorkKind =
  "command" | "edit" | "read" | "search" | "webSearch" | "fetch" | "subagent" | "thinking" | "other";

/** The tools a person knows by another word, by the names the programs give them. */
const toolKinds = new Map<string, WorkKind>(
  Object.entries({
    Bash: "command",
    BashOutput: "command",
    KillShell: "command",
    shell: "command",
    local_shell: "command",
    exec_command: "command",
    command_execution: "command",
    run_command: "command",
    Edit: "edit",
    MultiEdit: "edit",
    Write: "edit",
    NotebookEdit: "edit",
    edit: "edit",
    write: "edit",
    apply_patch: "edit",
    file_change: "edit",
    edit_file: "edit",
    write_file: "edit",
    Read: "read",
    NotebookRead: "read",
    read: "read",
    read_file: "read",
    view: "read",
    Grep: "search",
    Glob: "search",
    LS: "search",
    grep: "search",
    glob: "search",
    list_dir: "search",
    file_search: "search",
    WebSearch: "webSearch",
    web_search: "webSearch",
    search_web: "webSearch",
    "web search": "webSearch",
    WebFetch: "fetch",
    web_fetch: "fetch",
  }) as [string, WorkKind][],
);

export function workKind(item: TranscriptItem): WorkKind {
  if (item.kind === "subagent") return "subagent";
  if (item.kind === "thinking") return "thinking";
  // A map, not an object: a tool named "constructor" is a tool like any other.
  return toolKinds.get(item.tool ?? "") ?? "other";
}

/** What every row knows of itself beside its item. */
interface RowFacts {
  /** It failed, or (a subagent) something inside it did. */
  failed: boolean;
  /** It was still running when its run ended. */
  unfinished: boolean;
}

/** One piece of work in a stretch. A subagent carries its own entries. */
export type WorkRow = RowFacts &
  (
    | { kind: "tool"; item: TranscriptItem; work: WorkKind }
    | { kind: "subagent"; item: TranscriptItem; entries: Entry[] }
    | { kind: "thinking"; item: TranscriptItem }
  );

/** What a stretch did, counted by kind; edits and reads count files, the rest calls. */
export interface WorkCount {
  counts: Partial<Record<WorkKind, number>>;
  /** The names of the tools counted as `other`, each once. */
  others: string[];
  /** How long it thought, in all. */
  thoughtMs: number;
  failed: number;
}

export interface Stretch {
  kind: "work";
  key: string;
  /** Its count; null where the setting shows only what failed. */
  count: WorkCount | null;
  /** Every row, in order, for when it is opened; empty where the setting does not open it. */
  rows: WorkRow[];
  /** The rows shown while it is folded: what failed, and (outside `messages`) what did not finish. One that stands stays. */
  standing: WorkRow[];
  /** What it is at: the newest of its calls still running. */
  now?: WorkRow;
}

export type Entry =
  /** The agent's words; `writing` while it is still saying them. */
  | { kind: "text"; key: string; item: TranscriptItem; writing: boolean }
  /** The run's plan (plan.ts): a card at its place, in every setting, never counted as work. */
  | { kind: "plan"; key: string; item: TranscriptItem }
  /** The runner's own line: a retry, a warning. */
  | { kind: "notice"; key: string; item: TranscriptItem }
  /** An item of a kind this page does not know (a newer server's): a neutral line. */
  | { kind: "unknown"; key: string; item: TranscriptItem }
  | Stretch;

const KINDS = new Set<string>(["text", "tool", "subagent", "thinking", "notice"]);

/** Whether an item changes what the setting shows: in `messages`, only words, the plan and failures do. */
export const shownIn = (item: TranscriptItem, shows: TranscriptShows) =>
  shows !== "messages" || item.kind === "text" || item.kind === "plan" || item.state === "failed";

/**
 * The line of a program that shortened its own conversation ("Compacted:
 * 152k to 31k tokens"): nothing its reader can use, and still in the
 * transcripts of runs made before the runner left it out.
 */
const isCompaction = (item: TranscriptItem) => item.kind === "notice" && /^Compacted(:|$)/.test(item.title ?? "");

/** Ordinal of the subagent each item happened in; an item whose parent is not a subagent of the run stands at the top. */
function byParent(items: readonly TranscriptItem[]): Map<number | null, TranscriptItem[]> {
  const subagents = new Set(items.filter((i) => i.kind === "subagent").map((i) => i.ordinal));
  const out = new Map<number | null, TranscriptItem[]>();
  for (const item of items) {
    const parent =
      item.parent != null && subagents.has(item.parent) && item.parent !== item.ordinal ? item.parent : null;
    let list = out.get(parent);
    if (!list) out.set(parent, (list = []));
    list.push(item);
  }
  return out;
}

function countOf(rows: WorkRow[]): WorkCount {
  const counts: Partial<Record<WorkKind, number>> = {};
  const files: Partial<Record<WorkKind, Set<string>>> = {};
  const others = new Set<string>();
  let thoughtMs = 0;
  let failed = 0;
  for (const row of rows) {
    const { item } = row;
    if (row.failed) failed++;
    if (row.kind === "thinking") {
      thoughtMs += Math.max(0, item.meta?.ms ?? 0);
      counts.thinking = (counts.thinking ?? 0) + 1;
      continue;
    }
    const kind = row.kind === "subagent" ? "subagent" : row.work;
    if (kind === "edit" || kind === "read") {
      // The same file edited three times is one file edited.
      const seen = (files[kind] ??= new Set());
      seen.add(item.meta?.path || item.title || `#${item.ordinal}`);
      counts[kind] = seen.size;
    } else {
      counts[kind] = (counts[kind] ?? 0) + 1;
    }
    if (kind === "other") others.add(item.tool || item.title || "");
  }
  return { counts, others: [...others], thoughtMs, failed };
}

/**
 * A run's items, or a subagent's, as entries: texts and notices each on
 * their own, the work between them as stretches. `ended`: the run ended,
 * and what still runs in it did not finish.
 */
export function entriesOf(items: readonly TranscriptItem[], shows: TranscriptShows, ended = false): Entry[] {
  return fold(byParent(items), null, shows, ended);
}

/** Whether a subagent's entries hold a failure, at any depth. */
const failedIn = (entries: Entry[]): boolean =>
  entries.some((entry) => entry.kind === "work" && entry.standing.some((row) => row.failed));

function fold(
  tree: Map<number | null, TranscriptItem[]>,
  parent: number | null,
  shows: TranscriptShows,
  ended: boolean,
): Entry[] {
  const out: Entry[] = [];
  let work: WorkRow[] = [];
  const close = () => {
    if (work.length === 0) return;
    const stretch = stretchOf(work, shows);
    if (stretch) out.push(stretch);
    work = [];
  };
  for (const item of tree.get(parent) ?? []) {
    if (isCompaction(item)) continue;
    const facts = { failed: item.state === "failed", unfinished: ended && item.state === "running" };
    if (item.kind === "text") {
      close();
      // Still being said, unless its run ended: then its words are as far as they went.
      const writing = item.state === "running" && !ended;
      if (item.body?.trim()) out.push({ kind: "text", key: `t${item.ordinal}`, item, writing });
    } else if (item.kind === "plan") {
      close();
      out.push({ kind: "plan", key: `p${item.ordinal}`, item });
    } else if (item.kind === "notice") {
      close();
      if (shows !== "messages" || item.state === "failed") out.push({ kind: "notice", key: `n${item.ordinal}`, item });
    } else if (!KINDS.has(item.kind)) {
      close();
      if (shows !== "messages" || item.state === "failed") out.push({ kind: "unknown", key: `u${item.ordinal}`, item });
    } else if (item.kind === "subagent") {
      // A failure inside stands in every setting (each stretch's standing rows hold its failures): so does the subagent.
      const entries = fold(tree, item.ordinal, shows, ended);
      work.push({ ...facts, failed: facts.failed || failedIn(entries), kind: "subagent", item, entries });
    } else if (item.kind === "thinking") {
      work.push({ ...facts, kind: "thinking", item });
    } else {
      work.push({ ...facts, kind: "tool", item, work: workKind(item) });
    }
  }
  close();
  return out;
}

function stretchOf(rows: WorkRow[], shows: TranscriptShows): Stretch | null {
  const key = `w${rows[0]?.item.ordinal ?? 0}`;
  const failed = rows.filter((row) => row.failed);
  if (shows === "messages")
    return failed.length ? { kind: "work", key, count: null, rows: [], standing: failed } : null;
  const standing = rows.filter((row) => row.failed || row.unfinished);
  const now = rows.findLast((row) => row.item.state === "running" && !row.unfinished);
  return { kind: "work", key, count: countOf(rows), rows: shows === "all" ? rows : [], standing, now };
}

const upperFirst = (text: string) => text.charAt(0).toLocaleUpperCase() + text.slice(1);

/** A stretch's count as a line: "Ran 6 commands, edited 3 files, and read 12 files"; "Thought for 12s" when that is all it did. */
export function countWords(count: WorkCount): string {
  const { counts, others } = count;
  const parts: string[] = [];
  for (const kind of ["command", "edit", "read", "search", "webSearch", "fetch", "subagent"] as const) {
    const n = counts[kind];
    if (n) parts.push(t(`transcript.work.${kind}`, { n }));
  }
  const other = counts.other;
  if (other) {
    const [only] = others;
    parts.push(
      others.length === 1 && only
        ? t("transcript.work.otherTool", { tool: only, n: other })
        : t("transcript.work.other", { n: other }),
    );
  }
  if (parts.length === 0)
    return count.thoughtMs > 0
      ? t("transcript.work.thoughtFor", { time: lengthOfMs(count.thoughtMs) })
      : t("transcript.work.thought");
  return upperFirst(joinPhrases(parts));
}

/**
 * What a whole run did, as a stretch's line says it: its commands, files
 * and calls, each kind counted once over all of it, and how many failed. Empty for one that made
 * no call, and for a reader who chose to see messages only.
 */
export function workWords(items: readonly TranscriptItem[], shows: TranscriptShows): string {
  if (shows === "messages") return "";
  const rows = entriesOf(items, "all", true).flatMap((entry) => (entry.kind === "work" ? entry.rows : []));
  if (!rows.some((row) => row.kind !== "thinking")) return "";
  const count = countOf(rows);
  return [countWords(count), count.failed > 0 ? t("transcript.failedCount", { n: count.failed }) : ""]
    .filter(Boolean)
    .join(" · ");
}
