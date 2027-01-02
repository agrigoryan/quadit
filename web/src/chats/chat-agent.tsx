// Who answers in a chat, and with what provider, model and reasoning level:
// chosen in its message box, the agent in the project's settings too. What is picked
// counts from now on, for everyone in the chat.

import { setChatAgent, setChatModel } from "@/chats/actions";
import { useCan } from "@/data/access";
import { choiceOf } from "@/data/agent-models";
import { t } from "@/lib/i18n";
import { AgentChoice, AgentPicker } from "@/tasks/agent-choice";
import { useAgentsFor } from "@/tasks/prompt-task";
import type { Chat } from "@/types/chats";
import type { Member } from "@/types/core";

/**
 * The agent a message sent now would be for: the one chosen, while it can
 * answer, else, while none is, the only one there is to choose. Undefined
 * when a person has to choose first.
 */
export function useAnsweringAgent(chat: Chat): Member | undefined {
  const agents = useAgentsFor(chat.project_id);
  if (chat.agent_id) return agents.find((a) => a.user_id === chat.agent_id);
  return agents.length === 1 ? agents[0] : undefined;
}

/** What both pickers of a chat's agent are given. */
function useChoice(chat: Chat) {
  return {
    agents: useAgentsFor(chat.project_id),
    agent: useAnsweringAgent(chat),
    label: t("chats.agent"),
  };
}

/** The agent that answers, by name; to pick another for one who may. */
export function ChatAgentPicker({ chat }: { chat: Chat }) {
  const readOnly = !useCan().keepChat(chat);
  return <AgentPicker {...useChoice(chat)} readOnly={readOnly} onPick={(agentId) => setChatAgent(chat, agentId)} />;
}

interface Props {
  chat: Chat;
  /** The list of agents is open. */
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** After an agent was picked. */
  onPicked: (agentId: string) => void;
}

/** The agent that answers and, beside it, what its replies work with. */
export function ChatAgentChoice({ chat, open, onOpenChange, onPicked }: Props) {
  const choice = useChoice(chat);
  return (
    <AgentChoice
      {...choice}
      choice={choiceOf(chat)}
      open={open}
      onOpenChange={onOpenChange}
      onPick={({ agentId, ...works }) => {
        // The one shown may be the only one there is, not chosen yet.
        setChatAgent(chat, agentId);
        if (agentId === choice.agent?.user_id) setChatModel(chat, works);
        else onPicked(agentId);
      }}
    />
  );
}
