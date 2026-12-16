// The PATH of the person's login shell, which the programs the app runs get
// (the server on this computer, local-server.ts; the agents' runner,
// runner.ts): an app opened from the Dock has a short one, without git,
// ffmpeg, Chrome or the agent programs. Windows has no login shell: its
// PATH is the one the registry gives a program started now
// (windows-environment.ts).

import { execFile } from "node:child_process";
import { systemPath } from "@/main/windows-environment";

const RUN_TIMEOUT_MS = 20_000;

/**
 * The PATH of the person's login shell: what a program started from a
 * terminal sees. Asked of an interactive login shell (where most people
 * set PATH). On Windows, the PATH the registry gives a program started
 * now: the app's own is the one it was started with, which a change since
 * does not reach.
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
