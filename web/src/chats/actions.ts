// What a person does to a chat: says who answers in it (chat.set_agent) and
// with what model and reasoning level (chat.set_model), and starts the
// agents' context afresh (chat.reset). Messages are sent as comments are
// (detail/comment-actions.ts).

import { send, sendOnce } from "@/data/mutate";
import type { AgentChosen } from "@/tasks/agent-choice";
import type { Chat } from "@/types/chats";

/**
 * Chooses who answers in a chat from now on, and what the replies work with
 * from the next one on, "" each for as the agent is set; shown at once.
 * Another agent starts with nothing chosen, as the server has it.
 */
export function chooseForChat(chat: Chat, { agentId, model, effort }: AgentChosen) {
  const replaced = !!chat.agent_id && agentId !== chat.agent_id;
  const has = { model: (!replaced && chat.model) || "", effort: (!replaced && chat.effort) || "" };
  if (agentId !== chat.agent_id)
    send({ type: "chat.set_agent", args: { id: chat.id, agent: agentId } }, (tx) =>
      tx.patch("chats", chat.id, { agent_id: agentId, ...has }),
    );
  if (model !== has.model || effort !== has.effort)
    send({ type: "chat.set_model", args: { id: chat.id, model, effort } }, (tx) =>
      tx.patch("chats", chat.id, { model, effort }),
    );
}

/**
 * Resets a chat's context: what was said before now is given to no agent.
 * Sent now or not at all: kept for later it would take away what was said
 * since. Rejects with the server's refusal (a reply is in progress).
 */
export const resetChat = (chat: Chat) => sendOnce({ type: "chat.reset", args: { id: chat.id } });
