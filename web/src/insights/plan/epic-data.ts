// What an epic's page reads besides the copy: its comments, links and the
// files on its comments (fetched once the page opens and merged into the
// store, which owns them and keeps them current from the feed), and its
// history, newest first, a page at a time (the query's own data, asked
// again whenever the feed says the epic changed).

import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { api, workspacePath } from "@/data/api";
import { inWorkspace, queryClient, readError } from "@/data/query";
import { useRows } from "@/data/selectors";
import { getState, mergeRows, onEvents, removeRow, useStore } from "@/data/store";
import type { Attachment, Message, Epic, FeedEvent, TaskLink } from "@/types/core";

/** GET /epics/{id}?raw=1: the epic's rows as stored (`messages` taken to replace `comments`: needs the server). */
interface RawEpic {
  epic: Epic;
  /** Live ones, oldest first. */
  messages: Message[];
  links: TaskLink[];
  /** The files on its comments. */
  attachments: Attachment[];
}

/** GET /epics/{id}/activity: a page of the epic's history, newest first. */
interface ActivityPage {
  events: FeedEvent[];
  more: boolean;
}

/** How many events one page of the history asks for. */
const ACTIVITY_PAGE = 50;

export const epicKeys = {
  contents: (slug: string, epicId: string) => [...inWorkspace(slug), "epic", epicId] as const,
  activity: (slug: string, epicId: string) => [...inWorkspace(slug), "epic-activity", epicId] as const,
};

/** The epic's comments, links and the files on its comments, as the store holds them now. */
function heldRows(epicId: string) {
  const { messages: comments, links, attachments, epics } = getState().collections;
  const thread = epics[epicId]?.thread_id;
  return {
    comments: thread ? Object.values(comments).filter((c) => c.thread_id === thread) : [],
    links: Object.values(links).filter((l) => l.epic_id === epicId),
    attachments: thread ? Object.values(attachments).filter((a) => a.thread_id === thread && !!a.message_id) : [],
  };
}

async function fetchContents(slug: string, epicId: string, signal: AbortSignal): Promise<true> {
  // Only rows held before the request can have been deleted unseen: one that came live meanwhile is newer
  // than the answer, which may not have it yet.
  const before = heldRows(epicId);
  const raw = await api.get<RawEpic>(workspacePath(slug, `/epics/${epicId}?raw=1`), signal);
  // The copy was replaced while this was on its way: the rows are for the old one.
  if (getState().slug !== slug) return true;
  // Rows deleted while nobody was looking are not in the answer; a row the feed changed meanwhile is left be.
  const fresh = new Set([...raw.messages, ...raw.links, ...raw.attachments].map((r) => r.id));
  const now = getState().collections;
  for (const c of before.comments) if (!fresh.has(c.id) && now.messages[c.id] === c) removeRow("messages", c.id);
  for (const l of before.links) if (!fresh.has(l.id) && now.links[l.id] === l) removeRow("links", l.id);
  for (const a of before.attachments) {
    if (!fresh.has(a.id) && now.attachments[a.id] === a) removeRow("attachments", a.id);
  }
  mergeRows("epics", [raw.epic]);
  mergeRows("messages", raw.messages);
  mergeRows("links", raw.links);
  mergeRows("attachments", raw.attachments);
  return true;
}

/**
 * Loads an epic's comments, links and files when its page opens (and again
 * whenever the live stream comes back). `ready` once they are in the store;
 * `error` says why they could not be read.
 */
export function useEpicContents(epicId: string) {
  const slug = useStore((s) => s.slug);
  const query = useQuery({
    queryKey: epicKeys.contents(slug, epicId),
    queryFn: ({ signal }) => fetchContents(slug, epicId, signal),
  });
  return {
    ready: !!query.data,
    error: query.data ? "" : readError(query.error),
    // A retry's outcome shows through the query itself.
    retry: () => void query.refetch(),
  };
}

/**
 * The feed position of the last event heard about each epic, by epic id: a
 * read of its newest history compares it before and after. Written only by
 * the feed listener at the end of this file.
 */
const lastHeard = new Map<string, number>();

/** The epic's history: its own changes, its milestones', its comments' and its links', newest first, a page at a time. */
export function useEpicActivity(epicId: string) {
  const slug = useStore((s) => s.slug);
  const query = useInfiniteQuery({
    queryKey: epicKeys.activity(slug, epicId),
    queryFn: async ({ pageParam, signal }) => {
      const read = () =>
        api.get<ActivityPage>(
          workspacePath(
            slug,
            `/epics/${epicId}/activity?limit=${ACTIVITY_PAGE}${pageParam ? `&before=${pageParam}` : ""}`,
          ),
          signal,
        );
      if (pageParam) return read();
      const heard = lastHeard.get(epicId);
      const page = await read();
      // The epic changed while this was read, and the answer may be from before: a change heard during a
      // first read does not start another (TanStack reuses the read under way), so it is read once more here.
      return lastHeard.get(epicId) === heard ? page : read();
    },
    initialPageParam: 0,
    // The next page starts before the oldest event of this one.
    getNextPageParam: (last) => (last.more ? last.events[last.events.length - 1]?.seq : undefined),
  });
  const events = useMemo(() => query.data?.pages.flatMap((p) => p.events) ?? [], [query.data]);
  return {
    events,
    loading: query.isPending,
    // A later read that fails leaves the history already read on screen.
    error: query.data ? "" : readError(query.error),
    more: query.hasNextPage,
    loadingMore: query.isFetchingNextPage,
    // The pages that come show through the query itself, as does a failure.
    loadMore: () => void query.fetchNextPage(),
    retry: () => void query.refetch(),
  };
}

/** The epic's links, oldest first. */
export function useEpicLinks(epicId: string): TaskLink[] {
  const links = useRows("links");
  return useMemo(
    () => links.filter((l) => l.epic_id === epicId).sort((a, b) => (a.id < b.id ? -1 : 1)),
    [links, epicId],
  );
}

// A change to an epic, its milestones, comments or links asks its history again, if it was read.
onEvents((events) => {
  const slug = getState().slug;
  const ours = events.filter((ev) => ev.scope_type === "epic");
  for (const ev of ours) lastHeard.set(ev.scope_id, Math.max(lastHeard.get(ev.scope_id) ?? 0, ev.seq));
  const touched = new Set(ours.map((ev) => ev.scope_id));
  // Asked again in the background: what comes back shows through the query.
  for (const id of touched) void queryClient.invalidateQueries({ queryKey: epicKeys.activity(slug, id) });
});
