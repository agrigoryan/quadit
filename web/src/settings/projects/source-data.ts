// A project's source as its settings read and change it (runners design
// v3.2, 2.3, 3.5 and 4.1): GET /projects/KEY/source, kept fresh by the feed
// and, while a check is owed, on a short beat; its open request is followed
// by its id (data/host-request.ts). A change of policy is written at once; a
// change of place, a removal or a re-pin is a request that machine answers,
// and every write names the source as the page saw it (`expect`), so one
// changed meanwhile is refused, never overwritten.

import { useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { api, workspacePath } from "@/data/api";
import { liveKey, useLive } from "@/data/live";
import { useRows, useSlug } from "@/data/selectors";
import type { HostRequest, InUse } from "@/types/host-requests";
import { useHostRequest } from "@/data/host-request";
import type { MergePolicy, PushPolicy, Source, SourceKind, SourceMode } from "@/types/sources";
import type { TreeDisk, TreeEnd } from "@/types/worktrees";

export type { Source, SourceState } from "@/types/sources";

/** A worktree of the source, as the page lists it: the live ones are abandoned by a change of place. */
export interface SourceWorktree {
  id: string;
  /** Absent once its task is purged, and for a reader who cannot read its task's project. */
  task_key?: string;
  /** Absent while live; how it ended once ended. */
  end_state?: TreeEnd;
  disk: TreeDisk;
  generation: number;
  /** Of an earlier machine: it can only be abandoned. */
  foreign: boolean;
  branch: string;
  base: string;
  updated_seq: number;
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
  kind?: SourceKind;
  path?: string;
  url?: string;
  secret_id?: string;
  subfolder?: string;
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

/** Whether the machine that runs the agents is checking the source now (the server says). */
export const checking = (s: Source) => s.checking;

/** How often it is read again: soon while a check is owed; while a request is open it is followed by its id, and this is the fallback; else now and then. */
const SOON = 2_000;
const FALLBACK = 10_000;
const NOW_AND_THEN = 30_000;

/** The project's source; `key` null reads nothing. */
export function useSource(key: string | null) {
  const slug = useSlug();
  const path = key === null ? null : `/projects/${encodeURIComponent(key)}/source`;
  const client = useQueryClient();
  const cached = path ? client.getQueryData<SourceRead>(liveKey(slug, path)) : undefined;
  const owed = !!cached?.source && checking(cached.source);
  const open = cached?.request?.state === "open";
  const live = useLive<SourceRead>(path, {
    only: ["project_source", "project", "worktree", "run", "operation"],
    everyMs: owed ? SOON : open ? FALLBACK : NOW_AND_THEN,
  });
  // The project's request, followed by its id while it is open; the whole is read again once it is answered.
  const request = useHostRequest(undefined, live.data?.request ?? undefined, live.refetch);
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
  return { ...live, request, took };
}

/** The live source of project `projectId` as the copy holds it (a synced row); undefined for none. */
export function useProjectSource(projectId: string | undefined): Source | undefined {
  const sources = useRows("project_sources");
  return projectId ? sources.find((s) => s.project_id === projectId && !s.retired_at) : undefined;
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

/** An absolute path on the machine that runs the agents: POSIX, or a Windows drive or share. */
export const absolutePath = (path: string) => /^(\/|[A-Za-z]:[\\/]|\\\\)/.test(path.trim());

/** A remote git URL without embedded credentials (https://, http://, ssh://, file://, or user@host:path). */
export function validGitUrl(raw: string): boolean {
  const u = raw.trim();
  if (!u || u.startsWith("-") || /\s/.test(u)) return false;
  if (/^ext::/i.test(u)) return false;
  if (/^(https?|ssh):\/\//i.test(u)) {
    try {
      const parsed = new URL(u);
      if (!parsed.hostname) return false;
      if (parsed.password || ((parsed.protocol === "http:" || parsed.protocol === "https:") && parsed.username)) {
        return false;
      }
      return true;
    } catch {
      return false;
    }
  }
  if (/^file:\/\//i.test(u)) return true;
  return /^[A-Za-z0-9._-]+@[A-Za-z0-9._-]+:[^/\s].*$/.test(u);
}

/** A branch name git takes (git check-ref-format --branch, as far as a browser can tell). */
export const BASE_BRANCH = /^(?!.*(?:\.\.|\/\/|\/\.|\.lock(?:\/|$)|[/.]$))[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$/;
