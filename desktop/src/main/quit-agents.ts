// Quitting with agents at work (runners design, 3.1 "Quit from the
// desktop"). The server on this computer runs the agents, and stops when the
// app quits: the runs and operations under way stop with it. So the app
// first pauses them (the quit pause: nothing new starts), and then, only
// when something is under way, asks the person. While the question is
// open, the pause is kept: it lapses on its own after 60 s, and each read
// of the server renews it, every 10 s. At Quit the counts and the pause are
// read again together; more under way than the person agreed to stop (the
// pause lapsed meanwhile) is asked about again, and anything else quits.
// Cancel lifts the pause. With no server here, or one that does not answer
// in time, the app quits as before, without asking.
//
// Stopping, restarting or removing the server on this computer (the server
// list, the menu) stops its runs and operations as well: it goes the same
// way, the question saying Stop, Restart or Remove instead of Quit.

import type { Clock } from "@/main/child-process";
import type { AgentsNow, AgentsStep } from "@/main/local-server";

/** What stops the server's agents: the app quitting, or the person stopping, restarting or removing the server on this computer. */
export type AgentsEnd = "quit" | "stop" | "restart" | "remove";

/** What the person does to the server on this computer that stops its agents. */
export type LocalEnd = Exclude<AgentsEnd, "quit">;

export interface QuitAgentsParts {
  /** Asks the server on this computer (LocalServer.agents); null when there is none running, or no good answer in time. */
  agents: (step: AgentsStep) => Promise<AgentsNow | null>;
  /**
   * Asks the person whether to go on with `end` (quit, stop, restart or remove),
   * with `now` under way: true to go on (agentsQuestion has the words). It
   * must not hold up the event loop: the pause is renewed meanwhile.
   */
  ask: (now: AgentsNow, end: AgentsEnd) => Promise<boolean>;
  clock: Clock;
}

/** How often the pause is renewed while the question is open; it lapses after 60 s without. */
export const RENEW_MS = 10_000;

export class QuitAgents {
  /** The checks under way, one for each end: a second quit (stop, restart) while its question is open gets its answer. */
  private checks = new Map<AgentsEnd, Promise<boolean>>();

  constructor(private parts: QuitAgentsParts) {}

  /** Whether the app may quit now, the agents paused and the person asked as above. Never throws. */
  mayQuit(): Promise<boolean> {
    return this.mayEnd("quit");
  }

  /** Whether the server on this computer may be stopped, restarted or removed now, as mayQuit. Never throws. */
  mayStop(control: LocalEnd): Promise<boolean> {
    return this.mayEnd(control);
  }

  private mayEnd(end: AgentsEnd): Promise<boolean> {
    let check = this.checks.get(end);
    if (!check) {
      check = this.decide(end)
        .catch(() => true)
        .finally(() => this.checks.delete(end));
      this.checks.set(end, check);
    }
    return check;
  }

  private async decide(end: AgentsEnd): Promise<boolean> {
    const { agents } = this.parts;
    let asked = await agents("pause");
    for (;;) {
      if (!asked || !underWay(asked)) return true;
      if (!(await this.askRenewing(asked, end))) {
        await agents("resume");
        return false;
      }
      const now = await this.readAgain();
      if (!now || (now.runsOpen <= asked.runsOpen && now.operationsOpen <= asked.operationsOpen)) return true;
      asked = now;
    }
  }

  /** Asks the person, renewing the pause every RENEW_MS until they answer. */
  private async askRenewing(now: AgentsNow, end: AgentsEnd): Promise<boolean> {
    const { agents, ask, clock } = this.parts;
    let open = true;
    void (async () => {
      for (;;) {
        await clock.sleep(RENEW_MS);
        if (!open) return;
        void agents("read");
      }
    })();
    try {
      return await ask(now, end);
    } catch {
      return false;
    } finally {
      open = false;
    }
  }

  /** The counts with the pause, read together: a pause found lapsed is set again, and that answer is the one. */
  private async readAgain(): Promise<AgentsNow | null> {
    const { agents, clock } = this.parts;
    const now = await agents("read");
    if (!now || (now.quitPausedUntil !== null && now.quitPausedUntil > clock.now())) return now;
    return agents("pause");
  }
}

/** Whether any agent run or operation is under way. */
function underWay(now: AgentsNow): boolean {
  return now.runsOpen + now.operationsOpen > 0;
}

/** What the question says for each end: its verb, its button, what doing it stops, and when the agents go on ("" for never). */
const ENDS: Record<
  AgentsEnd,
  { message: (what: string) => string; button: string; stops: string; reason: string; again: string }
> = {
  quit: {
    message: (what) => `Quit and stop ${what}?`,
    button: "Quit",
    stops: "Quitting stops",
    reason: "Agents work only while Quadit is open. ",
    again: "when you open Quadit again",
  },
  stop: {
    message: (what) => `Stop the server and ${what}?`,
    button: "Stop",
    stops: "Stopping the server stops",
    reason: "",
    again: "when the server runs again",
  },
  restart: {
    message: (what) => `Restart the server and stop ${what}?`,
    button: "Restart",
    stops: "Restarting the server stops",
    reason: "",
    again: "once the server has restarted",
  },
  remove: {
    message: (what) => `Remove the server on this computer and stop ${what}?`,
    button: "Remove",
    stops: "Removing the server stops",
    reason: "",
    again: "",
  },
};

/**
 * The person's question, in the app's words: how many agents, and merges or
 * removals of a branch, quitting (stopping, restarting the server) stops;
 * what becomes of the agents' work; and the button that goes on.
 */
export function agentsQuestion(now: AgentsNow, end: AgentsEnd): { message: string; detail: string; button: string } {
  const words = ENDS[end];
  const parts = [
    counted(now.runsOpen, "agent", "agents"),
    counted(now.operationsOpen, "merge or removal", "merges or removals"),
  ].filter((part) => part !== "");
  const what = parts.join(" and ");
  const them = now.runsOpen + now.operationsOpen === 1 ? "it" : "them";
  return {
    message: words.message(what),
    detail: `${words.reason}${words.stops} ${them}. ${afterwards(now, words.again)}Nothing new starts while you decide.`,
    button: words.button,
  };
}

/**
 * What becomes of the agents' work `again`: it goes on by itself, waits for
 * the person, or some of each. "" when that is not known, never comes, or
 * nothing is left of it (each was asked to stop).
 */
function afterwards(now: AgentsNow, again: string): string {
  if (!now.afterStop || !again) return "";
  const { goOn, wait } = now.afterStop;
  if (goOn > 0 && wait > 0)
    return `${counted(goOn, "agent", "agents")} will continue ${again}, and ${wait} will wait for you. `;
  // Beside what does not go on (a merge, an agent that was asked to stop), they are counted.
  const alone = now.operationsOpen === 0 && now.runsOpen === goOn + wait;
  if (goOn > 0)
    return `${alone ? (goOn === 1 ? "It" : "They") : counted(goOn, "agent", "agents")} will continue ${again}. `;
  if (wait > 0)
    return `You can continue ${alone ? (wait === 1 ? "it" : "them") : counted(wait, "agent", "agents")} ${again}. `;
  return "";
}

function counted(n: number, one: string, many: string): string {
  if (n === 0) return "";
  return n === 1 ? `1 ${one}` : `${n} ${many}`;
}
