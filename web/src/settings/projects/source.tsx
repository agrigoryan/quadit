// A project's Source, a tab of its settings (runners design v3.2, 2.3, 3.5,
// 3.9 and 4.1): where its code is on the machine that runs the agents, how
// they work in it and how their work is merged and pushed, in words; its
// state as last checked (checking while the machine owes a check, changed
// with a re-pin, an overlap in the words made for this reader); what is in
// use, as counts, and its live worktrees, which a change of place abandons.
// Its readers see it; its admins, as persons, set, change, remove, re-pin
// and check it. A change of place is a request: pending, then done or
// refused, said here as the machine answers.

import { useState } from "react";
import { useCan } from "@/data/access";
import { useMe, useSlug } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { ago, exact } from "@/lib/time";
import { useNow } from "@/data/live";
import { inUseWords, refusalWords } from "@/insights/agents/request-words";
import {
  checking,
  checkSource,
  clearSource,
  repinSource,
  type Source,
  type SourceRead,
  useSource,
} from "@/settings/projects/source-data";
import { SourceForm, sourceRefusal } from "@/settings/projects/source-form";
import { useFolderRoots } from "@/settings/projects/source-roots";
import type { Project } from "@/types/core";
import type { HostRequest } from "@/types/host-requests";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { FormAlert, Note } from "@/ui/form";
import { LoadFailed } from "@/ui/load-gate";
import { Card, EmptyRow, Row, Rows, Section } from "@/ui/page-layout";
import { Loading } from "@/ui/spinner";

/** How agents work in it and what becomes of their work, in one sentence. */
export function isolationWords(source: Pick<Source, "mode" | "path" | "base" | "merge" | "push">): string {
  if (source.mode === "in_place") return t("source.isolation.in_place", { path: source.path });
  const base = source.base || t("source.defaultBase");
  const merge = t(`source.isolation.merge.${source.merge ?? "auto"}.${source.push ?? "after_merge"}`, { base });
  return t("source.isolation.worktree", { base, path: source.path, merge });
}

const TONES = { ready: "ok", unchecked: "neutral", checking: "neutral" } as const;

/** The source's state as a badge and why, in words. */
function StateLine({ source, now }: { source: Source; now: number }) {
  const state = checking(source) ? "checking" : source.state;
  const why =
    state === "conflict"
      ? t("source.why.conflict", { words: source.conflict_words || source.state_words || "" })
      : t(`source.why.${state}`, { base: source.base || t("source.defaultBase") });
  return (
    <div className="flex flex-col gap-1">
      <span className="flex flex-wrap items-center gap-2">
        <Badge tone={state in TONES ? TONES[state as keyof typeof TONES] : "wait"}>{t(`source.state.${state}`)}</Badge>
        {source.checked_at && (
          <span className="text-xs text-ink-3" title={exact(source.checked_at)}>
            {t("source.checked", { time: ago(source.checked_at, now) })}
          </span>
        )}
      </span>
      <p className="text-sm text-ink-2">{why}</p>
      {source.state_words && state !== "conflict" && state !== "ready" && (
        <p className="text-xs text-ink-3">{source.state_words}</p>
      )}
    </div>
  );
}

/** The project's newest source request: waiting, or refused and why. Nothing once done. */
function RequestLine({ request: r }: { request: HostRequest | undefined }) {
  if (!r || r.state === "done" || !r.kind.startsWith("source_")) return null;
  const kind = r.kind as "source_set" | "source_clear" | "source_repin";
  if (r.state === "open")
    return (
      <Note tone="wait">
        {t(`source.pending.${kind}`)} {t("source.pendingHint")}
      </Note>
    );
  return (
    <FormAlert>
      {t(`source.refused.${kind}`)} {refusalWords(r)}
    </FormAlert>
  );
}

type Asking = "remove" | "repin" | null;

function SourceCard({
  project,
  read,
  source,
  admin,
  pending,
  took,
  readAgain,
  onChange,
}: {
  project: Project;
  read: SourceRead;
  source: Source;
  admin: boolean;
  /** A request about the source waits for its answer. */
  pending: boolean;
  took: ReturnType<typeof useSource>["took"];
  readAgain: () => void;
  onChange: () => void;
}) {
  const slug = useSlug();
  const now = useNow();
  const roots = useFolderRoots();
  const [asking, setAsking] = useState<Asking>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const expect = { id: source.id, rev: source.rev };
  const abandon = read.worktrees.filter((w) => !w.end_state).map((w) => w.id);

  async function check() {
    setError("");
    setBusy(true);
    try {
      took(await checkSource(slug, project.key, expect));
    } catch (err) {
      setError(sourceRefusal(err, readAgain, roots));
    } finally {
      setBusy(false);
    }
  }

  const act = (what: "remove" | "repin") => async () => {
    try {
      const write = what === "remove" ? clearSource : repinSource;
      took(await write(slug, project.key, { expect, abandon }));
    } catch (err) {
      throw new Error(sourceRefusal(err, readAgain, roots));
    }
  };

  return (
    <Card className="flex flex-col gap-3">
      <div className="flex flex-col gap-0.5">
        {source.kind === "git" ? (
          <>
            <span className="flex items-center gap-2 text-xs text-ink-3">
              {t("source.url")}
              <Badge tone="neutral">{t("source.kind.git")}</Badge>
            </span>
            <code className="font-mono text-sm break-all">{source.url || source.path}</code>
            {source.subfolder && (
              <span className="text-xs text-ink-3">
                {t("source.subfolder")}: <code className="font-mono">{source.subfolder}</code>
              </span>
            )}
            {admin && <code className="font-mono text-xs break-all text-ink-3">{source.canonical || source.path}</code>}
          </>
        ) : (
          <>
            <span className="text-xs text-ink-3">{t("source.path")}</span>
            <code className="font-mono text-sm break-all">{source.path}</code>
            {admin && source.canonical && source.canonical !== source.path && (
              <code className="font-mono text-xs break-all text-ink-3">{source.canonical}</code>
            )}
          </>
        )}
      </div>
      {source.outside_roots && (
        <div className="flex flex-col gap-1">
          <span>
            <Badge tone="wait">{t("source.outsideRoots")}</Badge>
          </span>
          <p className="text-xs text-ink-3">{t("source.outsideRootsHint")}</p>
        </div>
      )}
      <p className="text-sm">
        <span className="font-medium">{t(`source.mode.${source.mode}`)}.</span> {isolationWords(source)}
      </p>
      {source.mode === "worktree" && source.merge_identity && (
        <p className="text-sm text-ink-2">{t(`source.identity.${source.merge_identity}`)}</p>
      )}
      <StateLine source={source} now={now} />
      <FormAlert>{error}</FormAlert>
      {admin && (
        <div className="flex flex-wrap gap-2">
          {source.state === "changed" && (
            <Button variant="primary" disabled={pending} onClick={() => setAsking("repin")}>
              {t("source.repin")}
            </Button>
          )}
          <Button disabled={busy || checking(source)} onClick={() => void check()}>
            {busy || checking(source) ? t("source.checkingNow") : t("source.check")}
          </Button>
          <Button disabled={pending} onClick={onChange}>
            {t("source.change")}
          </Button>
          <Button variant="ghost" disabled={pending} onClick={() => setAsking("remove")}>
            {t("source.remove")}
          </Button>
        </div>
      )}
      <ConfirmDialog
        open={asking === "remove"}
        onOpenChange={(open) => !open && setAsking(null)}
        title={t("source.removeTitle", { project: project.name })}
        body={t("source.removeBody", { project: project.name })}
        confirm={t("source.remove")}
        onConfirm={act("remove")}
      />
      <ConfirmDialog
        open={asking === "repin"}
        onOpenChange={(open) => !open && setAsking(null)}
        title={t("source.repinTitle", { path: source.path })}
        body={t("source.repinBody")}
        confirm={t("source.repin")}
        safe
        onConfirm={act("repin")}
      />
    </Card>
  );
}

/** The source's live worktrees, which a change of place abandons. */
function LiveTrees({ read }: { read: SourceRead }) {
  const live = read.worktrees.filter((w) => !w.end_state);
  if (live.length === 0) return null;
  return (
    <Section title={t("source.trees")} lead={t("source.treesHint")}>
      <Rows>
        {live.map((w) => (
          <Row
            key={w.id}
            title={<span className="font-mono text-xs">{w.task_key ?? t("source.treeHiddenTask")}</span>}
            sub={
              <span className="font-mono">
                {t("source.tree", { key: w.task_key ?? t("source.treeHiddenTask"), branch: w.branch, base: w.base })}
              </span>
            }
            meta={w.foreign ? <Badge tone="wait">{t("source.treeForeign")}</Badge> : undefined}
          />
        ))}
      </Rows>
    </Section>
  );
}

export function ProjectSource({ project }: { project: Project }) {
  const me = useMe();
  const can = useCan();
  // A project admin, as a person: an agent never changes where code is.
  const admin = can.administer && can.edit(project.id) && me.kind !== "agent";
  const live = useSource(project.key);
  const roots = useFolderRoots();
  // No local folders given to the workspace: only an install admin sets a local folder,
  // while workspace admins can still clone a server-managed git repository.
  const noLocalRoots = roots !== null && roots.length === 0;
  const [editing, setEditing] = useState(false);
  const read = live.data;
  if (!read) return live.error ? <LoadFailed error={live.error} onRetry={live.refetch} /> : <Loading />;
  const source = read.source;
  const pending = live.request?.state === "open";
  const busy = inUseWords(read.in_use);
  return (
    <div className="flex flex-col gap-6">
      <p className="max-w-prose text-sm text-ink-2">{t("source.lead")}</p>
      <RequestLine request={live.request} />
      {!source && admin && !noLocalRoots && !pending && <p className="text-sm">{t("source.noneAdmin")}</p>}
      {!source && admin && noLocalRoots && <Note>{t("source.rootsNone")}</Note>}
      {editing || (!source && admin && !pending) ? (
        <SourceForm
          project={project}
          read={read}
          took={live.took}
          readAgain={live.refetch}
          onDone={() => setEditing(false)}
        />
      ) : source ? (
        <SourceCard
          project={project}
          read={read}
          source={source}
          admin={admin}
          pending={pending}
          took={live.took}
          readAgain={live.refetch}
          onChange={() => setEditing(true)}
        />
      ) : (
        <EmptyRow>{t("source.none")}</EmptyRow>
      )}
      {busy && <Note>{t("source.inUse", { what: busy })}</Note>}
      <LiveTrees read={read} />
    </div>
  );
}
