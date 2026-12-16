// The PATH Windows gives a program started now, as it keeps it in the
// registry: the machine's variables and the person's own. A program's own
// environment is the one it was started with, which a change since does not
// reach, so the app reads the registry for "the PATH a terminal opened now
// gets" (the login shell's PATH elsewhere). The registry is reached through
// Windows PowerShell (powershell.ts): no program the app carries, and a
// folder with any letters in its name comes through as it is.

import { execFile } from "node:child_process";
import { powershell, textOut, writeOut } from "@/main/powershell";

const RUN_TIMEOUT_MS = 20_000;

/**
 * The PATH a program started now gets: the machine's, then the person's,
 * each expanded, as Windows puts them together. The app's own when
 * PowerShell cannot say.
 */
export function systemPath(): Promise<string> {
  const { program, args } =
    powershell(`$parts = @([Environment]::GetEnvironmentVariable('Path', 'Machine'), [Environment]::GetEnvironmentVariable('Path', 'User')) | Where-Object { $_ }
${writeOut("$parts -join ';'")}`);
  return new Promise((resolve) => {
    execFile(program, args, { timeout: RUN_TIMEOUT_MS, windowsHide: true }, (err, stdout) => {
      resolve(err ? (process.env.Path ?? process.env.PATH ?? "") : textOut(stdout));
    });
  });
}
