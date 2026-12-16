// What starting the app again asks of the copy that runs (it holds the
// single-instance lock: the second start's arguments come to it, main.ts),
// and which windows the person gets when they open an app that shows none
// (it was started at login: login-item.ts).

import { deepLinkInArgs } from "@/main/deep-link";

/**
 * What a second start, with the arguments `argv`, asks of the app running:
 * a link to follow; or, from the person, a window when none is on screen
 * (`windowShown`).
 */
export function secondStart(
  argv: readonly string[],
  { windowShown }: { windowShown: boolean },
): { kind: "link"; link: string } | { kind: "list" } | { kind: "nothing" } {
  const link = deepLinkInArgs(argv);
  if (link) return { kind: "link", link };
  return windowShown ? { kind: "nothing" } : { kind: "list" };
}

/**
 * The servers whose windows the person gets when they open the app and no
 * window is on screen (it was started at login): those that were open when
 * it last had windows, else the only server there is. None: the list of
 * servers is shown.
 */
export function windowsToReopen(servers: readonly { id: string; open: boolean }[]): string[] {
  const open = servers.filter((server) => server.open);
  if (open.length > 0) return open.map((server) => server.id);
  const [only, ...others] = servers;
  return only && others.length === 0 ? [only.id] : [];
}
