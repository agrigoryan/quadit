import { describe, expect, it } from "vitest";
import { FakeClock } from "@/main/child-process.fake";
import type { AgentsNow, AgentsStep } from "@/main/local-server";
import { QuitAgents, quitQuestion, RENEW_MS } from "@/main/quit-agents";

/** How the server's agents stand: `runs` and `operations` under way, the quit pause until `until`. */
function stand(runs: number, operations: number, until: number | null = 60_000): AgentsNow {
  return { runsOpen: runs, operationsOpen: operations, quitPausedUntil: until };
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
  let answerNow: (quit: boolean) => void = () => {};
  const quit = new QuitAgents({
    agents: async (step) => {
      steps.push(step);
      const list = answers[step] ?? [null];
      return (list.length > 1 ? list.shift() : list[0]) ?? null;
    },
    ask: (now) => {
      asked.push(now);
      return new Promise((done) => (answerNow = done));
    },
    clock,
  });
  return { quit, clock, steps, asked, answer: (yes: boolean) => answerNow(yes) };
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

describe("quitQuestion", () => {
  it("says how many runs and operations are under way, and that quitting stops them", () => {
    expect(quitQuestion(stand(2, 1))).toEqual({
      message: "Quit and stop 2 agent runs and 1 operation?",
      detail:
        "2 agent runs and 1 operation are under way in the server on this computer, which runs the agents only " +
        "while Quadit is open. Quitting stops them. Nothing new starts while you decide.",
    });
    expect(quitQuestion(stand(1, 0))).toMatchObject({
      message: "Quit and stop 1 agent run?",
      detail: expect.stringMatching(/^1 agent run is under way .* Quitting stops it\./),
    });
    expect(quitQuestion(stand(0, 3)).message).toBe("Quit and stop 3 operations?");
  });
});
