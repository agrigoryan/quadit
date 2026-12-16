// The log of a program the app runs (the server on this computer,
// local-server.ts; the agents' runner, runner.ts): its output, appended to
// one file in the app's data folder. The log is started anew at a start
// when it has grown past a few megabytes, keeping the one before it beside
// as FILE.1. When the program fails, its last lines say why.

import {
  appendFileSync,
  chmodSync,
  closeSync,
  fchmodSync,
  mkdirSync,
  openSync,
  readSync,
  renameSync,
  statSync,
  writeSync,
} from "node:fs";
import { dirname } from "node:path";

const LOG_LIMIT_BYTES = 5 * 1024 * 1024;
const LOG_LINES = 20;

/** Opens `file` for a program to append to, starting a new one when it has grown large; the caller closes it once the program has it. */
export function openLog(file: string): number {
  mkdirSync(dirname(file), { recursive: true });
  const size = sizeOf(file);
  if (size !== null && size > LOG_LIMIT_BYTES) renameSync(file, `${file}.1`);
  const fd = openSync(file, "a", 0o600);
  // The mode above is for a new file; one made earlier, or by an older version, is made the owner's alone too.
  fchmodSync(fd, 0o600);
  writeSync(fd, `Started by the Quadit app at ${new Date().toISOString()}\n`);
  return fd;
}

/** Appends a line of the app's own to `file` (what went wrong, in its words); nothing when it cannot be written. */
export function appendLogLine(file: string, line: string) {
  try {
    mkdirSync(dirname(file), { recursive: true });
    appendFileSync(file, `${new Date().toISOString()} ${line}\n`, { mode: 0o600 });
    chmodSync(file, 0o600);
  } catch {
    // The log is for looking at; the app goes on without it.
  }
}

/** The last lines of `file` that say something; none when it cannot be read. */
export function lastLogLines(file: string): string[] {
  const size = sizeOf(file);
  if (!size) return [];
  const length = Math.min(size, 16 * 1024);
  const buffer = Buffer.alloc(length);
  try {
    const fd = openSync(file, "r");
    try {
      readSync(fd, buffer, 0, length, size - length);
    } finally {
      closeSync(fd);
    }
  } catch {
    return [];
  }
  return buffer
    .toString("utf8")
    .split("\n")
    .filter((line) => line.trim())
    .slice(-LOG_LINES);
}

function sizeOf(file: string): number | null {
  try {
    return statSync(file).size;
  } catch {
    return null;
  }
}
