// The environment of a program the app starts (its server: local-server.ts;
// the agents' runner: runner-cli.ts): none of the app's QUADIT_ settings,
// and the login shell's PATH, each as the system names its variables.

import { isAbsolute } from "node:path";

/**
 * `env` without any QUADIT_ setting: the person's own servers' address and
 * token never reach what the app runs. On Windows, which matches the names
 * of variables in any case, in any case; elsewhere a name is its case.
 */
export function withoutQuadit(env: NodeJS.ProcessEnv, platform: NodeJS.Platform = process.platform): NodeJS.ProcessEnv {
  const named = platform === "win32" ? (key: string) => key.toUpperCase() : (key: string) => key;
  return Object.fromEntries(Object.entries(env).filter(([key]) => !named(key).startsWith("QUADIT_")));
}

/**
 * `env` with `path` as its PATH. On Windows, which matches the names of
 * variables in any case and keeps this one as "Path", every spelling of it
 * goes first, or the program would be given two and see either; elsewhere
 * Path is another variable, and stays.
 */
export function withPath(
  env: NodeJS.ProcessEnv,
  path: string,
  platform: NodeJS.Platform = process.platform,
): NodeJS.ProcessEnv {
  const kept =
    platform === "win32" ? Object.entries(env).filter(([key]) => key.toUpperCase() !== "PATH") : Object.entries(env);
  return { ...Object.fromEntries(kept), PATH: path };
}

/**
 * The quadit a run from source uses (QUADIT_DESKTOP_QUADIT, `named`): only
 * an absolute path, never a bare name the PATH would resolve to whatever
 * program is first there; null otherwise.
 */
export function developmentQuadit(named: string | undefined): string | null {
  return named && isAbsolute(named) ? named : null;
}
