// What a run's transcript reads as: the agent's words, each on its own, and
// between two of them its work as one stretch, folded behind a line that
// counts it ("Ran 6 commands, edited 3 files, and read 12 files"). A
// subagent is one row of its stretch that opens to its own words and work,
// folded the same way. A failed call, and one still running, stand outside
// the fold. How much shows follows the person's setting: everything; the
// counts only, with what failed or runs (`quiet`); or only the words and
// what failed (`messages`).

import { joinPhrases, t } from "@/lib/i18n";
import { lengthOfMs } from "@/lib/time";
import type { TranscriptItem, TranscriptShows } from "@/types/transcript";

/** What a piece of work is to a person, whatever the program calls its tool. */
export type WorkKind =
  "command" | "edit" | "read" | "search" | "webSearch" | "fetch" | "subagent" | "thinking" | "other";

/** The tools a person knows by another word, by the names Claude Code and Codex give them. */
const toolKinds: Record<string, WorkKind | undefined> = {
  Bash: "command",
  BashOutput: "command",
  KillShell: "command",
  shell: "command",
  local_shell: "command",
  exec_command: "command",
  command_execution: "command",
  Edit: "edit",
  MultiEdit: "edit",
  Write: "edit",
  NotebookEdit: "edit",
  edit: "edit",
  write: "edit",
  apply_patch: "edit",
  file_change: "edit",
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
  "web search": "webSearch",
  WebFetch: "fetch",
  web_fetch: "fetch",
};

export function workKind(item: TranscriptItem): WorkKind {
  if (item.kind === "subagent") return "subagent";
  if (item.kind === "thinking") return "thinking";
  return toolKinds[item.tool ?? ""] ?? "other";
}

/** One piece of work in a stretch. A subagent carries its own entries. */
export type WorkRow =
  | { kind: "tool"; item: TranscriptItem; work: WorkKind }
  | { kind: "subagent"; item: TranscriptItem; entries: Entry[] }
  | { kind: "thinking"; item: TranscriptItem };

/** What a stretch did, counted by kind; edits and reads count files, the rest calls. */
export interface WorkCount {
  counts: Partial<Record<WorkKind, number>>;
  /** The names of the tools counted as `other`, each once. */
  others: string[];
  /** How long it thought, in all. */
  thoughtMs: number;
  failed: number;
  /** A call in it is still running. */
  running: boolean;
}

export interface Stretch {
  kind: "work";
  key: string;
  /** Its count; null where the setting shows only what failed. */
  count: WorkCount | null;
  /** Every row, in order, for when it is opened; empty where the setting does not open it. */
  rows: WorkRow[];
  /** The rows shown while it is folded: what failed, and (outside `messages`) what still runs. */
  standing: WorkRow[];
}

export type Entry =
  | { kind: "text"; key: string; item: TranscriptItem }
  /** The runner's own line: a compaction, a retry, a warning. */
  | { kind: "notice"; key: string; item: TranscriptItem }
  | Stretch;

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
  let running = false;
  for (const row of rows) {
    const { item } = row;
    if (item.state === "failed") failed++;
    if (item.state === "running") running = true;
    if (row.kind === "thinking") {
      thoughtMs += item.meta?.ms ?? 0;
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
  return { counts, others: [...others], thoughtMs, failed, running };
}

/**
 * A run's items, or a subagent's, as entries: texts and notices each on
 * their own, the work between them as stretches.
 */
export function entriesOf(items: readonly TranscriptItem[], shows: TranscriptShows): Entry[] {
  return fold(byParent(items), null, shows);
}

function fold(tree: Map<number | null, TranscriptItem[]>, parent: number | null, shows: TranscriptShows): Entry[] {
  const out: Entry[] = [];
  let work: WorkRow[] = [];
  const close = () => {
    if (work.length === 0) return;
    const stretch = stretchOf(work, shows);
    if (stretch) out.push(stretch);
    work = [];
  };
  for (const item of tree.get(parent) ?? []) {
    if (item.kind === "text") {
      close();
      if (item.body?.trim()) out.push({ kind: "text", key: `t${item.ordinal}`, item });
    } else if (item.kind === "notice") {
      close();
      if (shows !== "messages") out.push({ kind: "notice", key: `n${item.ordinal}`, item });
    } else if (item.kind === "subagent") {
      work.push({ kind: "subagent", item, entries: fold(tree, item.ordinal, shows) });
    } else if (item.kind === "thinking") {
      work.push({ kind: "thinking", item });
    } else {
      work.push({ kind: "tool", item, work: workKind(item) });
    }
  }
  close();
  return out;
}

function stretchOf(rows: WorkRow[], shows: TranscriptShows): Stretch | null {
  const key = `w${rows[0]?.item.ordinal ?? 0}`;
  const failed = rows.filter((row) => row.item.state === "failed");
  if (shows === "messages")
    return failed.length ? { kind: "work", key, count: null, rows: [], standing: failed } : null;
  const standing = rows.filter((row) => row.item.state !== "ok");
  return { kind: "work", key, count: countOf(rows), rows: shows === "all" ? rows : [], standing };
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
    return count.thoughtMs
      ? t("transcript.work.thoughtFor", { time: lengthOfMs(count.thoughtMs) })
      : t("transcript.work.thought");
  return upperFirst(joinPhrases(parts));
}
