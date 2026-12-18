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

import type { Clock } from "@/main/child-process";
import type { AgentsNow, AgentsStep } from "@/main/local-server";

export interface QuitAgentsParts {
  /** Asks the server on this computer (LocalServer.agents); null when there is none running, or no good answer in time. */
  agents: (step: AgentsStep) => Promise<AgentsNow | null>;
  /**
   * Asks the person whether to quit with `now` under way: true for Quit.
   * It must not hold up the event loop: the pause is renewed meanwhile.
   */
  ask: (now: AgentsNow) => Promise<boolean>;
  clock: Clock;
}

/** How often the pause is renewed while the question is open; it lapses after 60 s without. */
export const RENEW_MS = 10_000;

export class QuitAgents {
  /** The check under way: a second quit while the question is open gets its answer. */
  private check: Promise<boolean> | null = null;

  constructor(private parts: QuitAgentsParts) {}

  /** Whether the app may quit now, the agents paused and the person asked as above. Never throws. */
  mayQuit(): Promise<boolean> {
    this.check ??= this.decide()
      .catch(() => true)
      .finally(() => (this.check = null));
    return this.check;
  }

  private async decide(): Promise<boolean> {
    const { agents } = this.parts;
    let asked = await agents("pause");
    for (;;) {
      if (!asked || !underWay(asked)) return true;
      if (!(await this.askRenewing(asked))) {
        await agents("resume");
        return false;
      }
      const now = await this.readAgain();
      if (!now || (now.runsOpen <= asked.runsOpen && now.operationsOpen <= asked.operationsOpen)) return true;
      asked = now;
    }
  }

  /** Asks the person, renewing the pause every RENEW_MS until they answer. */
  private async askRenewing(now: AgentsNow): Promise<boolean> {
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
      return await ask(now);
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

/** The person's question, in the app's words: how many runs and operations are under way, and that quitting stops them. */
export function quitQuestion(now: AgentsNow): { message: string; detail: string } {
  const parts = [
    counted(now.runsOpen, "agent run", "agent runs"),
    counted(now.operationsOpen, "operation", "operations"),
  ].filter((part) => part !== "");
  const what = parts.join(" and ");
  const one = now.runsOpen + now.operationsOpen === 1;
  return {
    message: `Quit and stop ${what}?`,
    detail:
      `${what.charAt(0).toUpperCase()}${what.slice(1)} ${one ? "is" : "are"} under way in the server on this computer, ` +
      `which runs the agents only while Quadit is open. Quitting stops ${one ? "it" : "them"}. ` +
      "Nothing new starts while you decide.",
  };
}

function counted(n: number, one: string, many: string): string {
  if (n === 0) return "";
  return n === 1 ? `1 ${one}` : `${n} ${many}`;
}
