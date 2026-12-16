// The one way the app stops what it runs when it exits: the server on this
// computer (local-server.ts) and the agents' runner (runner.ts), each told
// to stop and not waited for. Quitting, the system shutting down, and a
// Windows session ending all come here, and it acts once: a session that
// ends may end the app with no quit at all.

/** Gives the function that runs each of `stops` the first time it is called, and nothing after. */
export function stopForExit(stops: (() => void)[]): () => void {
  let stopped = false;
  return () => {
    if (stopped) return;
    stopped = true;
    for (const stop of stops) stop();
  };
}
