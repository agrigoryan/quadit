// Who answers in a chat, shown and changed in one place: the picker its
// header, its message box and the project's settings show. Picking an agent
// makes it the one that answers from now on, for everyone in the chat.

import { ChevronDown } from "lucide-react";
import { setChatAgent } from "@/chats/actions";
import { useCan } from "@/data/access";
import { programName } from "@/insights/agents/run-words";
import { t } from "@/lib/i18n";
import { useAgentsFor } from "@/tasks/prompt-task";
import type { Chat } from "@/types/chats";
import type { Member } from "@/types/core";
import { Avatar } from "@/ui/avatar";
import { Picker } from "@/ui/picker";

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

/** `among`: the agents there are to choose from. Two that share a name are told apart by the program each runs. */
function Shown({ agent, among }: { agent: Member | undefined; among: Member[] }) {
  const sameName = among.filter((a) => a.name === agent?.name).length > 1;
  return (
    <>
      {agent && <Avatar member={agent} size="xs" />}
      <span className="truncate font-medium text-ink">{agent?.name ?? t("chats.pickAgent")}</span>
      {agent && sameName && <span className="shrink-0 text-xs text-ink-3">{programName(agent.program)}</span>}
    </>
  );
}

interface Props {
  chat: Chat;
  /** Held open or shut by whoever shows it; it opens by itself otherwise. */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** After an agent was picked. */
  onPicked?: (agentId: string) => void;
}

/** The agent that answers, by name; to pick another for one who may. */
export function ChatAgentPicker({ chat, open, onOpenChange, onPicked }: Props) {
  const agent = useAnsweringAgent(chat);
  const agents = useAgentsFor(chat.project_id);
  if (!useCan().keepChat(chat))
    return (
      <span className="flex h-8 min-w-0 items-center gap-1.5 px-2 text-sm">
        <Shown agent={agent} among={agents} />
      </span>
    );
  return (
    <Picker
      label={t("chats.agent")}
      value={chat.agent_id}
      empty={t("chats.noAgents")}
      items={agents.map((m) => ({
        id: m.user_id,
        label: m.name,
        icon: <Avatar member={m} size="xs" />,
        hint: programName(m.program),
        keywords: `@${m.handle}`,
      }))}
      open={open}
      onOpenChange={onOpenChange}
      onPick={(id) => {
        setChatAgent(chat, id);
        onPicked?.(id);
      }}
    >
      <button
        type="button"
        aria-label={agent ? `${t("chats.agent")}: @${agent.handle}` : t("chats.pickAgent")}
        className="flex h-8 min-w-0 items-center gap-1.5 rounded-md px-2 text-sm hover:bg-hover data-[state=open]:bg-hover max-md:h-9"
      >
        <Shown agent={agent} among={agents} />
        <ChevronDown className="size-3.5 shrink-0 text-ink-3" aria-hidden />
      </button>
    </Picker>
  );
}
