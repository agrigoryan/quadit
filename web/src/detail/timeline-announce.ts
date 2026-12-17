// What changed in a task's timeline that is worth telling: a run's state
// that changed, a run that appeared, and a message someone else wrote
// (replies in threads and runs' replies among them). It is told politely to
// screen readers, and counted for following the bottom
// (detail/transcript/follow.ts). Nothing that was there once the page's
// contents arrived is either: not what the page opened on, nor the history
// read after it, nor the reader's own messages, nor what was taken away.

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

/** Said the same twice in a row, a live region is not read again: the second time ends in a space no one sees. */
const AGAIN = " ";

interface News {
  /** The sentence for the live region. */
  said: string;
  /** Goes up with each change worth following: a run, its state, someone else's message. */
  news: number;
}

/** What changed since the timeline was last drawn. `ready`: the page's contents have arrived; before that, nothing is news. */
export function useTimelineNews(items: TimelineItem[], ready: boolean): News {
  const me = useMe();
  const members = useLookup("members");
  const [seen, setSeen] = useState<Seen & { ready: boolean }>(() => ({ ...seenIn(items), ready }));
  const [told, setTold] = useState<News>({ said: "", news: 0 });
  if (seen.items !== items || seen.ready !== ready) {
    setSeen({ ...seenIn(items), ready });
    if (seen.ready && ready) {
      const parts: string[] = [];
      let changed = false;
      for (const item of items) {
        if (item.kind !== "run") continue;
        const { run } = item;
        const before = seen.runs.get(run.id);
        if (before === run.state) continue;
        changed = true;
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
            if (!seen.messages.has(message.id) && message.author_id !== me.user_id) {
              changed = true;
              parts.push(
                t("transcript.say.message", { name: members[message.author_id]?.name ?? t("common.someone") }),
              );
            }
      }
      if (changed) {
        const said = joinPhrases(parts);
        const again = said === told.said.replace(AGAIN, "") && !told.said.endsWith(AGAIN);
        setTold({ said: again ? said + AGAIN : said, news: told.news + 1 });
      }
    }
  }
  return told;
}
