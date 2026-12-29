// What changed in a task's timeline that is worth telling: a run's state
// that changed, a run that appeared, a new session asked for, a queued
// message a run took, and a message someone else wrote
// (replies in threads and runs' replies among them). It is told politely to
// screen readers, and counted for following the bottom
// (detail/transcript/follow.ts). Nothing that was there once the page's
// contents arrived is either: not what the page opened on, nor the history
// read after it (an earlier page read in: the place the history starts at
// moves back), nor the reader's own messages, nor what was taken away.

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
  /** Every new session asked for, by its item's id. */
  fresh: Set<string>;
}

function seenIn(items: TimelineItem[]): Seen {
  const runs = new Map<string, string>();
  const messages = new Set<string>();
  const fresh = new Set<string>();
  const thread = (comment: { id: string }, replies: { id: string }[]) => {
    messages.add(comment.id);
    for (const reply of replies) messages.add(reply.id);
  };
  for (const item of items) {
    if (item.kind === "run") {
      runs.set(item.run.id, item.run.state);
      if (item.reply) thread(item.reply.comment, item.reply.replies);
    } else if (item.kind === "comment") thread(item.comment, item.replies);
    else if (item.kind === "fresh") fresh.add(item.id);
  }
  return { items, runs, messages, fresh };
}

/** Said the same twice in a row, a live region is not read again: the second time ends in a space no one sees. */
const AGAIN = " ";

interface News {
  /** The sentence for the live region. */
  said: string;
  /** Goes up with each change worth following: a run, its state, someone else's message. */
  news: number;
}

const NO_QUEUED: Record<string, string[]> = {};

/**
 * What changed since the timeline was last drawn. `ready`: the page's
 * contents have arrived; before that, nothing is news. `queued`: the agents
 * each comment waits for, by comment id (a run that takes one is news).
 * `from`: where the history read starts (its first event); when it moves
 * back, an earlier page was read in, and what it brings is not news.
 */
export function useTimelineNews(
  items: TimelineItem[],
  ready: boolean,
  queued: Record<string, string[]> = NO_QUEUED,
  from = 0,
): News {
  const me = useMe();
  const members = useLookup("members");
  const [seen, setSeen] = useState<Seen & { ready: boolean; queued: Record<string, string[]>; from: number }>(() => ({
    ...seenIn(items),
    ready,
    queued,
    from,
  }));
  const [told, setTold] = useState<News>({ said: "", news: 0 });
  if (seen.items !== items || seen.ready !== ready || seen.queued !== queued || seen.from !== from) {
    setSeen({ ...seenIn(items), ready, queued, from });
    if (seen.ready && ready && seen.from === from) {
      const parts: string[] = [];
      let changed = false;
      // A message that waited for an agent and no longer does, still there: its run took it.
      const there = new Set(
        items.flatMap((item) => (item.kind === "comment" ? [item.comment.id, ...item.replies.map((r) => r.id)] : [])),
      );
      for (const [id, agents] of Object.entries(seen.queued)) {
        const took = agents.filter((agent) => !queued[id]?.includes(agent));
        if (took.length === 0 || !there.has(id)) continue;
        changed = true;
        parts.push(t("transcript.say.taken", { agents: joinPhrases(took) }));
      }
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
        if (item.kind !== "fresh" || seen.fresh.has(item.id)) continue;
        changed = true;
        const agent = members[item.agentId ?? ""];
        parts.push(t("transcript.say.fresh", { agent: agent ? `@${agent.handle}` : t("common.agent") }));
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
