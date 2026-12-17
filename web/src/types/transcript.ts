// A run's transcript as the server gives it (phase 2 contract, sections 1
// and 2): what the agent's program did, one item per thing, keyed by its
// ordinal; the read and the stream that bring them; the usage told as it
// went; and what a run row gains with it (its model, final usage, the files
// it changed, how a stop ended).
//
// Written by hand while the server's side is built, checked against it
// (internal/server/transcripts.go, internal/core/runs.go): these are
// replaced by the types generated from the server (make generate) when
// batch 2.1 lands.

import type { Changes } from "@/types/changes.gen";
import type { Run } from "@/types/runs";

/**
 * What an item is: the agent's words (`text`, Markdown), a tool call and its
 * result (`tool`), a subagent the agent started, whose own items name it as
 * `parent` (`subagent`), that it thought (`thinking`, never with text), or
 * the runner's own line: a stage, a retry, a compaction, a warning (`notice`).
 */
export type TranscriptItemKind = "text" | "tool" | "subagent" | "thinking" | "notice";

export type TranscriptItemState = "running" | "ok" | "failed";

/** Small facts about an item, each told only when it applies. */
export interface TranscriptItemMeta {
  /** The file an edit or a read was on. */
  path?: string;
  /** Lines an edit added and removed. */
  added?: number;
  removed?: number;
  /** A command's exit code; 0 is told. */
  exit?: number;
  /** True when the body is only a part (the end of a long output). */
  cut?: boolean;
  /** How long it took, in milliseconds. */
  ms?: number;
  /** A compaction's tokens before and after. */
  before?: number;
  after?: number;
}

/** One thing the program did (run_items), as the people's read gives it. */
export interface TranscriptItem {
  /** From 1, in the order things began; an item sent again with the same ordinal replaces it. */
  ordinal: number;
  /** The run's transcript's rev at this item's last write; no two items of a run share one. */
  rev: number;
  kind: TranscriptItemKind;
  /** The ordinal of the subagent item this happened inside; absent (0) at the top. */
  parent?: number | null;
  state: TranscriptItemState;
  /** The program's name for the tool (Bash, Edit, shell, apply_patch…); empty unless a tool or a subagent. */
  tool?: string;
  /** One line: the command, the path, the subagent's task. */
  title?: string;
  /** text: the words; tool: the end of its output, or an edit's unified diff; subagent: its result. */
  body?: string;
  meta?: TranscriptItemMeta;
  /** The computer's clock, in milliseconds. */
  started_at?: number;
  ended_at?: number;
}

/** What a run used, each field only when its program told it. */
export interface RunUsage {
  model?: string;
  input_tokens?: number;
  output_tokens?: number;
  cache_read_tokens?: number;
  cache_write_tokens?: number;
  /** The context meter: tokens in use of the window. */
  context_tokens?: number;
  context_window?: number;
  cost_usd?: number;
  turns?: number;
}

/** Where a claimed run is before its program's first event, and once it has one. */
export type RunStage = "preparing" | "resuming" | "starting" | "working";

/**
 * The answer of GET /runs/{id}/items and the body of the stream's `items`
 * event. The stream sends one first, even an empty one, then one each time
 * the transcript moves; `end` once the run ended and all was sent; `gone`
 * when the person may no longer read it; `reset` when what they may read
 * changed (read again from 0); `beat` to say it is alive.
 */
export interface TranscriptPage {
  /** New and changed items, in rev order. */
  items: TranscriptItem[];
  /** Where to go on from: the last item's rev with `more`, else the transcript's head. */
  rev: number;
  usage?: RunUsage;
  stage?: RunStage | "";
  /** There is more after this page. */
  more: boolean;
  /** The run has ended: with `more` false, everything is read. */
  ended: boolean;
}

/** A file a run changed, with its lines added and removed. */
export interface FileChange {
  path: string;
  added: number;
  removed: number;
}

/** What a run row gains with transcripts (written by the run's own state changes, in the feed). */
export interface RunTranscriptFields {
  /** The model its program used, told at accept or at the end. */
  model?: string;
  /** The final usage, at the end. */
  usage?: RunUsage;
  /** The files changed during the run, the first 200 of them, at the end. */
  files?: FileChange[];
  /** How many more files changed than `files` lists. */
  files_more?: number;
  /** A force stop was asked. */
  forced?: boolean;
  /** After a stop, whether the computer reported the end itself; false when the server ended the run for want of an answer. */
  stop_confirmed?: boolean;
}

/** A run as the transcript reads it. */
export type TranscriptRun = Run & RunTranscriptFields;

/**
 * A run row with the fields batch 2.1 adds, which the generated row (and
 * so `Run`) does not name yet; the server sends them in the row as it is.
 */
export const transcriptRun = (run: Run) => run as TranscriptRun;

/** run.stop's arguments with `force`, which the generated arguments gain with batch 2.1. */
export type RunStopArgs = Changes["run.stop"] & { force?: true };

/**
 * How much of an agent's work a person sees: everything; its words with
 * successful tool work only counted (`quiet`); or only its words, its
 * questions and its errors (`messages`).
 */
export type TranscriptShows = "all" | "quiet" | "messages";
