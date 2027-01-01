// What a person does to a chat: says who answers in it (chat.set_agent) and
// with what model and reasoning level (chat.set_model), and starts the
// agents' context afresh (chat.reset). Messages are sent as comments are
// (detail/comment-actions.ts).

import type { ModelChoice } from "@/data/agent-models";
import { send, sendOnce } from "@/data/mutate";
import type { Chat } from "@/types/chats";

/**
 * Makes an agent the one that answers in a chat from now on; shown at once.
 * In another's place it starts with no model chosen, as the server has it.
 */
export function setChatAgent(chat: Chat, agentId: string) {
  if (agentId === chat.agent_id) return;
  const fresh = chat.agent_id ? { model: "", effort: "" } : {};
  send({ type: "chat.set_agent", args: { id: chat.id, agent: agentId } }, (tx) =>
    tx.patch("chats", chat.id, { agent_id: agentId, ...fresh }),
  );
}

/** Sets what the replies of the chat's agent work with from the next one on, "" each for as the agent is set; shown at once. */
export function setChatModel(chat: Chat, { model, effort }: ModelChoice) {
  if (model === (chat.model ?? "") && effort === (chat.effort ?? "")) return;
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
