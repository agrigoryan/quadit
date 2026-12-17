// What a screen reader is told, politely, as a task's timeline changes: a
// run's state that changed, and a message someone else wrote. The stream of
// an agent's work rows is not told, nor anything that was there when the
// page opened.

import { useState } from "react";
import { useLookup, useMe } from "@/data/selectors";
import { joinPhrases, t } from "@/lib/i18n";
import type { TimelineItem } from "@/detail/timeline-model";
import { stateWord } from "@/insights/agents/run-words";

interface Seen {
  items: TimelineItem[];
  /** Each run's state, by run id. */
  runs: Map<string, string>;
  /** Every message's id, replies and runs' replies among them. */
  messages: Set<string>;
}

function seenIn(items: TimelineItem[]): Seen {
  const runs = new Map<string, string>();
  const messages = new Set<string>();
  const thread = (comment: { id: string }, replies: { id: string }[]) => {
    messages.add(comment.id);
    for (const reply of replies) messages.add(reply.id);
  };
  for (const item of items) {
    if (item.kind === "run") {
      runs.set(item.run.id, item.run.state);
      if (item.reply) thread(item.reply.comment, item.reply.replies);
    } else if (item.kind === "comment") thread(item.comment, item.replies);
  }
  return { items, runs, messages };
}

/** The sentence for the live region: what changed since the timeline was last drawn, "" when nothing worth telling. */
export function useTimelineAnnouncement(items: TimelineItem[]): string {
  const me = useMe();
  const members = useLookup("members");
  const [seen, setSeen] = useState<Seen>(() => seenIn(items));
  const [said, setSaid] = useState("");
  if (seen.items !== items) {
    const now = seenIn(items);
    setSeen(now);
    // The timeline's first contents are what the page opened on.
    if (seen.items.length > 0) {
      const parts: string[] = [];
      for (const item of items) {
        if (item.kind !== "run") continue;
        const { run } = item;
        const before = seen.runs.get(run.id);
        if (before === run.state) continue;
        const agent = members[run.agent_id];
        parts.push(
          t("transcript.say.run", {
            agent: agent ? `@${agent.handle}` : t("common.agent"),
            state: stateWord(run.state),
          }),
        );
      }
      for (const item of items) {
        const threads = item.kind === "comment" ? [item] : item.kind === "run" && item.reply ? [item.reply] : [];
        for (const { comment, replies } of threads)
          for (const message of [comment, ...replies])
            if (!seen.messages.has(message.id) && message.author_id !== me.user_id)
              parts.push(
                t("transcript.say.message", { name: members[message.author_id]?.name ?? t("common.someone") }),
              );
      }
      if (parts.length) setSaid(joinPhrases(parts));
    }
  }
  return said;
}
