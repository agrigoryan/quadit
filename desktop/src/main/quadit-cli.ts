// The quadit command on this computer, as the app asks it: the folder of its
// logins (stopped-mark.ts keeps its mark there), asked of the quadit the
// person's own commands run, found on the PATH of their login shell; and that
// PATH, which the server the app runs gets too (local-server.ts). Windows has
// no login shell: its PATH is the one the registry gives a program started
// now (windows-environment.ts). The app runs only `quadit login --path`, with
// none of its own QUADIT_ settings.

import { execFile } from "node:child_process";
import { accessSync, constants, statSync } from "node:fs";
import { join, posix, win32 } from "node:path";
import { withoutQuadit } from "@/main/child-env";
import { systemPath } from "@/main/windows-environment";

const RUN_TIMEOUT_MS = 20_000;

/**
 * The folder of the quadit logins, as `quadit login --path` says it: asked
 * of the quadit on `shellPath` (the login shell's PATH; on Windows
 * quadit.exe, the one program the app can start), else of `bundled`, the
 * app's own copy; null with neither. Rejects when the quadit asked fails.
 */
export async function loginsFolder(
  bundled: string | null,
  shellPath: string,
  platform: NodeJS.Platform,
): Promise<string | null> {
  const paths = platform === "win32" ? win32 : posix;
  const path = shellPath.split(paths.delimiter).filter((dir) => paths.isAbsolute(dir));
  const binary = findCommand(platform === "win32" ? "quadit.exe" : "quadit", path, platform) ?? bundled;
  if (!binary) return null;
  const config = await new Promise<string>((resolve, reject) => {
    // The default login's place: without QUADIT_CONFIG, which would name another.
    execFile(
      binary,
      ["login", "--path"],
      { env: withoutQuadit(process.env), timeout: RUN_TIMEOUT_MS, windowsHide: true },
      (err, stdout, stderr) => {
        if (err) reject(new Error(`quadit login: ${(stderr || stdout || err.message).trim()}`));
        else resolve(stdout.trim());
      },
    );
  });
  return paths.dirname(config);
}

/**
 * The file `name` (quadit, or quadit.exe on Windows) in the first folder of
 * `path` that has it; elsewhere than Windows, only one its owner may run.
 * Null without one.
 */
function findCommand(name: string, path: string[], platform: NodeJS.Platform): string | null {
  for (const dir of path) {
    const candidate = join(dir, name);
    try {
      if (!statSync(candidate).isFile()) continue;
      if (platform !== "win32") accessSync(candidate, constants.X_OK);
      return candidate;
    } catch {
      // Not here.
    }
  }
  return null;
}

/**
 * The PATH of the person's login shell: what a program started from a
 * terminal sees. An app started from the Dock has a much shorter one. Asked
 * of an interactive login shell (where most people set PATH). On Windows,
 * the PATH the registry gives a program started now: the app's own is the
 * one it was started with, which a change since does not reach.
 */
export function loginShellPath(): Promise<string> {
  if (process.platform === "win32") return systemPath();
  const shell = process.env.SHELL || "/bin/sh";
  return new Promise((resolve) => {
    execFile(shell, ["-ilc", "env"], { timeout: RUN_TIMEOUT_MS }, (err, stdout) => {
      const line = stdout.split("\n").find((l) => l.startsWith("PATH="));
      resolve(!err && line ? line.slice("PATH=".length) : (process.env.PATH ?? ""));
    });
  });
}
