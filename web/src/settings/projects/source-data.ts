// A project's source as its settings read and change it (runners design
// v3.2, 2.3, 3.5 and 4.1): GET /projects/KEY/source, kept fresh by the feed
// and, while something waits on the machine that runs the agents (a check,
// a request), on a short beat. A change of policy is written at once; a
// change of place, a removal or a re-pin is a request that machine answers,
// and every write names the source as the page saw it (`expect`), so one
// changed meanwhile is refused, never overwritten.

import { useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { ApiError, api, workspacePath } from "@/data/api";
import { liveKey, useLive } from "@/data/live";
import { useSlug } from "@/data/selectors";
import type { HostRequest, InUse } from "@/types/host-requests";
import type { MergePolicy, PushPolicy, SourceMode } from "@/types/sources";

/** Where the source is, as the machine that runs the agents last checked it (2.3). */
export type SourceState =
  | "unchecked"
  | "ready"
  | "missing"
  | "not_a_folder"
  | "not_a_repository"
  | "not_top"
  | "base_missing"
  | "unreadable"
  | "unknown"
  | "inside_data"
  | "changed"
  | "conflict";

/** The source as its project's readers see it (3.9); `canonical` and `base_ref` to its admins only. */
export interface Source {
  id: string;
  project_id: string;
  path: string;
  mode: SourceMode;
  /** A worktree source's: the branch its tasks' worktrees are made from. */
  base?: string | null;
  merge?: MergePolicy | null;
  push?: PushPolicy | null;
  rev: number;
  /** Read as unchecked when it was checked for an earlier machine. */
  state: SourceState;
  state_words?: string;
  /** A conflict's words, made for this reader: the other project named only when they may read it. */
  conflict_words?: string;
  checked_at?: number | null;
  /** A person's "check again", and the one the state answers: checking while the first is ahead. */
  asked_seq?: number;
  answered_seq?: number;
  set_by?: string;
  set_at?: number;
  canonical?: string;
  base_ref?: string;
}

/** A worktree of the source, as the page lists it: the live ones are abandoned by a change of place. */
export interface SourceWorktree {
  id: string;
  task_key: string;
  /** "" while live; merged, removed, abandoned or lost once ended. */
  end_state: "" | "merged" | "removed" | "abandoned" | "lost";
  disk: "none" | "making" | "made" | "gone" | "unknown";
  generation: number;
  /** Of an earlier machine: it can only be abandoned. */
  foreign: boolean;
  branch: string;
  base: string;
}

export interface SourceRead {
  source: Source | null;
  /** The project's newest source request: open while the machine works on it, or answered. */
  request?: HostRequest | null;
  in_use: Omit<InUse, "elsewhere">;
  worktrees: SourceWorktree[];
}

/** What a source is written with; `expect` is the source as the page saw it, null when there was none. */
export interface SourceWrite {
  expect: { id: string; rev: number } | null;
  path: string;
  mode: SourceMode;
  base?: string;
  merge?: MergePolicy;
  push?: PushPolicy;
  /** The live worktrees a change of place abandons: all of them, exactly. */
  abandon?: string[];
}

/** A write's answer: the source at once (a policy change, a check), or the request the machine will answer. */
export interface SourceAnswer {
  source?: Source;
  request?: HostRequest;
}

/** Whether the source is being checked: never checked here, or asked again and not answered yet. */
export const checking = (s: Source) => s.state === "unchecked" || (s.asked_seq ?? 0) > (s.answered_seq ?? 0);

/** How often it is read again: soon while the machine owes an answer, else now and then. */
const SOON = 2_000;
const NOW_AND_THEN = 30_000;

/** The project's source; `key` null reads nothing. */
export function useSource(key: string | null) {
  const slug = useSlug();
  const path = key === null ? null : `/projects/${encodeURIComponent(key)}/source`;
  const client = useQueryClient();
  const cached = path ? client.getQueryData<SourceRead>(liveKey(slug, path)) : undefined;
  const waiting = !!cached && (cached.request?.state === "open" || (!!cached.source && checking(cached.source)));
  const live = useLive<SourceRead>(path, {
    only: ["project_source", "project", "worktree", "run", "operation"],
    everyMs: waiting ? SOON : NOW_AND_THEN,
  });
  /** Shows a write's answer at once, then reads the whole again. */
  const took = useCallback(
    (answer: SourceAnswer) => {
      if (!path) return;
      client.setQueryData<SourceRead>(liveKey(slug, path), (old) =>
        old ? { ...old, source: answer.source ?? old.source, request: answer.request ?? old.request } : old,
      );
      void client.invalidateQueries({ queryKey: liveKey(slug, path) });
    },
    [client, slug, path],
  );
  return { ...live, took };
}

const base = (slug: string, key: string) => workspacePath(slug, `/projects/${encodeURIComponent(key)}/source`);

/** Sets the source, or changes it: a policy change answers the source, a change of place the request. */
export const writeSource = (slug: string, key: string, body: SourceWrite) =>
  api.put<SourceAnswer>(base(slug, key), body);

/** Removes the source: a request. */
export const clearSource = (slug: string, key: string, body: Pick<SourceWrite, "expect" | "abandon">) =>
  api.del<SourceAnswer>(base(slug, key), body);

/** Takes the folder as it is now, after it changed: a request. */
export const repinSource = (slug: string, key: string, body: Pick<SourceWrite, "expect" | "abandon">) =>
  api.post<SourceAnswer>(`${base(slug, key)}/repin`, body);

/** Has the machine check the source again. */
export const checkSource = (slug: string, key: string, expect: SourceWrite["expect"]) =>
  api.post<SourceAnswer>(`${base(slug, key)}/check`, { expect });

/** The counts an `in_use` refusal carries (`error.counts`); null for any other refusal. */
export function inUseOf(err: unknown): Partial<InUse> | null {
  if (!(err instanceof ApiError) || err.code !== "in_use") return null;
  return err.counts ?? {};
}

/** An absolute path on the machine that runs the agents: POSIX, or a Windows drive or share. */
export const absolutePath = (path: string) => /^(\/|[A-Za-z]:[\\/]|\\\\)/.test(path.trim());

/** A branch name git takes (git check-ref-format --branch, as far as a browser can tell). */
export const BASE_BRANCH = /^(?!.*(?:\.\.|\/\/|\/\.|\.lock(?:\/|$)|[/.]$))[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$/;
