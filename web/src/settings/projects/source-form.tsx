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
import { useLoadSecrets, useSecrets } from "@/settings/secrets/data";
import {
  absolutePath,
  BASE_BRANCH,
  type SourceAnswer,
  type SourceRead,
  type SourceWrite,
  validGitUrl,
  writeSource,
} from "@/settings/projects/source-data";
import { outsideRootsWords, rootsHint, useFolderRoots } from "@/settings/projects/source-roots";
import type { Project } from "@/types/core";
import type { MergePolicy, PushPolicy, SourceKind, SourceMode } from "@/types/sources";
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
  if (err instanceof ApiError && err.code === "unpushed_work") {
    return t("source.unpushed_work");
  }
  const outside = outsideRootsWords(err, roots);
  if (outside) return outside;
  const busy = inUseOf(err);
  if (busy) return t("request.reason.in_use", { what: inUseWords(busy) || "?" });
  return askRefusalWords(err) ?? errorMessage(err);
}

interface Draft {
  kind: SourceKind;
  path: string;
  url: string;
  secretId: string;
  subfolder: string;
  mode: SourceMode;
  base: string;
  merge: MergePolicy;
  push: PushPolicy;
}

const KINDS: SourceKind[] = ["local", "git"];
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
  useLoadSecrets();
  const secrets = useSecrets().filter((s) => !s.deleted_at);
  // With no local folders given, the person cannot pick a new local folder (git repos are still allowed).
  const placeFixed = roots !== null && roots.length === 0;
  const source = read.source;
  const initialKind: SourceKind = source ? (source.kind ?? "local") : placeFixed ? "git" : "local";
  const ids = {
    kind: useId(),
    path: useId(),
    url: useId(),
    secret: useId(),
    subfolder: useId(),
    mode: useId(),
    base: useId(),
    merge: useId(),
    push: useId(),
  };
  const [draft, setDraft] = useState<Draft>({
    kind: initialKind,
    path: source?.path ?? "",
    url: source?.url ?? "",
    secretId: source?.secret_id ?? "",
    subfolder: source?.subfolder ?? "",
    mode: source?.mode ?? "worktree",
    base: source?.base ?? "",
    merge: source?.merge ?? "auto",
    push: source?.push ?? "after_merge",
  });
  const set = (next: Partial<Draft>) => setDraft((d) => ({ ...d, ...next }));
  const errors = useFieldErrors(["path", "url", "base"]);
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
    if (draft.kind === "git") {
      return {
        expect: source ? { id: source.id, rev: source.rev } : null,
        kind: "git",
        url: draft.url.trim(),
        ...(draft.secretId ? { secret_id: draft.secretId } : {}),
        ...(draft.subfolder.trim() ? { subfolder: draft.subfolder.trim() } : {}),
        mode: "worktree",
        base: draft.base.trim() || undefined,
        merge: draft.merge,
        push: "after_merge",
      };
    }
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
    let bad = false;
    if (draft.kind === "git") {
      if (!validGitUrl(write.url ?? "")) {
        errors.set("url", t("source.urlBad"));
        bad = true;
      }
    } else if (!absolutePath(write.path ?? "")) {
      errors.set("path", t("source.pathBad"));
      bad = true;
    }
    if (write.base && !BASE_BRANCH.test(write.base)) {
      errors.set("base", t("source.baseBad"));
      bad = true;
    }
    if (bad) return;
    const currentKind: SourceKind = source?.kind ?? "local";
    const place =
      !source ||
      draft.kind !== currentKind ||
      (draft.kind === "git"
        ? write.url !== (source.url ?? "") ||
          (write.subfolder ?? "") !== (source.subfolder ?? "") ||
          (!!write.base && write.base !== (source.base ?? ""))
        : write.path !== source.path || write.mode !== source.mode);
    // A change of place abandons every live worktree, exactly those: asked first.
    if (source && place && live.length > 0) {
      setAsking({ ...write, abandon: live.map((w) => w.id) });
      return;
    }
    send(write).catch((err: unknown) => errors.fail(new Error(sourceRefusal(err, readAgain, roots))));
  }

  const isGit = draft.kind === "git";
  const secretOptions = [
    { value: "", label: t("source.secretNone") },
    ...secrets.map((s) => ({ value: s.id, label: s.name })),
  ];

  return (
    <Card>
      <form
        onSubmit={submit}
        className="flex flex-col gap-3.5"
        noValidate
        aria-label={t("source.formTitle", { project: project.name })}
      >
        <FormField label={t("source.kind")} htmlFor={ids.kind}>
          <NativeSelect
            id={ids.kind}
            value={draft.kind}
            onChange={(kind) => {
              const next = kind as SourceKind;
              set({ kind: next, ...(next === "git" ? { mode: "worktree", push: "after_merge" } : {}) });
              errors.clear();
            }}
            disabled={placeFixed && !!source && (source.kind ?? "local") === "local"}
            options={KINDS.filter((k) => !(placeFixed && !source && k === "local")).map((k) => ({
              value: k,
              label: t(`source.kind.${k}`),
            }))}
            className="max-w-xs"
          />
        </FormField>
        {isGit ? (
          <>
            <FormField label={t("source.url")} htmlFor={ids.url} hint={t("source.urlHint")} error={errors.fields.url}>
              <Input
                id={ids.url}
                value={draft.url}
                onChange={(e) => set({ url: e.target.value })}
                placeholder="https://github.com/org/repo.git"
                spellCheck={false}
                autoComplete="off"
                className="font-mono"
              />
            </FormField>
            <div className="flex flex-wrap gap-x-6 gap-y-3.5">
              <FormField label={t("source.secret")} htmlFor={ids.secret} hint={t("source.secretHint")}>
                <NativeSelect
                  id={ids.secret}
                  value={draft.secretId}
                  onChange={(secretId) => set({ secretId })}
                  options={secretOptions}
                  className="max-w-xs"
                />
              </FormField>
              <FormField label={t("source.subfolder")} htmlFor={ids.subfolder} hint={t("source.subfolderHint")}>
                <Input
                  id={ids.subfolder}
                  value={draft.subfolder}
                  onChange={(e) => set({ subfolder: e.target.value })}
                  placeholder="apps/web"
                  spellCheck={false}
                  autoComplete="off"
                  className="max-w-xs font-mono"
                />
              </FormField>
            </div>
          </>
        ) : (
          <>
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
          </>
        )}
        {(isGit || draft.mode === "worktree") && (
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
              {isGit ? (
                <FormField label={t("source.push")} hint={t("source.gitPushFixed")}>
                  <span className="text-sm text-ink-2">{t("source.push.after_merge")}</span>
                </FormField>
              ) : (
                <FormField label={t("source.push")} htmlFor={ids.push}>
                  <NativeSelect
                    id={ids.push}
                    value={draft.push}
                    onChange={(push) => set({ push: push as PushPolicy })}
                    options={PUSHES.map((p) => ({ value: p, label: t(`source.push.${p}`) }))}
                  />
                </FormField>
              )}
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
            {busy ? t("s.saving") : t(source ? "source.save" : isGit ? "source.setGit" : "source.set")}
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
