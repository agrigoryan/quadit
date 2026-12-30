// Uploading files and telling what kind they are.
//
// A file goes up in parts of 8 MB. If the connection drops, the same part is
// sent again once the server can be reached, from wherever the server says
// it got to, so a long upload interrupted at 60% carries on from there.
// While there is no connection an upload simply waits; the change that
// attaches the file is made by the caller after uploadFile resolves, so it
// can never be sent ahead of its file. A waiting file is held in memory
// only: reloading the page drops it, so the browser asks before leaving.

import { create } from "zustand";
import { api, ApiError, calledOff, errorMessage, NetworkError, whenReachable, workspacePath } from "@/data/api";
import { t } from "@/lib/i18n";
import { newId } from "@/lib/ids";
import { toast } from "@/lib/toast";
import { getState } from "@/data/store";
import type { FileRow } from "@/types/core";
import { localPath } from "@/lib/url";

/** Files larger than this go in parts of this size. */
const PART_BYTES = 8 * 1024 * 1024;
/** Uploads sent at the same time; the rest wait their turn. */
const AT_ONCE = 3;
/** Times in a row the server may fail on one part (answering, but with an error of its own) before the upload gives up. */
const SERVER_TRIES = 6;

export interface UploadProgress {
  /** Bytes the server has, plus those of the part on its way. */
  sent: number;
  total: number;
  /** "queued": behind other uploads. "waiting": no connection; it carries on by itself. */
  state: "queued" | "sending" | "waiting";
}

export interface UploadOptions {
  onProgress?: (progress: UploadProgress) => void;
  /** Gives the upload up. uploadFile then rejects with an AbortError. */
  signal?: AbortSignal;
}

/** One upload under way, for whoever shows them all (the top bar does). */
export interface Transfer extends UploadProgress {
  id: string;
  name: string;
}

/** Every upload under way on this page, oldest first. */
export const useTransfers = create<{ items: Transfer[] }>(() => ({ items: [] }));

// An upload is held in memory only, so leaving the page drops it: while one
// is queued, waiting or being sent, the browser asks before it lets go.
function warnBeforeLeaving(e: BeforeUnloadEvent) {
  e.preventDefault();
  // Older browsers ask only when this is set.
  e.returnValue = "";
}
if (typeof window !== "undefined") {
  useTransfers.subscribe((s) => {
    if (s.items.length > 0) window.addEventListener("beforeunload", warnBeforeLeaving);
    else window.removeEventListener("beforeunload", warnBeforeLeaving);
  });
}

/** A file as the server describes it while its parts arrive. */
interface ServerFile extends FileRow {
  received?: number;
}

let active = 0;
const turns: (() => void)[] = [];

const aborted = () => new DOMException("aborted", "AbortError");
const offline = () => typeof navigator !== "undefined" && navigator.onLine === false;

async function sendInParts(
  slug: string,
  file: File,
  report: (sent: number, state: UploadProgress["state"]) => void,
  signal?: AbortSignal,
): Promise<ServerFile> {
  const base = workspacePath(slug, "/files");
  let row: ServerFile | null = null;
  let netTries = 0;
  let serverTries = 0;
  for (;;) {
    if (signal?.aborted) throw aborted();
    const from: number = row?.received ?? 0;
    try {
      if (offline()) throw new NetworkError();
      const part = file.slice(from, from + PART_BYTES);
      const opts = {
        contentType: file.type,
        signal,
        onProgress: (n: number) => report(Math.min(file.size, from + n), "sending"),
      };
      report(from, "sending");
      row = row
        ? await api.send<ServerFile>("PATCH", `${base}/${row.id}?offset=${from}`, part, opts)
        : await api.send<ServerFile>(
            "POST",
            `${base}?name=${encodeURIComponent(file.name)}&size=${file.size}`,
            part,
            opts,
          );
      netTries = 0;
      serverTries = 0;
      if (row.state !== "uploading") return row;
    } catch (err) {
      if (calledOff(err, signal)) throw err;
      const lost = err instanceof NetworkError;
      const serverFault = err instanceof ApiError && err.status >= 500;
      const moved = err instanceof ApiError && err.status === 409 && row;
      if (!lost && !serverFault && !moved) throw err;
      if ((serverFault || moved) && ++serverTries >= SERVER_TRIES) throw err;
      if (lost || serverFault) {
        report(from, lost ? "waiting" : "sending");
        // Longer after each failure in a row; given up (it rejects) when the upload is.
        await whenReachable(lost ? netTries++ : serverTries - 1, signal);
      }
      // Ask how much arrived: the part may have landed although its answer did not.
      if (row) row = await whereItStands(base, row, signal);
      // The last part had landed; only its answer was lost.
      if (row && row.state !== "uploading") return row;
    }
  }
}

/** The file as the server has it now; the row as last known if the server cannot be asked; null if it is no longer there. */
async function whereItStands(base: string, row: ServerFile, signal?: AbortSignal): Promise<ServerFile | null> {
  try {
    return await api.get<ServerFile>(`${base}/${row.id}`, signal);
  } catch (err) {
    if (calledOff(err, signal)) throw err;
    // Gone on the server (cleaned up after a long wait): start the file again.
    if (err instanceof ApiError && err.status === 404) return null;
    if (err instanceof ApiError && err.status < 500) throw err;
    return row;
  }
}

/**
 * Sends one file to the workspace. Attach the returned file with
 * `attachment.add` or inside a comment or option. Resolves once the whole
 * file is on the server, however long the connection was away meanwhile.
 */
export async function uploadFile(file: File, opts: UploadOptions = {}): Promise<FileRow> {
  const slug = getState().slug;
  const id = newId();
  const set = (sent: number, state: UploadProgress["state"]) => {
    const cur = useTransfers.getState().items.find((it) => it.id === id);
    if (!cur || (cur.sent === sent && cur.state === state)) return;
    useTransfers.setState((s) => ({ items: s.items.map((it) => (it.id === id ? { ...it, sent, state } : it)) }));
    opts.onProgress?.({ sent, total: file.size, state });
  };
  useTransfers.setState((s) => ({
    items: [...s.items, { id, name: file.name, sent: 0, total: file.size, state: "queued" }],
  }));
  opts.onProgress?.({ sent: 0, total: file.size, state: "queued" });
  try {
    if (active >= AT_ONCE) {
      await new Promise<void>((resolve, reject) => {
        const turn = () => {
          opts.signal?.removeEventListener("abort", quit);
          resolve();
        };
        const quit = () => {
          turns.splice(turns.indexOf(turn), 1);
          reject(aborted());
        };
        turns.push(turn);
        opts.signal?.addEventListener("abort", quit);
      });
    } else {
      active++;
    }
    try {
      const row = await sendInParts(slug, file, set, opts.signal);
      return { ...row, url: localPath(row.url) as string, preview_url: localPath(row.preview_url) };
    } finally {
      // Hand the place to the next in line, or give it back.
      const next = turns.shift();
      if (next) next();
      else active--;
    }
  } finally {
    useTransfers.setState((s) => ({ items: s.items.filter((it) => it.id !== id) }));
  }
}

/** Uploads one file, saying so if it fails. Resolves with nothing when it did. */
export async function uploadOrToast(file: File, opts?: UploadOptions): Promise<FileRow | undefined> {
  try {
    return await uploadFile(file, opts);
  } catch (err) {
    toast.error(t("detail.files.failed", { name: file.name, reason: errorMessage(err) }));
    return undefined;
  }
}

/** True when a drag carries files (and not text or a link from the page). */
export const carriesFiles = (e: { dataTransfer: DataTransfer | null }) => !!e.dataTransfer?.types.includes("Files");

export const isImage = (f: Pick<FileRow, "content_type"> | undefined) => !!f?.content_type.startsWith("image/");
export const isVideo = (f: Pick<FileRow, "content_type"> | undefined) => !!f?.content_type.startsWith("video/");
export const isAudio = (f: Pick<FileRow, "content_type"> | undefined) => !!f?.content_type.startsWith("audio/");
export const isMedia = (f: Pick<FileRow, "content_type"> | undefined) => isImage(f) || isVideo(f);

/** How the viewer (ui/media.tsx) shows a file: Markdown rendered, other text as it is written. */
export type Shown = "image" | "video" | "audio" | "markdown" | "text";

const MARKDOWN_NAME = /\.(md|markdown)$/i;

// Text a person reads: notes, logs, data, configuration and the source code
// an agent hands over. Known by the name first, because the type a file
// arrives with says little for these: the CLI sends none, so the server
// guesses (text/plain, or whatever the system's table says for the
// extension, which for .ts is an MPEG video). A page and a drawing (.html,
// .svg) are on the list so that they are shown as their source: what they
// would draw or run never reaches the page.
const TEXT_NAME =
  /\.(txt|text|log|json|jsonl|ndjson|csv|tsv|ya?ml|toml|ini|cfg|conf|env|xml|html?|svg|go|mod|sum|ts|tsx|js|jsx|mjs|cjs|py|rb|rs|java|kt|swift|c|h|cc|cpp|hpp|cs|php|lua|sh|bash|zsh|fish|ps1|sql|graphql|proto|css|scss|less|diff|patch)$/i;

/** A type served as text, or as a text format: JSON, XML, YAML and the like ("application/atom+xml"). */
const TEXT_TYPE = /^(text\/|application\/(json|xml|ya?ml|toml|javascript|x-sh|sql)$|[^/]+\/[^/]+\+(json|xml|yaml)$)/;

/**
 * True for a PDF, which the browser shows itself in a tab of its own (the
 * Mac app in a window). The viewer cannot hold one: the server lets no page,
 * its own included, put what it serves in a frame.
 */
export const isPdf = (f: Pick<FileRow, "content_type">) => /^application\/pdf\b/i.test(f.content_type);

/** How the viewer shows this file, or null when it cannot and the file downloads. */
export function shownAs(f: Pick<FileRow, "name" | "content_type">): Shown | null {
  const type = (f.content_type.split(";")[0] ?? "").trim().toLowerCase();
  if (MARKDOWN_NAME.test(f.name)) return "markdown";
  if (TEXT_NAME.test(f.name) || type === "image/svg+xml") return "text";
  if (type === "text/markdown") return "markdown";
  if (isImage(f)) return "image";
  if (isVideo(f)) return "video";
  if (isAudio(f)) return "audio";
  return TEXT_TYPE.test(type) ? "text" : null;
}

export function fileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 ** 2) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / 1024 ** 2).toFixed(bytes < 10 * 1024 ** 2 ? 1 : 0)} MB`;
}

/**
 * Copies text, answering whether the browser allowed it. The text may still
 * be on its way (read from the server): Safari copies only inside the key
 * press or click that asked, so the copy is asked for at once, holding a
 * promise of the text, and called before anything is awaited. A browser
 * that cannot copy a promise gets the text once it is here.
 */
export async function copyText(text: string | Promise<string>): Promise<boolean> {
  try {
    if (typeof text === "string") await navigator.clipboard.writeText(text);
    else if (typeof ClipboardItem === "function" && navigator.clipboard.write)
      await navigator.clipboard.write([
        new ClipboardItem({ "text/plain": text.then((plain) => new Blob([plain], { type: "text/plain" })) }),
      ]);
    else await navigator.clipboard.writeText(await text);
    return true;
  } catch {
    return false;
  }
}

/** Copies text, or text on its way (see copyText), and says in a toast whether it worked. */
export async function copyAndSay(text: string | Promise<string>): Promise<void> {
  if (await copyText(text)) toast.info(t("common.copied"));
  else toast.error(t("common.copyFailed"));
}

// Uploads under way live in this module; reload instead of hot-swapping it in development.
if (import.meta.hot) import.meta.hot.accept(() => window.location.reload());
