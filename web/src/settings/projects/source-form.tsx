// Setting or changing a project's source: its folder, how agents work in it,
// and for a worktree source its base branch and how finished work is merged
// and pushed. Checked in the browser first (a full path, a branch name git
// takes). The same folder and mode is a change of policy, saved at once; a
// new folder or mode is a change of place, which the machine that runs the
// agents makes: one that would abandon live worktrees is asked first.

import { type FormEvent, useId, useState } from "react";
import { ApiError, errorMessage } from "@/data/api";
import { useSlug } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { askRefusalWords, inUseOf, inUseWords } from "@/insights/agents/request-words";
import {
  absolutePath,
  BASE_BRANCH,
  type SourceAnswer,
  type SourceRead,
  type SourceWrite,
  writeSource,
} from "@/settings/projects/source-data";
import { outsideRootsWords, rootsHint, useFolderRoots } from "@/settings/projects/source-roots";
import type { Project } from "@/types/core";
import type { MergePolicy, PushPolicy, SourceMode } from "@/types/sources";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { FormAlert, FormField, FormFoot, NativeSelect, useFieldErrors } from "@/ui/form";
import { Input } from "@/ui/input";
import { Card } from "@/ui/page-layout";

/**
 * Why a write to the source was refused, in words; a refusal that changed
 * what the page shows reads it again. `roots`: the folders the person may
 * use (source-roots.ts), for an `outside_roots` refusal.
 */
export function sourceRefusal(err: unknown, readAgain: () => void, roots: string[] | null = null): string {
  if (err instanceof ApiError && (err.code === "source_changed" || err.code === "worktrees_live")) {
    readAgain();
    return t(`source.${err.code}`);
  }
  const outside = outsideRootsWords(err, roots);
  if (outside) return outside;
  const busy = inUseOf(err);
  if (busy) return t("request.reason.in_use", { what: inUseWords(busy) || "?" });
  return askRefusalWords(err) ?? errorMessage(err);
}

interface Draft {
  path: string;
  mode: SourceMode;
  base: string;
  merge: MergePolicy;
  push: PushPolicy;
}

const MODES: SourceMode[] = ["worktree", "in_place"];
const MERGES: MergePolicy[] = ["auto", "ask"];
const PUSHES: PushPolicy[] = ["after_merge", "never"];

export function SourceForm({
  project,
  read,
  took,
  readAgain,
  onDone,
}: {
  project: Project;
  read: SourceRead;
  took: (answer: SourceAnswer) => void;
  readAgain: () => void;
  onDone: () => void;
}) {
  const slug = useSlug();
  const roots = useFolderRoots();
  // With no folders given, the person keeps the folder and the mode, and changes only the policy.
  const placeFixed = roots !== null && roots.length === 0;
  const source = read.source;
  const ids = { path: useId(), mode: useId(), base: useId(), merge: useId(), push: useId() };
  const [draft, setDraft] = useState<Draft>({
    path: source?.path ?? "",
    mode: source?.mode ?? "worktree",
    base: source?.base ?? "",
    merge: source?.merge ?? "auto",
    push: source?.push ?? "after_merge",
  });
  const set = (next: Partial<Draft>) => setDraft((d) => ({ ...d, ...next }));
  const errors = useFieldErrors(["path", "base"]);
  const [busy, setBusy] = useState(false);
  const [asking, setAsking] = useState<SourceWrite | null>(null);
  const live = read.worktrees.filter((w) => !w.end_state);
  // The desktop app, on its own local server's pages only, chooses the folder with the system's dialog; elsewhere it is typed.
  const desktop = typeof window === "undefined" ? undefined : window.quaditDesktop;
  const chooser = !!desktop?.chooseFolder;

  async function choose() {
    const start = draft.path.trim();
    const path = await desktop?.chooseFolder?.(absolutePath(start) ? start : undefined).catch(() => null);
    if (path) {
      set({ path });
      errors.clear();
    }
  }

  function body(): SourceWrite {
    const worktree = draft.mode === "worktree";
    return {
      expect: source ? { id: source.id, rev: source.rev } : null,
      path: draft.path.trim(),
      mode: draft.mode,
      ...(worktree ? { base: draft.base.trim() || undefined, merge: draft.merge, push: draft.push } : {}),
    };
  }

  async function send(write: SourceWrite) {
    setBusy(true);
    try {
      took(await writeSource(slug, project.key, write));
      onDone();
    } finally {
      setBusy(false);
    }
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    errors.clear();
    const write = body();
    if (!absolutePath(write.path)) errors.set("path", t("source.pathBad"));
    if (write.base && !BASE_BRANCH.test(write.base)) errors.set("base", t("source.baseBad"));
    if (!absolutePath(write.path) || (write.base && !BASE_BRANCH.test(write.base))) return;
    const place = !source || write.path !== source.path || write.mode !== source.mode;
    // A change of place abandons every live worktree, exactly those: asked first.
    if (source && place && live.length > 0) {
      setAsking({ ...write, abandon: live.map((w) => w.id) });
      return;
    }
    send(write).catch((err: unknown) => errors.fail(new Error(sourceRefusal(err, readAgain, roots))));
  }

  return (
    <Card>
      <form
        onSubmit={submit}
        className="flex flex-col gap-3.5"
        noValidate
        aria-label={t("source.formTitle", { project: project.name })}
      >
        <FormField
          label={t("source.path")}
          htmlFor={ids.path}
          hint={rootsHint(roots) ?? t("source.pathHint")}
          error={errors.fields.path}
        >
          <div className="flex gap-2">
            <Input
              id={ids.path}
              value={draft.path}
              onChange={(e) => set({ path: e.target.value })}
              readOnly={placeFixed}
              placeholder="/home/you/code/game"
              spellCheck={false}
              autoComplete="off"
              className="font-mono"
            />
            {chooser && !placeFixed && (
              <Button type="button" aria-label={t("source.chooseLabel")} onClick={() => void choose()}>
                {t("source.choose")}
              </Button>
            )}
          </div>
        </FormField>
        <FormField label={t("source.mode")} htmlFor={ids.mode} hint={t(`source.mode.${draft.mode}Hint`)}>
          <NativeSelect
            id={ids.mode}
            value={draft.mode}
            onChange={(mode) => set({ mode: mode as SourceMode })}
            disabled={placeFixed}
            options={MODES.map((m) => ({ value: m, label: t(`source.mode.${m}`) }))}
            className="max-w-xs"
          />
        </FormField>
        {draft.mode === "worktree" && (
          <>
            <FormField
              label={t("source.base")}
              htmlFor={ids.base}
              hint={t("source.baseHint")}
              error={errors.fields.base}
            >
              <Input
                id={ids.base}
                value={draft.base}
                onChange={(e) => set({ base: e.target.value })}
                placeholder="main"
                spellCheck={false}
                autoComplete="off"
                className="max-w-xs font-mono"
              />
            </FormField>
            <div className="flex flex-wrap gap-x-6 gap-y-3.5">
              <FormField label={t("source.merge")} htmlFor={ids.merge}>
                <NativeSelect
                  id={ids.merge}
                  value={draft.merge}
                  onChange={(merge) => set({ merge: merge as MergePolicy })}
                  options={MERGES.map((m) => ({ value: m, label: t(`source.merge.${m}`) }))}
                />
              </FormField>
              <FormField label={t("source.push")} htmlFor={ids.push}>
                <NativeSelect
                  id={ids.push}
                  value={draft.push}
                  onChange={(push) => set({ push: push as PushPolicy })}
                  options={PUSHES.map((p) => ({ value: p, label: t(`source.push.${p}`) }))}
                />
              </FormField>
            </div>
          </>
        )}
        <FormAlert>{errors.form}</FormAlert>
        <FormFoot>
          {source && (
            <Button disabled={busy} onClick={onDone}>
              {t("common.cancel")}
            </Button>
          )}
          <Button type="submit" variant="primary" disabled={busy}>
            {busy ? t("s.saving") : t(source ? "source.save" : "source.set")}
          </Button>
        </FormFoot>
      </form>
      <ConfirmDialog
        open={!!asking}
        onOpenChange={(open) => !open && setAsking(null)}
        title={t("source.abandonTitle", { n: live.length })}
        body={t("source.abandonBody")}
        confirm={t("source.abandonConfirm")}
        onConfirm={async () => {
          if (!asking) return;
          try {
            await send(asking);
          } catch (err) {
            throw new Error(sourceRefusal(err, readAgain, roots));
          }
        }}
      >
        <ul className="mt-2 flex list-disc flex-col gap-1 pl-5 text-sm text-ink-2">
          {live.map((w) => (
            <li key={w.id} className="font-mono text-xs">
              {t("source.tree", { key: w.task_key ?? t("source.treeHiddenTask"), branch: w.branch, base: w.base })}
            </li>
          ))}
        </ul>
      </ConfirmDialog>
    </Card>
  );
}
