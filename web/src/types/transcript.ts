// A run's transcript as the server gives it: what the agent's program did,
// one item per thing, keyed by its ordinal (core.RunItem), and the read and
// the stream that bring them (internal/server/transcripts.go).
//
// The item is the generated row (make generate); the usage and the files a
// run changed are on the run row (types/runs.ts, held to the generated rows).
// The read's page is the server's own answer, not a row, so it is not
// generated: it is written here from transcriptPage and made of generated
// parts.

import type { RunUsage } from "@/types/runs";
import type { RunItem, RunItemMeta } from "@/types/rows.gen";

/**
 * One thing the program did. `kind`: the agent's words (`text`, Markdown), a
 * tool call and its result (`tool`), a subagent whose own items name it as
 * `parent` (`subagent`), that it thought (`thinking`), the runner's own
 * line (`notice`), or the run's plan, one a run (`plan`: its title "2 of 3
 * done", its body one entry a line marked `[ ]`, `[~]` or `[x]`); a kind
 * this page does not know is shown as a neutral line. A `text` that is
 * `running` is rewritten with the words so far as they are said.
 * `state`: running, ok or failed. `parent` is absent at the top; times are
 * the computer's clock in Unix ms.
 */
export type TranscriptItem = RunItem;

/** Small facts about an item, each told only when it applies; `exit` 0 is told. */
export type TranscriptItemMeta = RunItemMeta;

/** Where a claimed run is before its program's first event, and once it has one (core.Stage*). */
export type RunStage = "preparing" | "resuming" | "starting" | "working";

/**
 * The answer of GET /runs/{id}/items and the body of the stream's `items`
 * event. The stream sends one first, even an empty one, then one each time
 * the transcript moves; `end` once the run ended and all was sent; `gone`
 * when the person may no longer read it; `reset` when what they may read
 * changed (read again from 0); `beat` to say it is alive. A page stops at
 * about 1 MiB of bodies; a run with no transcript yet answers no items at
 * rev 0.
 */
export interface TranscriptPage {
  /** New and changed items, in rev order. */
  items: TranscriptItem[];
  /** Where to go on from: the last item's rev with `more`, else the transcript's head. */
  rev: number;
  usage?: RunUsage;
  /** A stage the page does not know is taken as not told. */
  stage?: string;
  /** There is more after this page. */
  more: boolean;
  /** The run has ended: with `more` false, everything is read. */
  ended: boolean;
}

/**
 * How much of an agent's work a person sees: everything; its words with
 * successful tool work only counted (`quiet`); or only its words, its
 * questions and its errors (`messages`).
 */
export type TranscriptShows = "all" | "quiet" | "messages";
