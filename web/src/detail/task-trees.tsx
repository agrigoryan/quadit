// A task's worktrees in its panel, called by their branches (runners design
// v3.2, 2.5–2.6, 3.6–3.8): each tree, latest first, in words (how it ended, or what is on disk and
// what it holds), the merge or removal of it that is open or ended last
// (a person's, with who asked it); to whom may change the task as a person,
// Merge on its latest tree while nothing works in it (asked first, saying
// the branch, the base and whether it is pushed); and, to an admin of its
// project as a person, what may be done, in a menu but for what a stuck one
// waits for: inspect it again, copy its folder's path, remove it (and, when
// a removal stopped because something there is at risk, what that is and "Remove anyway", which names what was
// found), abandon it, accept its loss; cancel a merge or removal that has
// not started (a started one cannot be); and, for one interrupted, look and
// close it: a removal is asked again, a merge closed once the person looked
// at the checkout. The trees and operations are rows of the copy; an answer
// is shown at once, and the feed brings the rest.

import { useId, useState } from "react";
import { Copy, MoreHorizontal, RefreshCw, Trash2, Unlink } from "lucide-react";
import { errorMessage, NetworkError } from "@/data/api";
import { copyAndSay, fileSize } from "@/data/files";
import { useHostRequest } from "@/data/host-request";
import { useMe, useRows, useSlug } from "@/data/selectors";
import { joinPhrases, type Key, t } from "@/lib/i18n";
import { who } from "@/detail/data";
import { Section } from "@/detail/section";
import {
  abandonTree,
  acceptLoss,
  cancelOperation,
  closeOperation,
  inspectTree,
  inventoryOf,
  mergeTask,
  removeTree,
  treeRefusalCode,
  useMayMerge,
  useOperation,
  useTreeAdmin,
} from "@/detail/tree-data";
import { useReviewStanding } from "@/data/task-detail";
import { askReviewAgain } from "@/tasks/actions";
import { useWorkingIn } from "@/detail/transcript/run-place";
import { askRefusalWords } from "@/insights/agents/request-words";
import { mergeAnywayWords } from "@/insights/agents/review-words";
import { baseWords, isOpenOperation, operationWords, treeWords } from "@/insights/agents/worktree-words";
import type { Task } from "@/types/core";
import type { HostRequest, TreeFacts } from "@/types/host-requests";
import { waitsForReview } from "@/types/reviews";
import { isOpenRun } from "@/types/runs";
import {
  type Inventory,
  type InventoryCounts,
  isLive,
  type Operation,
  type OperationKind,
  type Worktree,
} from "@/types/worktrees";
import { Button, IconButton } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm-dialog";
import { FormAlert, Note } from "@/ui/form";
import { Input } from "@/ui/input";
import { Menu, MenuContent, MenuItem, MenuTrigger } from "@/ui/menu";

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

/** What a removal found that is at risk, in counts: what a reader the server shows no inventory to is told. */
function AtRiskCounts({ counts }: { counts: InventoryCounts }) {
  const all: { key: keyof InventoryCounts; head: Key }[] = [
    { key: "commits", head: "trees.atRisk.commits" },
    { key: "changed", head: "trees.atRisk.changed" },
    { key: "untracked", head: "trees.atRisk.untracked" },
    { key: "refs", head: "trees.atRisk.refs" },
  ];
  return (
    <ul className="flex list-disc flex-col gap-0.5 pl-5 text-xs">
      {all
        .filter((l) => counts[l.key] > 0)
        .map((l) => (
          <li key={l.key}>{t(l.head, { n: counts[l.key] })}</li>
        ))}
    </ul>
  );
}

/** What a removal found that is at risk, from its inventory. */
function AtRiskList({ inventory }: { inventory: Inventory }) {
  const f = inventory.facts;
  const all: { key: string; head: Key; items: string[] }[] = [
    { key: "commits", head: "trees.atRisk.commits", items: (f.at_risk ?? []).map((c) => c.slice(0, 10)) },
    {
      key: "changed",
      head: "trees.atRisk.changed",
      items: [...new Set([...(f.staged ?? []), ...(f.working ?? []).map((w) => w.fact.path)])],
    },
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
  const inventory = inventoryOf(read.data, op);
  return (
    <div className="mt-1.5 flex flex-col gap-2 rounded-md bg-wait-soft px-2.5 py-2 text-sm text-wait">
      <p>{t(op.outcome === "digest_changed" ? "trees.atRiskChanged" : "trees.atRisk")}</p>
      {inventory ? (
        <AtRiskList inventory={inventory} />
      ) : read.data && op.result?.at_risk ? (
        <AtRiskCounts counts={op.result.at_risk} />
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

/** What a person does about an interrupted operation: its button, and what is asked before. */
interface Closing {
  label: Key;
  title: Key;
  body: Key;
  /** It changes nothing on disk. */
  safe?: boolean;
  /** Closing it asks for the same again; any other takes the person's words on how it was settled. */
  again?: boolean;
}

const CLOSING: Record<OperationKind, Closing> = {
  merge: { label: "trees.closeMerge", title: "trees.closeMergeTitle", body: "trees.closeMergeBody", safe: true },
  remove: { label: "trees.removeAgain", title: "trees.removeTitle", body: "operation.remove.unresolved", again: true },
  measure: {
    label: "trees.closeMeasure",
    title: "trees.closeMeasureTitle",
    body: "operation.measure.unresolved",
    safe: true,
  },
};

/** Any kind's, of an earlier machine that ran the agents. */
const CLOSING_FOREIGN: Closing = {
  label: "trees.closeForeign",
  title: "trees.closeForeignTitle",
  body: "trees.closeForeignBody",
};

/** An interrupted operation, and what a person does about it. */
function Unresolved({ op, admin }: { op: Operation; admin: boolean }) {
  const slug = useSlug();
  const [asking, setAsking] = useState(false);
  const [words, setWords] = useState("");
  const [asked, setAsked] = useState<HostRequest | undefined>();
  const request = useHostRequest(asked, undefined);
  const wordsId = useId();
  const { label, title, body, safe = false, again = false } = op.foreign ? CLOSING_FOREIGN : CLOSING[op.kind];
  return (
    <>
      {admin && !request && (
        <div className="mt-1.5">
          <Button size="sm" onClick={() => setAsking(true)}>
            {t(label)}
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
        safe={safe}
        title={t(title)}
        body={t(body)}
        confirm={t(label)}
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

type Asking = "merge" | "remove" | "abandon" | "accept" | null;

/** How an operation stands, and who asked it: a person's by name; Quadit's merge of a direct task when it finished. */
function standsWords(op: Operation, base: string): string {
  const words = operationWords(op, base);
  if (op.origin === "person" && op.asked_by) return `${words} · ${t("trees.askedBy", { name: who(op.asked_by) })}`;
  if (op.origin === "system" && op.kind === "merge") return `${words} · ${t("trees.byQuadit")}`;
  return words;
}

/**
 * One of the task's trees. `mergeable`: its latest, the reader may change
 * the task, and no run of it (a review's aside) nor merge or removal of its trees is open.
 */
function TreeItem({
  tree,
  ops,
  task,
  mergeable,
}: {
  tree: Worktree;
  ops: Operation[];
  task: Task;
  mergeable: boolean;
}) {
  const slug = useSlug();
  const me = useMe();
  const admin = useTreeAdmin(tree.project_id);
  const working = useWorkingIn(tree);
  const [asking, setAsking] = useState<Asking>(null);
  const [words, setWords] = useState("");
  const [error, setError] = useState("");
  const [inspecting, setInspecting] = useState<HostRequest | undefined>();
  const inspect = useHostRequest(inspecting, undefined);
  const [merging, setMerging] = useState(false);
  const source = useRows("project_sources").find((s) => s.id === tree.source_id);
  const standing = useReviewStanding(task.id);
  // Merged now, it goes without the review it is set to have.
  const unreviewed = mergeable && waitsForReview(standing);
  const pushes = source?.push === "after_merge";
  const wordsId = useId();
  const open = ops.find(isOpenOperation);
  // The clean-up Quadit does after a merge says nothing the tree's words do not ("merged into main"): the
  // merge before it is what is told, and who asked it. Nor does a measurement: its result is on the improvement's
  // page. One of either that did not end well is told.
  const quiet = (o: Operation) =>
    o.state === "done" && (o.kind === "measure" || (o.kind === "remove" && o.origin === "system"));
  const last = open ?? ops.find((o) => !quiet(o)) ?? ops[0];
  const live = isLive(tree);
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
  const canMerge = mergeable && !merging && live && tree.disk === "made" && !tree.foreign;
  const reviewAgain = canMerge && unreviewed && standing?.last?.state === "failed";
  // What gets a stuck branch going again stands on the line; what is seldom wanted is in its menu.
  const mustInspect = canInspect && live && tree.disk === "unknown";
  const mustAbandon = canAbandon && tree.foreign;
  const seldom = (canInspect && !mustInspect) || canRemove || (canAbandon && !mustAbandon) || (admin && !!tree.path);
  const inspectNow = () => void act(async () => setInspecting((await inspectTree(slug, tree.id)).request));

  /**
   * Asks for the merge, not waiting on the held answer beyond "Merging…": the
   * operation comes through the feed. An answer that never came says nothing
   * more; how the merge ends shows here all the same.
   */
  async function merge() {
    setError("");
    setMerging(true);
    try {
      await mergeTask(slug, task.key, unreviewed);
    } catch (err) {
      if (!(err instanceof NetworkError)) setError(refusal(err));
    } finally {
      setMerging(false);
    }
  }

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
      <div className="flex items-start gap-2">
        <p className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2 text-sm">
          <code className="font-mono text-xs [overflow-wrap:anywhere] text-ink">{tree.branch}</code>
          <span className="text-xs text-ink-2">{treeWords(tree, working)}</span>
        </p>
        {seldom && (
          <Menu>
            <MenuTrigger asChild>
              <IconButton label={t("trees.more", { branch: tree.branch })} size="sm" className="max-md:size-9">
                <MoreHorizontal className="size-3.5" />
              </IconButton>
            </MenuTrigger>
            <MenuContent align="end">
              {canInspect && !mustInspect && (
                <MenuItem icon={<RefreshCw />} disabled={inspect?.state === "open"} onSelect={inspectNow}>
                  {t("trees.inspect")}
                </MenuItem>
              )}
              {admin && tree.path && (
                <MenuItem icon={<Copy />} onSelect={() => void copyAndSay(tree.path ?? "")}>
                  {t("trees.copyPath")}
                </MenuItem>
              )}
              {canRemove && (
                <MenuItem danger icon={<Trash2 />} onSelect={() => setAsking("remove")}>
                  {t("trees.removeAsk")}
                </MenuItem>
              )}
              {canAbandon && !mustAbandon && (
                <MenuItem danger icon={<Unlink />} onSelect={() => setAsking("abandon")}>
                  {t("trees.abandonAsk")}
                </MenuItem>
              )}
            </MenuContent>
          </Menu>
        )}
      </div>
      {live && tree.disk === "unknown" && !tree.foreign && (
        <p className="text-xs text-wait">{t("trees.unknownWaits")}</p>
      )}
      {tree.end_state === "lost" && !tree.ended_by && <p className="text-xs text-wait">{t("trees.lostWaits")}</p>}
      {last && !atRisk && (
        <p className="text-xs text-ink-2">
          {standsWords(last, tree.base)}
          {open?.state === "running" && <span className="text-ink-3"> · {t("operation.notCancelable")}</span>}
        </p>
      )}
      {open?.state === "unresolved" && <Unresolved op={open} admin={admin} />}
      {atRisk && last && <AtRisk op={last} tree={tree} admin={admin} />}
      {merging && !open && <p className="text-xs text-ink-3">{t("trees.merging")}</p>}
      {inspect?.state === "open" && <p className="text-xs text-ink-3">{t("trees.waitingAnswer")}</p>}
      {inspect?.state === "done" && <p className="text-xs text-ink-2">{inspectedWords(inspect, tree)}</p>}
      <FormAlert>{error}</FormAlert>
      {(mayCancel || canMerge || reviewAgain || mustInspect || mustAbandon || canAccept) && (
        <div className="flex flex-wrap gap-1.5">
          {canMerge && (
            <Button
              size="sm"
              aria-label={t("trees.mergeLabel", { branch: tree.branch })}
              onClick={() => setAsking("merge")}
            >
              {t("trees.merge")}
            </Button>
          )}
          {reviewAgain && (
            <Button size="sm" onClick={() => void act(() => askReviewAgain(task))}>
              {t("reviews.again")}
            </Button>
          )}
          {mayCancel && open && (
            <Button
              size="sm"
              aria-label={t("trees.cancelLabel")}
              onClick={() => void act(() => cancelOperation(slug, open.id))}
            >
              {t("trees.cancel")}
            </Button>
          )}
          {mustInspect && (
            <Button
              size="sm"
              disabled={inspect?.state === "open"}
              aria-label={t("trees.inspectLabel", { branch: tree.branch })}
              onClick={inspectNow}
            >
              {inspect?.state === "open" ? t("trees.inspecting") : t("trees.inspect")}
            </Button>
          )}
          {mustAbandon && (
            <Button
              size="sm"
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
        open={asking === "merge"}
        onOpenChange={(o) => setAsking(o ? "merge" : null)}
        safe
        title={
          unreviewed
            ? t("reviews.merge.title", { key: task.key })
            : t(pushes ? "trees.mergeTitlePush" : "trees.mergeTitle", {
                branch: tree.branch,
                base: baseWords(tree.base),
              })
        }
        body={unreviewed && standing ? mergeAnywayWords(standing, who) : t("trees.mergeBody")}
        confirm={t(unreviewed ? "reviews.merge.anyway" : "trees.merge")}
        cancel={unreviewed ? t("reviews.merge.wait") : undefined}
        onConfirm={() => void merge()}
      />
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
  const runs = useRows("runs");
  const mayMerge = useMayMerge(task);
  const trees = all.filter((w) => w.task_id === task.id).sort((a, b) => b.generation - a.generation);
  if (trees.length === 0) return null;
  const ops = allOps.filter((o) => o.task_id === task.id).sort((a, b) => b.created_at - a.created_at);
  // A review under way does not keep a person from merging: it is given up.
  const free =
    !ops.some(isOpenOperation) && !runs.some((r) => r.thread_id === task.thread_id && isOpenRun(r) && !r.review_id);
  return (
    <Section title={t("trees.title", { n: trees.length })}>
      <ul className="flex flex-col divide-y divide-line">
        {trees.map((w) => (
          <TreeItem
            key={w.id}
            tree={w}
            ops={ops.filter((o) => o.worktree_id === w.id)}
            task={task}
            mergeable={mayMerge && free && w === trees[0]}
          />
        ))}
      </ul>
    </Section>
  );
}
