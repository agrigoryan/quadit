import { describe, expect, it } from "vitest";
import { FakeClock } from "@/main/child-process.fake";
import type { AgentsNow, AgentsStep } from "@/main/local-server";
import { type AgentsEnd, agentsQuestion, QuitAgents, RENEW_MS } from "@/main/quit-agents";

/** How the server's agents stand: `runs` and `operations` under way, the quit pause until `until`, `wait` of the runs waiting for a person after a stop, `goOn` going on. */
function stand(
  runs: number,
  operations: number,
  until: number | null = 60_000,
  wait: number | null = null,
  goOn = runs - (wait ?? 0),
): AgentsNow {
  const afterStop = wait === null ? null : { goOn, wait };
  return { runsOpen: runs, afterStop, operationsOpen: operations, quitPausedUntil: until };
}

/**
 * A quit check whose server answers each step with the next of `answers`
 * for it (the last one again once they run out; null: no answer), and
 * whose person answers with `answer`, when the test says (`answer()`).
 */
function setUp(answers: Partial<Record<AgentsStep, (AgentsNow | null)[]>>) {
  const clock = new FakeClock();
  const steps: AgentsStep[] = [];
  const asked: AgentsNow[] = [];
  const ends: AgentsEnd[] = [];
  let answerNow: (quit: boolean) => void = () => {};
  const quit = new QuitAgents({
    agents: async (step) => {
      steps.push(step);
      const list = answers[step] ?? [null];
      return (list.length > 1 ? list.shift() : list[0]) ?? null;
    },
    ask: (now, end) => {
      asked.push(now);
      ends.push(end);
      return new Promise((done) => (answerNow = done));
    },
    clock,
  });
  return { quit, clock, steps, asked, ends, answer: (yes: boolean) => answerNow(yes) };
}

describe("QuitAgents", () => {
  it("quits without asking when nothing is under way, the agents paused first", async () => {
    const { quit, steps, asked } = setUp({ pause: [stand(0, 0)] });
    expect(await quit.mayQuit()).toBe(true);
    expect(steps).toEqual(["pause"]);
    expect(asked).toEqual([]);
  });

  it("quits as before, without asking, when there is no server here or it does not answer", async () => {
    const { quit, steps, asked } = setUp({ pause: [null] });
    expect(await quit.mayQuit()).toBe(true);
    expect(steps).toEqual(["pause"]);
    expect(asked).toEqual([]);
  });

  it("asks when runs or operations are under way, renewing the pause every 10 s while the question is open", async () => {
    const { quit, clock, steps, asked, answer } = setUp({ pause: [stand(2, 1)], read: [stand(2, 1, 90_000)] });
    const going = quit.mayQuit();
    await clock.advance(0);
    expect(asked).toEqual([stand(2, 1)]);
    expect(steps).toEqual(["pause"]);
    await clock.advance(RENEW_MS - 1);
    expect(steps).toEqual(["pause"]);
    await clock.advance(1);
    expect(steps).toEqual(["pause", "read"]);
    await clock.advance(2 * RENEW_MS);
    expect(steps).toEqual(["pause", "read", "read", "read"]);
    answer(true);
    // At Quit, the counts and the pause are read again: the pause still holds, no more is under way.
    expect(await going).toBe(true);
    expect(steps).toEqual(["pause", "read", "read", "read", "read"]);
    // The question answered, the renewals stop.
    await clock.advance(5 * RENEW_MS);
    expect(steps).toHaveLength(5);
  });

  it("resumes the agents when the person cancels, and asks again at the next quit", async () => {
    const { quit, clock, steps, asked, answer } = setUp({ pause: [stand(1, 0)], resume: [stand(1, 0, null)] });
    const going = quit.mayQuit();
    await clock.advance(0);
    answer(false);
    expect(await going).toBe(false);
    expect(steps).toEqual(["pause", "resume"]);
    await clock.advance(RENEW_MS);
    expect(steps).toEqual(["pause", "resume"]);

    const again = quit.mayQuit();
    await clock.advance(0);
    expect(asked).toHaveLength(2);
    answer(false);
    expect(await again).toBe(false);
  });

  it("gives a second quit while the question is open the same answer, asking once", async () => {
    const { quit, clock, asked, answer } = setUp({ pause: [stand(1, 0)], read: [stand(1, 0)] });
    const first = quit.mayQuit();
    await clock.advance(0);
    const second = quit.mayQuit();
    answer(true);
    expect(await first).toBe(true);
    expect(await second).toBe(true);
    expect(asked).toHaveLength(1);
  });

  it("at Quit, quits with fewer under way, and when the server no longer answers", async () => {
    const fewer = setUp({ pause: [stand(3, 0)], read: [stand(1, 0)] });
    const going = fewer.quit.mayQuit();
    await fewer.clock.advance(0);
    fewer.answer(true);
    expect(await going).toBe(true);
    expect(fewer.asked).toHaveLength(1);

    const gone = setUp({ pause: [stand(3, 0)], read: [null] });
    const quitting = gone.quit.mayQuit();
    await gone.clock.advance(0);
    gone.answer(true);
    expect(await quitting).toBe(true);
    expect(gone.steps).toEqual(["pause", "read"]);
  });

  it("at Quit, sets the pause again when it lapsed, and asks again when more is under way than the person agreed to stop", async () => {
    const { quit, clock, steps, asked, answer } = setUp({
      pause: [stand(1, 0), stand(2, 1)],
      // The pause lapsed (its time passed): the read at Quit says so.
      read: [stand(1, 0, 0)],
    });
    const going = quit.mayQuit();
    await clock.advance(0);
    answer(true);
    await clock.advance(0);
    expect(steps).toEqual(["pause", "read", "pause"]);
    expect(asked).toEqual([stand(1, 0), stand(2, 1)]);
    answer(true);
    expect(await going).toBe(true);
  });

  it("quits when the server's answers fail outright", async () => {
    const quit = new QuitAgents({
      agents: () => Promise.reject(new Error("gone")),
      ask: () => Promise.resolve(false),
      clock: new FakeClock(),
    });
    expect(await quit.mayQuit()).toBe(true);
  });
});

describe("QuitAgents.mayStop", () => {
  it("stops or restarts without asking when nothing is under way, the agents paused first, and as before when the server does not answer", async () => {
    const idle = setUp({ pause: [stand(0, 0)] });
    expect(await idle.quit.mayStop("stop")).toBe(true);
    expect(await idle.quit.mayStop("restart")).toBe(true);
    expect(idle.steps).toEqual(["pause", "pause"]);
    expect(idle.asked).toEqual([]);

    const silent = setUp({ pause: [null] });
    expect(await silent.quit.mayStop("restart")).toBe(true);
    expect(silent.asked).toEqual([]);
  });

  it("asks about stopping or restarting while runs or operations are under way, renewing the pause meanwhile", async () => {
    const { quit, clock, steps, ends, answer } = setUp({ pause: [stand(1, 2)], read: [stand(1, 2, 90_000)] });
    const going = quit.mayStop("restart");
    await clock.advance(RENEW_MS);
    expect(ends).toEqual(["restart"]);
    expect(steps).toEqual(["pause", "read"]);
    answer(true);
    expect(await going).toBe(true);
  });

  it("resumes the agents when the person cancels, and does nothing more", async () => {
    const { quit, clock, steps, ends, answer } = setUp({ pause: [stand(1, 0)], resume: [stand(1, 0, null)] });
    const going = quit.mayStop("stop");
    await clock.advance(0);
    expect(ends).toEqual(["stop"]);
    answer(false);
    expect(await going).toBe(false);
    expect(steps).toEqual(["pause", "resume"]);
  });

  it("keeps a stop's question apart from a quit's: each is asked, and answered, on its own", async () => {
    const { quit, clock, ends } = setUp({ pause: [stand(1, 0)], read: [stand(1, 0)] });
    const first = quit.mayStop("stop");
    await clock.advance(0);
    const again = quit.mayStop("stop");
    void quit.mayQuit();
    await clock.advance(0);
    expect(ends).toEqual(["stop", "quit"]);
    expect(again).toBe(first);
  });

  it("goes on when the server's answers fail outright", async () => {
    const quit = new QuitAgents({
      agents: () => Promise.reject(new Error("gone")),
      ask: () => Promise.resolve(false),
      clock: new FakeClock(),
    });
    expect(await quit.mayStop("stop")).toBe(true);
  });
});

describe("agentsQuestion", () => {
  it("says how many agents, and merges or removals, quitting stops", () => {
    expect(agentsQuestion(stand(2, 1), "quit")).toEqual({
      message: "Quit and stop 2 agents and 1 merge or removal?",
      detail: "Agents work only while Quadit is open. Quitting stops them. Nothing new starts while you decide.",
      button: "Quit",
    });
    expect(agentsQuestion(stand(1, 0), "quit")).toMatchObject({
      message: "Quit and stop 1 agent?",
      detail: expect.stringContaining("Quitting stops it."),
    });
    expect(agentsQuestion(stand(0, 3), "quit").message).toBe("Quit and stop 3 merges or removals?");
  });

  it("says what becomes of the agents' work", () => {
    const says = (runs: number, wait: number | null, operations = 0, end: AgentsEnd = "quit") =>
      agentsQuestion(stand(runs, operations, null, wait), end).detail;
    expect(says(2, 0)).toBe(
      "Agents work only while Quadit is open. Quitting stops them. They will continue when you open Quadit again. Nothing new starts while you decide.",
    );
    expect(says(1, 0)).toContain("stops it. It will continue when you open Quadit again.");
    expect(says(2, 2)).toContain("You can continue them when you open Quadit again.");
    expect(says(1, 1)).toContain("You can continue it when you open Quadit again.");
    expect(says(3, 1)).toContain("2 agents will continue when you open Quadit again, and 1 will wait for you.");
    // A merge does not go on, nor what was asked to stop: those that do are counted.
    expect(agentsQuestion(stand(2, 0, null, 0, 1), "quit").detail).toContain("1 agent will continue when");
    expect(agentsQuestion(stand(1, 0, null, 0, 0), "quit").detail).not.toMatch(/continue/);
    expect(says(2, 0, 1)).toContain("2 agents will continue when you open Quadit again.");
    expect(says(1, 1, 1)).toContain("You can continue 1 agent when you open Quadit again.");
    expect(says(2, 0, 0, "stop")).toContain("They will continue when the server runs again.");
    expect(says(2, 0, 0, "restart")).toContain("They will continue once the server has restarted.");
    for (const quiet of [says(0, 0, 1), says(2, null), says(2, 0, 0, "remove")]) expect(quiet).not.toMatch(/continue/);
  });

  it("says Stop, Restart or Remove instead of Quit for the server on this computer", () => {
    expect(agentsQuestion(stand(2, 1), "stop")).toEqual({
      message: "Stop the server and 2 agents and 1 merge or removal?",
      detail: "Stopping the server stops them. Nothing new starts while you decide.",
      button: "Stop",
    });
    expect(agentsQuestion(stand(0, 1), "restart")).toEqual({
      message: "Restart the server and stop 1 merge or removal?",
      detail: "Restarting the server stops it. Nothing new starts while you decide.",
      button: "Restart",
    });
    expect(agentsQuestion(stand(1, 0), "remove")).toEqual({
      message: "Remove the server on this computer and stop 1 agent?",
      detail: "Removing the server stops it. Nothing new starts while you decide.",
      button: "Remove",
    });
  });
});
