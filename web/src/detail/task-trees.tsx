// A task's worktrees in its panel (runners design v3.2, 2.5–2.6, 3.6–3.8):
// each tree, latest first, in words (how it ended, or what is on disk and
// what it holds), the merge or removal of it that is open or ended last,
// and, to an admin of its project as a person, what may be done: inspect
// it again, remove it (and, when a removal stopped because something there
// is at risk, what that is and "Remove anyway", which names what was
// found), abandon it, accept its loss; cancel a merge or removal that has
// not started (a started one cannot be); and, for one interrupted, look and
// close it: a removal is asked again, a merge closed once the person looked
// at the checkout. The trees and operations are rows of the copy; an answer
// is shown at once, and the feed brings the rest.

import { useId, useState } from "react";
import { errorMessage } from "@/data/api";
import { fileSize } from "@/data/files";
import { useHostRequest } from "@/data/host-request";
import { useMe, useRows, useSlug } from "@/data/selectors";
import { joinPhrases, type Key, t } from "@/lib/i18n";
import { Section } from "@/detail/section";
import {
  abandonTree,
  acceptLoss,
  cancelOperation,
  closeOperation,
  inspectTree,
  removeTree,
  treeRefusalCode,
  useOperation,
  useTreeAdmin,
} from "@/detail/tree-data";
import { useWorkingIn } from "@/detail/transcript/run-place";
import { askRefusalWords } from "@/insights/agents/request-words";
import { isOpenOperation, operationWords, treeWords } from "@/insights/agents/worktree-words";
import type { Task } from "@/types/core";
import type { HostRequest, TreeFacts } from "@/types/host-requests";
import type { Inventory, Operation, Worktree } from "@/types/worktrees";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { FormAlert, Note } from "@/ui/form";
import { Input } from "@/ui/input";

/** A refusal of an act on a tree in words. */
function refusal(err: unknown): string {
  const code = treeRefusalCode(err);
  return code ? t(`trees.refused.${code}`) : (askRefusalWords(err) ?? errorMessage(err));
}

/** The removal outcomes that wait for a person to look at what was found. */
const AT_RISK = new Set(["needs_confirmation", "digest_changed"]);

/** What an inspection of a lost tree found, in words: each of folder, branch and git's record, there or not. */
function factsWords(facts: TreeFacts | undefined): string {
  if (!facts) return "";
  return joinPhrases(
    (["folder", "branch", "registration"] as const)
      .filter((k) => facts[k])
      .map((k) => t("trees.fact", { what: t(`trees.fact.${k}`), state: t(`trees.fact.${facts[k] ?? "unknown"}`) })),
  );
}

/** What a done inspection says. */
function inspectedWords(request: HostRequest, tree: Worktree): string {
  const answer = request.answer;
  if (!answer?.disk) return t("trees.inspectedLost", { facts: factsWords(answer?.facts) || "?" });
  return t("trees.inspected", { words: treeWords({ ...tree, disk: answer.disk }) });
}

/** A list cut at `max`, with how many more. */
function some(items: string[], max = 8): string {
  const shown = items.slice(0, max).join(", ");
  return items.length > max ? `${shown} ${t("trees.atRisk.more", { n: items.length - max })}` : shown;
}

/** What a removal found that is at risk, from its inventory. */
function AtRiskList({ inventory }: { inventory: Inventory }) {
  const f = inventory.facts;
  const all: { key: string; head: Key; items: string[] }[] = [
    { key: "commits", head: "trees.atRisk.commits", items: (f.at_risk ?? []).map((c) => c.slice(0, 10)) },
    { key: "changed", head: "trees.atRisk.changed", items: (f.working ?? []).map((w) => w.fact.path) },
    { key: "untracked", head: "trees.atRisk.untracked", items: (f.untracked ?? []).map((p) => p.path) },
    { key: "conflicts", head: "trees.atRisk.conflicts", items: f.conflicts ?? [] },
    { key: "admin", head: "trees.atRisk.admin", items: (f.admin ?? []).map((p) => p.path) },
    { key: "refs", head: "trees.atRisk.refs", items: (f.refs ?? []).map((r) => r.name) },
  ];
  const lines = all.filter((l) => l.items.length > 0);
  return (
    <div className="flex flex-col gap-1 text-xs">
      <p className="text-ink-2">{t("trees.atRiskLead")}</p>
      <ul className="flex list-disc flex-col gap-0.5 pl-5">
        {lines.map((l) => (
          <li key={l.key}>
            {t(l.head, { n: l.items.length })}: <span className="font-mono text-ink-2">{some(l.items)}</span>
          </li>
        ))}
      </ul>
      {(f.ignored_files ?? 0) > 0 && (
        <p className="text-ink-3">
          {t("trees.atRisk.ignored", { n: f.ignored_files ?? 0, size: fileSize(f.ignored_bytes ?? 0) })}
        </p>
      )}
    </div>
  );
}

/** A removal stopped at what it found: the list, and "Remove anyway", which names that inventory. */
function AtRisk({ op, tree, admin }: { op: Operation; tree: Worktree; admin: boolean }) {
  const slug = useSlug();
  const read = useOperation(slug, op.id);
  const [asking, setAsking] = useState(false);
  const inventory = read.data?.operation.inventory;
  return (
    <div className="mt-1.5 flex flex-col gap-2 rounded-md bg-wait-soft px-2.5 py-2 text-sm text-wait">
      <p>{t(op.outcome === "digest_changed" ? "trees.atRiskChanged" : "trees.atRisk")}</p>
      {inventory ? (
        <AtRiskList inventory={inventory} />
      ) : read.error ? (
        <p className="text-xs">{errorMessage(read.error)}</p>
      ) : (
        <p className="text-xs">{t("trees.atRisk.loading")}</p>
      )}
      {admin && inventory && (
        <div>
          <Button variant="danger" size="sm" onClick={() => setAsking(true)}>
            {t("trees.removeAnyway")}
          </Button>
        </div>
      )}
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={t("trees.removeAnywayTitle")}
        body={t("trees.removeAnywayBody")}
        confirm={t("trees.removeAnyway")}
        onConfirm={() =>
          removeTree(slug, tree.id, inventory?.id).catch((err: unknown) => {
            throw new Error(refusal(err));
          })
        }
      />
    </div>
  );
}

/** An interrupted operation, and what a person does about it. */
function Unresolved({ op, admin }: { op: Operation; admin: boolean }) {
  const slug = useSlug();
  const [asking, setAsking] = useState(false);
  const [words, setWords] = useState("");
  const [asked, setAsked] = useState<HostRequest | undefined>();
  const request = useHostRequest(asked, undefined);
  const wordsId = useId();
  const merge = op.kind === "merge" && !op.foreign;
  const again = op.kind === "remove" && !op.foreign;
  const label = t(merge ? "trees.closeMerge" : again ? "trees.removeAgain" : "trees.closeForeign");
  return (
    <>
      {admin && !request && (
        <div className="mt-1.5">
          <Button size="sm" onClick={() => setAsking(true)}>
            {label}
          </Button>
        </div>
      )}
      {request?.state === "open" && <Note tone="wait">{t("trees.closing")}</Note>}
      {request?.state === "done" && (
        <Note tone={request.answer?.contains ? "ok" : "neutral"}>
          {t(request.answer?.contains ? "trees.closedIn" : "trees.closedNotIn")}
        </Note>
      )}
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        safe={merge}
        title={t(merge ? "trees.closeMergeTitle" : again ? "trees.removeTitle" : "trees.closeForeignTitle")}
        body={t(merge ? "trees.closeMergeBody" : again ? "operation.remove.unresolved" : "trees.closeForeignBody")}
        confirm={label}
        onConfirm={async () => {
          try {
            const out = await closeOperation(slug, op.id, words.trim(), again);
            if (out.request) setAsked(out.request);
          } catch (err) {
            throw new Error(refusal(err));
          }
        }}
      >
        {!again && (
          <div className="mt-3 flex flex-col gap-1">
            <label htmlFor={wordsId} className="text-xs text-ink-2">
              {t("trees.closeWords")}
            </label>
            <Input id={wordsId} value={words} onChange={(e) => setWords(e.target.value)} />
          </div>
        )}
      </ConfirmDialog>
    </>
  );
}

type Asking = "remove" | "abandon" | "accept" | null;

function TreeItem({ tree, ops }: { tree: Worktree; ops: Operation[] }) {
  const slug = useSlug();
  const me = useMe();
  const admin = useTreeAdmin(tree.project_id);
  const working = useWorkingIn(tree);
  const [asking, setAsking] = useState<Asking>(null);
  const [words, setWords] = useState("");
  const [error, setError] = useState("");
  const [inspecting, setInspecting] = useState<HostRequest | undefined>();
  const inspect = useHostRequest(inspecting, undefined);
  const wordsId = useId();
  const open = ops.find(isOpenOperation);
  const last = open ?? ops[0];
  const live = tree.end_state === "";
  const atRisk =
    !open &&
    last?.kind === "remove" &&
    last.state === "failed" &&
    AT_RISK.has(last.outcome) &&
    tree.end_state !== "removed" &&
    tree.disk !== "gone";
  const mayCancel = open?.state === "queued" && (admin || (!!open.asked_by && open.asked_by === me.user_id));
  const free = !open && admin;
  const canInspect = free && !tree.foreign && tree.disk !== "none" && tree.disk !== "gone";
  const canRemove =
    free &&
    !tree.foreign &&
    tree.end_state !== "lost" &&
    (tree.disk === "made" || tree.disk === "unknown" || tree.disk === "making" || (live && tree.disk === "none"));
  const canAbandon = free && live;
  const canAccept = admin && tree.end_state === "lost" && !tree.ended_by;

  async function act(what: () => Promise<unknown>) {
    setError("");
    try {
      await what();
    } catch (err) {
      setError(refusal(err));
    }
  }

  return (
    <li className="flex flex-col gap-1 py-1.5">
      <p className="flex flex-wrap items-baseline gap-x-2 text-sm">
        <code className="font-mono text-xs text-ink">{tree.branch}</code>
        <span className="text-xs text-ink-2">{treeWords(tree, working)}</span>
      </p>
      {tree.path && admin && <p className="text-xs text-ink-3">{t("trees.path", { path: tree.path })}</p>}
      {live && tree.disk === "unknown" && !tree.foreign && (
        <p className="text-xs text-wait">{t("trees.unknownWaits")}</p>
      )}
      {tree.end_state === "lost" && !tree.ended_by && <p className="text-xs text-wait">{t("trees.lostWaits")}</p>}
      {last && !atRisk && (
        <p className="text-xs text-ink-2">
          {operationWords(last, tree.base)}
          {open?.state === "running" && <span className="text-ink-3"> · {t("operation.notCancelable")}</span>}
        </p>
      )}
      {open?.state === "unresolved" && <Unresolved op={open} admin={admin} />}
      {atRisk && last && <AtRisk op={last} tree={tree} admin={admin} />}
      {inspect?.state === "open" && <p className="text-xs text-ink-3">{t("trees.waitingAnswer")}</p>}
      {inspect?.state === "done" && <p className="text-xs text-ink-2">{inspectedWords(inspect, tree)}</p>}
      <FormAlert>{error}</FormAlert>
      {(mayCancel || canInspect || canRemove || canAbandon || canAccept) && (
        <div className="flex flex-wrap gap-1.5">
          {mayCancel && open && (
            <Button
              size="sm"
              aria-label={t("trees.cancelLabel")}
              onClick={() => void act(() => cancelOperation(slug, open.id))}
            >
              {t("trees.cancel")}
            </Button>
          )}
          {canInspect && (
            <Button
              size="sm"
              variant="ghost"
              disabled={inspect?.state === "open"}
              aria-label={t("trees.inspectLabel", { branch: tree.branch })}
              onClick={() => void act(async () => setInspecting((await inspectTree(slug, tree.id)).request))}
            >
              {inspect?.state === "open" ? t("trees.inspecting") : t("trees.inspect")}
            </Button>
          )}
          {canRemove && (
            <Button
              size="sm"
              variant="ghost"
              aria-label={t("trees.removeLabel", { branch: tree.branch })}
              onClick={() => setAsking("remove")}
            >
              {t("trees.remove")}
            </Button>
          )}
          {canAbandon && (
            <Button
              size="sm"
              variant="ghost"
              aria-label={t("trees.abandonLabel", { branch: tree.branch })}
              onClick={() => setAsking("abandon")}
            >
              {t("trees.abandon")}
            </Button>
          )}
          {canAccept && (
            <Button size="sm" onClick={() => setAsking("accept")}>
              {t("trees.acceptLoss")}
            </Button>
          )}
        </div>
      )}
      <ConfirmDialog
        open={asking === "remove"}
        onOpenChange={(o) => setAsking(o ? "remove" : null)}
        title={t("trees.removeTitle")}
        body={t("trees.removeBody", { branch: tree.branch })}
        confirm={t("trees.remove")}
        onConfirm={() =>
          removeTree(slug, tree.id).catch((err: unknown) => {
            throw new Error(refusal(err));
          })
        }
      />
      <ConfirmDialog
        open={asking === "abandon"}
        onOpenChange={(o) => setAsking(o ? "abandon" : null)}
        title={t("trees.abandonTitle")}
        body={t(tree.foreign ? "trees.abandonForeignBody" : "trees.abandonBody")}
        confirm={t("trees.abandon")}
        onConfirm={() =>
          abandonTree(slug, tree, words.trim()).catch((err: unknown) => {
            throw new Error(refusal(err));
          })
        }
      >
        <div className="mt-3 flex flex-col gap-1">
          <label htmlFor={wordsId} className="text-xs text-ink-2">
            {t("trees.abandonWords")}
          </label>
          <Input id={wordsId} value={words} onChange={(e) => setWords(e.target.value)} />
        </div>
      </ConfirmDialog>
      <ConfirmDialog
        open={asking === "accept"}
        onOpenChange={(o) => setAsking(o ? "accept" : null)}
        title={t("trees.acceptLossTitle")}
        body={t("trees.acceptLossBody")}
        confirm={t("trees.acceptLoss")}
        onConfirm={() =>
          acceptLoss(slug, tree.id).catch((err: unknown) => {
            throw new Error(refusal(err));
          })
        }
      />
    </li>
  );
}

/** The worktrees of `task`, latest first; nothing when it has none. */
export function TaskTrees({ task }: { task: Task }) {
  const all = useRows("worktrees");
  const allOps = useRows("operations");
  const trees = all.filter((w) => w.task_id === task.id).sort((a, b) => b.generation - a.generation);
  if (trees.length === 0) return null;
  const ops = allOps.filter((o) => o.task_id === task.id).sort((a, b) => b.created_at - a.created_at);
  return (
    <Section title={t("trees.title")} meta={<span className="text-xs text-ink-3 tnum">{trees.length}</span>}>
      <ul className="flex flex-col divide-y divide-line">
        {trees.map((w) => (
          <TreeItem key={w.id} tree={w} ops={ops.filter((o) => o.worktree_id === w.id)} />
        ))}
      </ul>
    </Section>
  );
}
