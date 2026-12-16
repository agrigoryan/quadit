// What the app needs of a program it starts and keeps running (the server
// on this computer, local-server.ts; the agents' runner, runner.ts), and of
// the time while it waits for one: both stood in for by the unit tests.

/** A started program (Node's ChildProcess has what is needed of it). */
export interface Child {
  /** Its standard input; null only when it was not started with a pipe there. Ended, it tells the program to stop. */
  stdin: {
    write(data: string): boolean;
    end(): unknown;
    on(event: "error", listener: (err: Error) => void): unknown;
  } | null;
  /** Ends it outright. */
  kill(signal: "SIGKILL"): boolean;
  /** "exit" when it ended; "error" when it could not be run at all. */
  once(event: "exit", listener: (code: number | null, signal: NodeJS.Signals | null) => void): this;
  once(event: "error", listener: (err: Error) => void): this;
}

/** Starts a program, its output to a file the app opened (Node's child_process.spawn). */
export type Spawn = (
  binary: string,
  args: string[],
  // No console window: the app is a window program, and the program would get one of its own.
  options: { env: NodeJS.ProcessEnv; stdio: ["pipe", number, number]; windowsHide: true },
) => Child;

/** The time, and waiting for it to pass. */
export interface Clock {
  now(): number;
  sleep(ms: number): Promise<void>;
}

/** The system's time. */
export const systemClock: Clock = {
  now: () => Date.now(),
  sleep: (ms) => new Promise((done) => setTimeout(done, ms)),
};
