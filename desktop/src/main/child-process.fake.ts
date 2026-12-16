// Stand-ins for the unit tests of what keeps a program running
// (local-server.test.ts, runner.test.ts): a started program that does
// what a test tells it, and time that moves only when a test says.

import { EventEmitter } from "node:events";
import type { Child, Clock } from "@/main/child-process";

export class FakeChild extends EventEmitter implements Child {
  /** How it was told to stop, in order: its input closed ("input closed"), or ended outright ("SIGKILL"). */
  told: string[] = [];
  /** What the app wrote to its standard input. */
  input: string[] = [];
  stdin = Object.assign(new EventEmitter(), {
    write: (data: string) => {
      this.input.push(data);
      return true;
    },
    end: () => {
      this.told.push("input closed");
      if (this.obeys) queueMicrotask(() => this.exit(0));
    },
  });
  /**
   * `obeys`: whether it exits when its input closes, as a quadit started
   * with --stop-on-stdin-close does. `dies`: whether it exits when killed
   * (one stuck in the system's kernel does not).
   */
  constructor(
    private obeys = true,
    private dies = true,
  ) {
    super();
  }
  kill(signal: "SIGKILL") {
    this.told.push(signal);
    if (this.dies) queueMicrotask(() => this.emit("exit", null, signal));
    return true;
  }
  /** Exits with `code`, as on its own. */
  exit(code: number) {
    this.emit("exit", code, null);
  }
}

/** Time that moves only when the test says. */
export class FakeClock implements Clock {
  private at = 0;
  private waiting: { until: number; done: () => void }[] = [];
  now() {
    return this.at;
  }
  sleep(ms: number) {
    return new Promise<void>((done) => this.waiting.push({ until: this.at + ms, done }));
  }
  /** Moves time on by `ms`, waking each sleeper due, and lets what they started run. */
  async advance(ms: number) {
    const end = this.at + ms;
    for (;;) {
      await settle();
      const next = this.waiting.filter((w) => w.until <= end).sort((a, b) => a.until - b.until)[0];
      if (!next) break;
      this.at = next.until;
      this.waiting = this.waiting.filter((w) => w !== next);
      next.done();
    }
    this.at = end;
    await settle();
  }
}

/** Lets promises and I/O callbacks run. */
export async function settle() {
  for (let i = 0; i < 10; i++) await new Promise((done) => setImmediate(done));
}
