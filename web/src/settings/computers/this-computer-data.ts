// "Agents on this computer", as the desktop app tells it (window.quaditDesktop.computer,
// types/desktop.ts): only inside the app. The app does what needs the
// computer (its runner, its folders, its status); this page does what needs
// the person's sign-in: it makes the computer on the server (POST /runners)
// and hands the app its token once, and pauses or resumes it.

import { useEffect } from "react";
import { useIsMutating, useMutation, useQuery } from "@tanstack/react-query";
import { api, workspacePath } from "@/data/api";
import { inWorkspace, queryClient } from "@/data/query";
import { useSlug, useWorkspaceId } from "@/data/selectors";
import { computersKey } from "@/settings/computers/data";
import { t } from "@/lib/i18n";
import type { ComputerAnswer, ComputerFailure, ComputerRequest, ComputerStatus, FolderMode } from "@/types/desktop";
import type { MergeMode, PushMode, Runner } from "@/types/runners";

const thisComputerKey = (slug: string) => [...inWorkspace(slug), "this-computer"] as const;

/** How often the app is asked again: its runner's state and runs change on their own. */
const THIS_COMPUTER_EVERY_MS = 5_000;

/**
 * A base branch as the app takes one (desktop/src/shared/bridge.ts,
 * COMPUTER_FIELDS.base): letters, digits and . _ / -, none of git's
 * forbidden runs. The server holds it to all of git's rules besides.
 */
export const BASE_BRANCH = /^(?!.*(?:\.\.|\/\/|\/\.|\.lock(?:\/|$)|[/.]$))[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$/;

/** Whether this page runs inside a desktop app that runs agents on its computer. */
export const inDesktopApp = () => typeof window !== "undefined" && !!window.quaditDesktop?.computer;

/**
 * This computer as the app last told it: `kept`, the app could not check
 * just now and this is what it said before; `seq`, the number of the app's
 * read it comes from.
 */
export type ThisComputer = { status: ComputerStatus; kept: boolean; seq: number };

/** A request the app did not do, and why, in the card's words for its kind. */
export class ComputerError extends Error {
  constructor(
    readonly failure: ComputerFailure,
    readonly words = "",
  ) {
    super(t(`thisComputer.failure.${failure}`, { words }));
  }
}

/** What a change the app did answers: the computer as it stands after, and what the quadit command said it did, when it says. */
export type Changed = ThisComputer & { said?: string };

/** Asks the app; what it did not do is thrown as a ComputerError. */
async function ask(request: ComputerRequest): Promise<Changed> {
  const desktop = window.quaditDesktop;
  if (!desktop?.computer) throw new ComputerError("unavailable");
  const answer: ComputerAnswer = await desktop.computer(request);
  if (!answer.ok) throw new ComputerError(answer.failure, answer.words);
  const shown = { status: answer.status, kept: answer.kept, seq: answer.seq };
  return answer.said ? { ...shown, said: answer.said } : shown;
}

/** `fresh`, unless the card shows a newer answer already (from a read the app began later): then that one. */
function newest(slug: string, fresh: ThisComputer): ThisComputer {
  const shown = queryClient.getQueryData<ThisComputer>(thisComputerKey(slug));
  return shown && shown.seq > fresh.seq ? shown : fresh;
}

/** Shows `fresh` on the card, unless it shows a newer answer already. */
function show(slug: string, fresh: ThisComputer) {
  const { status, kept, seq } = fresh;
  queryClient.setQueryData(thisComputerKey(slug), newest(slug, { status, kept, seq }));
}

/**
 * This computer as the app tells this workspace's page; nothing outside the
 * app. Asked again every few seconds, never twice at once; a failed ask
 * keeps the last answer.
 */
export function useThisComputer() {
  const slug = useSlug();
  const workspace = useWorkspaceId();
  return useQuery({
    queryKey: thisComputerKey(slug),
    queryFn: async () => newest(slug, await ask({ kind: "status", workspace })),
    // The app matches the computer's setup by the workspace's id: asked once the copy has it.
    enabled: inDesktopApp() && workspace !== "",
    refetchInterval: THIS_COMPUTER_EVERY_MS,
    // The app answers with no network.
    networkMode: "always",
    retry: false,
  });
}

/** Looks at the agent programs once when the card opens: the polls read only what was looked at last. */
export function useProbeOnOpen() {
  const slug = useSlug();
  const workspace = useWorkspaceId();
  useEffect(() => {
    if (!inDesktopApp() || !workspace) return;
    ask({ kind: "status", workspace, probe: true }).then(
      (fresh) => show(slug, fresh),
      () => {},
    );
  }, [slug, workspace]);
}

/** How often the server's list is read while the app's runner serves and the server does not show it online yet. */
const CONNECTING_EVERY_MS = 3_000;

/** While `connecting`, reads the server's list of computers again every few seconds, to show On once it is online. */
export function useOnlineSoon(connecting: boolean) {
  const slug = useSlug();
  useEffect(() => {
    if (!connecting) return;
    const timer = setInterval(
      () => void queryClient.invalidateQueries({ queryKey: computersKey(slug) }),
      CONNECTING_EVERY_MS,
    );
    return () => clearInterval(timer);
  }, [slug, connecting]);
}

/** The id of the computer this app runs agents as, in this workspace; undefined for none. */
export function useThisComputerId(): string | undefined {
  const status = useThisComputer().data?.status;
  return status?.for === "here" ? status.view.computer.id : undefined;
}

/** The key every change of this computer runs under: the card is busy while any does. */
const changingKey = (slug: string) => [...thisComputerKey(slug), "changing"] as const;

/** Whether any change of this computer runs now: a request to the app, a setup, a pause or resume. */
export function useChangingThisComputer(): boolean {
  return useIsMutating({ mutationKey: changingKey(useSlug()) }) > 0;
}

/** A request to the app that changes the computer, and its answer kept as the card's. */
function useAsk() {
  const slug = useSlug();
  return useMutation({
    mutationKey: changingKey(slug),
    mutationFn: ask,
    onSuccess: (fresh) => {
      show(slug, fresh);
      void queryClient.invalidateQueries({ queryKey: computersKey(slug) });
    },
  });
}

/** Each kind of request without its workspace, which is the page's own. */
type WithoutWorkspace<T> = T extends unknown ? Omit<T, "workspace"> : never;

/** Pauses or resumes this computer on the server, as one of the card's changes. */
export function usePauseThisComputer() {
  const slug = useSlug();
  return useMutation({
    mutationKey: changingKey(slug),
    mutationFn: ({ id, paused }: { id: string; paused: boolean }) =>
      api.patch(workspacePath(slug, `/runners/${id}`), { paused }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: computersKey(slug) }),
  });
}

/** The card's requests to the app: each answers with the computer as it stands after. */
export function useComputerActions() {
  const workspace = useWorkspaceId();
  const asking = useAsk();
  const send = (request: WithoutWorkspace<ComputerRequest>) => asking.mutateAsync({ ...request, workspace });
  return {
    pending: asking.isPending,
    /** Looks at the agent programs now (slow: up to tens of seconds), on the login shell's PATH found anew. */
    probe: () => send({ kind: "status", probe: true, again: true }),
    /** Ties a folder chosen in the app's dialog to `project` (its key), in `mode` and from `base` when given. */
    pickFolder: (project: string, place: { mode?: FolderMode; base?: string } = {}) =>
      send({ kind: "pickFolder", project, ...place }),
    removeFolder: (project_id: string) => send({ kind: "removeFolder", project_id }),
    /** Ties the project's folder here again in `mode`, once the person agrees in the app's question: its sessions start afresh. */
    setMode: (project_id: string, mode: FolderMode, base?: string) =>
      send(base ? { kind: "setMode", project_id, mode, base } : { kind: "setMode", project_id, mode }),
    /**
     * Ties the project's worktree folder here again (from `base`) with `merge` and `push`, once the person agrees
     * in the app's question: a page may not turn on merging or pushing by itself.
     */
    setMerging: (project_id: string, merge: MergeMode, push: PushMode, base?: string) =>
      send(
        base ? { kind: "setMerging", project_id, base, merge, push } : { kind: "setMerging", project_id, merge, push },
      ),
    /**
     * Removes the worktree of the task `task_id` here; with `discard`, also
     * what it holds that exists nowhere else, once the person agrees in the
     * app's own question. The answer says what the quadit command did (`said`).
     */
    removeWorktree: (task_id: string, discard = false) =>
      send(discard ? { kind: "removeWorktree", task_id, discard } : { kind: "removeWorktree", task_id }),
    turnOn: () => send({ kind: "turnOn" }),
    turnOff: () => send({ kind: "turnOff" }),
    forget: (local: boolean) => send({ kind: "forget", local }),
    showLog: () => send({ kind: "showLog" }),
  };
}

/** Failures after which the app surely did not set this computer up as the one the page just made. */
const NOT_SET_UP: readonly ComputerFailure[] = [
  "unavailable",
  "unreachable",
  "serving",
  "open_runs",
  "refused",
  "not_this_setup",
  "old_removed",
];

/**
 * Sets this computer up for this workspace: makes it on the server, named
 * as the app says (`name`), and hands the app its token, which goes no
 * further than the app's quadit command: it is in no mutation's
 * variables, nowhere the page keeps. The app asks the person first, in its
 * own question. A computer the app surely did not take is removed again;
 * when that cannot be told, the app is asked, and one it set up is kept.
 */
export function useSetUpThisComputer() {
  const slug = useSlug();
  const workspace = useWorkspaceId();
  return useMutation({
    mutationKey: changingKey(slug),
    mutationFn: async (name: string) => {
      const made = await api.post<{ runner: Runner; token: string }>(workspacePath(slug, "/runners"), { name });
      try {
        const shown = await ask({
          kind: "setUp",
          workspace,
          slug,
          computer: made.runner.id,
          name: made.runner.name,
          token: made.token,
        });
        show(slug, shown);
        return shown;
      } catch (err) {
        if (!(await setUpAs(workspace, made.runner.id, err)))
          await api.del(workspacePath(slug, `/runners/${made.runner.id}`)).catch(() => {});
        // A failed setup may have changed it all the same (the old setup removed): asked again at once.
        void queryClient.invalidateQueries({ queryKey: thisComputerKey(slug) });
        throw err;
      } finally {
        void queryClient.invalidateQueries({ queryKey: computersKey(slug) });
      }
    },
  });
}

/**
 * Whether this computer may be set up as `computer` after a setup that
 * failed with `err`: surely not after a failure that says so; otherwise as
 * the app says now, and yes when it cannot say (a computer is kept rather
 * than removed under a setup that holds it).
 */
async function setUpAs(workspace: string, computer: string, err: unknown): Promise<boolean> {
  if (err instanceof ComputerError && NOT_SET_UP.includes(err.failure)) return false;
  try {
    const { status, kept } = await ask({ kind: "status", workspace });
    return kept || (status.for === "here" && status.view.computer.id === computer);
  } catch {
    return true;
  }
}
