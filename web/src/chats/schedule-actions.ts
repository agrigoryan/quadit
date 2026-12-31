// What a person does to a schedule (internal/engine/ch_schedules.go).

import type { ModelChoice } from "@/data/agent-models";
import { mutate, send, sendOnce } from "@/data/mutate";
import type { Chat, Schedule, Timing } from "@/types/chats";

/**
 * Makes a schedule in a chat. `agentId` is the agent to answer from now on
 * where none is chosen yet, as a first message chooses it. Rejects with the
 * server's refusal, for the form to show.
 */
export const addSchedule = (chat: Chat, body: string, timing: Timing, choice: ModelChoice, agentId?: string) =>
  mutate(
    [
      ...(!chat.agent_id && agentId
        ? [{ type: "chat.set_agent" as const, args: { id: chat.id, agent: agentId } }]
        : []),
      { type: "schedule.create" as const, args: { chat: chat.id, body, timing, ...choice } },
    ],
    undefined,
    { quiet: true },
  );

/** Changes what a schedule says, when, or what it is answered with. Rejects with the server's refusal. */
export const editSchedule = (schedule: Schedule, body: string, timing: Timing, choice: Partial<ModelChoice>) =>
  mutate({ type: "schedule.update", args: { id: schedule.id, body, timing, ...choice } }, undefined, { quiet: true });

export const pauseSchedule = (schedule: Schedule, paused: boolean) =>
  send({ type: "schedule.update", args: { id: schedule.id, paused } });

export const deleteSchedule = (schedule: Schedule) =>
  send({ type: "schedule.delete", args: { id: schedule.id } }, (tx) =>
    tx.patch("schedules", schedule.id, { deleted_at: Date.now() }),
  );

/** Posts a schedule's message now. Sent now or not at all: later it would be a surprise. */
export const runSchedule = (schedule: Schedule) => sendOnce({ type: "schedule.run", args: { id: schedule.id } });
