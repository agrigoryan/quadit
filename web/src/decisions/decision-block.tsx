// One decision of a task: the question and its files, who asked whom, the
// options side by side with their pick buttons, and the answer once it is in.
// When the question is asked of the viewer, this is where the highlighter goes.

import { useMemo, useRef, useState } from "react";
import { CircleSlash, Columns3, X } from "lucide-react";
import { cx } from "@/lib/cx";
import { isMedia } from "@/data/files";
import { useHotkeys } from "@/hooks/hotkeys";
import { t } from "@/lib/i18n";
import { useThreadTaskOrChat } from "@/data/threads";
import type { Decision, DecisionOption } from "@/types/core";
import { DecisionMentions } from "@/detail/mentions";
import { Button, IconButton } from "@/ui/button";
import { Input } from "@/ui/input";
import { Markdown } from "@/ui/markdown";
import { closeDecision, deleteDecision, markUnclear, pick } from "@/decisions/actions";
import type { CompareProps } from "@/decisions/compare-state";
import { CompareView } from "@/decisions/compare-view";
import { EditDecisionDialog } from "@/decisions/edit-decision-dialog";
import {
  mediaAspect,
  nameOf,
  type OptionFiles,
  optionsOf,
  pairUp,
  useMemberName,
  useAnswerer,
  useOpenThreads,
  useOptionFiles,
  useQuestionFiles,
  useViewer,
} from "@/decisions/data";
import {
  ApprovalAction,
  ApprovalControls,
  DecisionHeader,
  DecisionResult,
  UnclearNote,
} from "@/decisions/decision-meta";
import { NoteDialog, type NotePrompt } from "@/decisions/note-dialog";
import { askedGoal } from "@/goals/data";
import { GoalAnswer } from "@/goals/goal-answer";
import { PromiseList } from "@/goals/promise-list";
import { MergeApproval } from "@/decisions/merge-approval";
import { OptionCard } from "@/decisions/option-card";
import { QuestionFiles } from "@/decisions/question-files";
import { ThreadBody, ThreadToggle } from "@/decisions/thread";

/** Opens the line that says a question is no longer needed: quiet, beside the ways to answer. */
function CloseButton({ onClick }: { onClick: () => void }) {
  return (
    <Button variant="ghost" className="max-sm:h-10" onClick={onClick}>
      <CircleSlash className="size-3.5" aria-hidden />
      {t("decision.close")}
    </Button>
  );
}

/** The question is no longer needed: an optional line saying why, in place. Enter says so, Escape leaves it. */
function CloseForm({ onClose, onCancel }: { onClose: (note: string) => void; onCancel: () => void }) {
  const [note, setNote] = useState("");
  return (
    <form
      className="mt-2 flex flex-wrap items-center gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        onClose(note);
      }}
    >
      <Input
        autoFocus
        value={note}
        onChange={(e) => setNote(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== "Escape") return;
          e.stopPropagation();
          onCancel();
        }}
        placeholder={t("decision.close.label")}
        aria-label={t("decision.close.label")}
        className="min-w-0 flex-1 basis-56 max-sm:h-10 max-sm:basis-full max-sm:text-base"
      />
      <Button type="submit" className="max-sm:h-10">
        {t("decision.close.submit")}
      </Button>
      <Button variant="ghost" className="max-sm:h-10" onClick={onCancel}>
        {t("common.cancel")}
      </Button>
    </form>
  );
}

/** Splits each option's files into what can be looked at (before and after pictures joined into pairs) and everything else. */
function splitFiles(files: OptionFiles): { media: OptionFiles; docs: OptionFiles } {
  const media: OptionFiles = {};
  const docs: OptionFiles = {};
  for (const [id, list] of Object.entries(files)) {
    media[id] = pairUp(list.filter(isMedia));
    docs[id] = list.filter((f) => !isMedia(f));
  }
  return { media, docs };
}

interface Props {
  decision: Decision;
  /** D answers this one: it opens side by side when its options have pictures, else the focus goes to its first answer. */
  answerKey?: boolean;
}

/** A decision of the task or chat: a merge approval is its own card (decisions/merge-approval.tsx). */
export function DecisionBlock({ decision, answerKey = false }: Props) {
  if (decision.kind === "merge") return <MergeApproval decision={decision} answerKey={answerKey} />;
  return <AskedDecision decision={decision} answerKey={answerKey} />;
}

function AskedDecision({ decision, answerKey = false }: Props) {
  const goal = useMemo(() => askedGoal(decision), [decision]);
  const reader = useViewer(decision);
  // A goal is asked as the list it was proposed with: another list is another question.
  const viewer = goal ? { ...reader, canEdit: false, canReopen: false } : reader;
  const options = optionsOf(decision);
  const files = useOptionFiles(decision);
  const questionFiles = useQuestionFiles(decision);
  const { media, docs } = useMemo(() => splitFiles(files), [files]);
  const allMedia = options.flatMap((o) => media[o.id] ?? []);
  const aspect = allMedia.length > 0 ? mediaAspect(allMedia) : null;
  const askedName = useMemberName(decision.asked_id, t("common.someone"));
  const answererName = useMemberName(decision.decided_by, t("common.someone"));

  const [prompt, setPrompt] = useState<NotePrompt | null>(null);
  const [compare, setCompare] = useState<CompareProps["start"] | null>(null);
  const sideBySide = () => setCompare({ option: 0, file: 0, layout: "side-by-side" });
  const said = useOpenThreads(decision);
  /** The option whose comments are open under the cards: as chosen, until then the one something was said on. */
  const [chosenThread, setThreadOf] = useState<string | null | undefined>();
  // Stays on the option it opened on: a comment on another one must not take away what is being written.
  const [openedOn, setOpenedOn] = useState(said.option);
  if (!openedOn && said.option) setOpenedOn(said.option);
  const threadOf = chosenThread === undefined ? said.option && openedOn : chosenThread;
  /** The question's own comments, open: as chosen, until then when there are any. */
  const [chosenTalk, setTalk] = useState<boolean | undefined>();
  const talk = chosenTalk ?? said.question;
  // An agent's, asked of the reader: a comment asks something back.
  const answerer = useAnswerer(decision);
  const askBack = viewer.mine && answerer?.kind === "agent" ? t("decision.askBack") : undefined;
  const [editing, setEditing] = useState(false);

  const open = decision.state === "open";
  // A question no longer needed reads as history: what was asked and why it was closed, not its options.
  const closed = decision.state === "not_needed";
  const [closing, setClosing] = useState(false);
  const choice = decision.kind === "choice";
  const thread = options.find((o) => o.id === threadOf);
  const article = useRef<HTMLElement>(null);

  useHotkeys(
    {
      d: (e) => {
        e.preventDefault();
        if (allMedia.length > 0) sideBySide();
        else article.current?.querySelector<HTMLElement>("[data-answer]")?.focus();
      },
    },
    { layer: "panel", enabled: answerKey },
  );

  function answer(optionId: string) {
    pick(decision, { option: optionId });
    setCompare(null);
  }

  function askChanges(option: DecisionOption) {
    setPrompt({
      title: t("decision.changes.title", { label: option.label }),
      label: t("decision.changes.label"),
      required: t("decision.changes.required"),
      submit: t("decision.changes.submit"),
      tone: viewer.mine ? "move" : "primary",
      onSubmit: (note) => {
        pick(decision, { option: option.id, outcome: "with_changes", note });
        setCompare(null);
      },
    });
  }

  function askNone() {
    setPrompt({
      title: t("decision.none.title"),
      description: t("decision.none.description"),
      label: t("decision.none.label"),
      submit: t("decision.none.submit"),
      onSubmit: (note) => {
        pick(decision, { outcome: "none", note });
        setCompare(null);
      },
    });
  }

  function askGoalChanges() {
    setPrompt({
      title: t("goals.askChanges.title"),
      label: t("goals.askChanges.label"),
      required: t("goals.askChanges.required"),
      submit: t("goals.askChanges.submit"),
      tone: viewer.mine ? "move" : "primary",
      onSubmit: (note) => pick(decision, { outcome: "declined", note }),
    });
  }

  function askUnclear() {
    setPrompt({
      title: t("decision.unclear.title"),
      description: t("decision.unclear.description", { name: answererName }),
      label: t("decision.unclear.label"),
      required: t("decision.unclear.required"),
      submit: t("decision.unclear.submit"),
      onSubmit: (note) => markUnclear(decision, note),
    });
  }

  function askDelete() {
    setPrompt({
      title: t("decision.delete.title"),
      description: t("decision.delete.description"),
      submit: t("decision.delete"),
      tone: "danger",
      onSubmit: () => deleteDecision(decision),
    });
  }

  return (
    <article
      ref={article}
      id={`decision-${decision.id}`}
      aria-label={decision.question}
      className="@container relative pl-4 max-sm:pl-3.5"
    >
      <span
        aria-hidden
        className={cx(
          "absolute inset-y-0 left-0 w-1 rounded-full",
          viewer.mine ? "bg-move" : open ? "bg-line-strong" : "bg-line",
        )}
      />
      <DecisionHeader decision={decision} viewer={viewer} onEdit={() => setEditing(true)} onDelete={askDelete} />
      <h3 className="mt-1.5 text-lg leading-snug font-semibold tracking-tight text-balance">{decision.question}</h3>
      {goal && (
        <div className="mt-1.5">
          <PromiseList promises={goal.promises} leftOut={goal.leftOut} aside={(p) => p.proof} />
        </div>
      )}
      {!goal && decision.details && <Markdown text={decision.details} by="shared" className="mt-1.5 text-ink-2" />}
      <QuestionFiles files={questionFiles} />
      {!choice && !goal && <ApprovalAction decision={decision} />}
      <UnclearNote decision={decision} viewer={viewer} />
      <DecisionResult decision={decision} viewer={viewer} onUnclear={askUnclear} />

      {open && viewer.isAsker && (
        <p className="mt-2 text-sm text-ink-2">
          {decision.asked_id ? t("decision.waiting", { name: askedName }) : t("decision.waitingAnyone")}
        </p>
      )}
      {viewer.canAnswer && decision.asked_id && !viewer.mine && (
        <p className="mt-2 text-sm text-ink-2">{t("decision.askedOf", { name: askedName })}</p>
      )}

      {choice && options.length > 0 && !closed && (
        <div
          className={cx(
            "mt-3 flex gap-3 max-sm:snap-x max-sm:snap-mandatory max-sm:overflow-x-auto max-sm:p-px sm:grid",
            options.length === 2 || options.length === 4 ? "grid-cols-2" : "@max-lg:grid-cols-2 @lg:grid-cols-3",
          )}
        >
          {options.map((option) => (
            <OptionCard
              key={option.id}
              decision={decision}
              option={option}
              media={media[option.id] ?? []}
              docs={docs[option.id] ?? []}
              aspect={aspect}
              viewer={viewer}
              onOpen={(file) => setCompare({ option: options.indexOf(option), file, layout: "one" })}
              onPick={() => answer(option.id)}
              onPickWithChanges={() => askChanges(option)}
              threadOpen={threadOf === option.id}
              onToggleThread={() => setThreadOf(threadOf === option.id ? null : option.id)}
            />
          ))}
        </div>
      )}

      {thread && (
        <section
          aria-label={t("decision.commentsOn", { label: thread.label })}
          className="mt-2 rounded-lg border border-line p-3"
        >
          <div className="mb-2 flex h-6 items-center justify-between gap-2">
            <h4 className="min-w-0 truncate text-xs font-medium text-ink-2">
              {t("decision.commentsOn", { label: thread.label })}
            </h4>
            <IconButton
              label={t("decision.hideComments")}
              size="sm"
              className="max-sm:size-9!"
              onClick={() => setThreadOf(null)}
            >
              <X className="size-4" />
            </IconButton>
          </div>
          <ThreadBody
            key={thread.id}
            decision={decision}
            optionId={thread.id}
            readOnly={!viewer.canComment}
            autoFocus={chosenThread !== undefined}
            placeholder={t("decision.commentOn", { label: thread.label })}
          />
        </section>
      )}

      {choice ? (
        <div className="mt-2 flex flex-wrap items-center gap-x-1 gap-y-1.5">
          {viewer.canAnswer && (
            <Button className="mr-1 max-sm:h-10" onClick={askNone}>
              {t("decision.none")}
            </Button>
          )}
          {viewer.canClose && !closing && <CloseButton onClick={() => setClosing(true)} />}
          {allMedia.length > 0 && !closed && (
            <Button variant="ghost" className={cx("max-sm:h-10", !viewer.canAnswer && "-ml-2")} onClick={sideBySide}>
              <Columns3 className="size-4" aria-hidden />
              {t("decision.compare")}
            </Button>
          )}
          <span className="flex-1" />
          <ThreadToggle decision={decision} open={talk} onToggle={() => setTalk(!talk)} label={askBack} />
        </div>
      ) : (
        <>
          {viewer.canAnswer &&
            (goal ? (
              <GoalAnswer decision={decision} goal={goal} viewer={viewer} onAskChanges={askGoalChanges} />
            ) : (
              <ApprovalControls decision={decision} viewer={viewer} />
            ))}
          <div className="mt-1.5 -ml-1.5 flex flex-wrap items-center gap-1">
            <ThreadToggle decision={decision} open={talk} onToggle={() => setTalk(!talk)} label={askBack} />
            {viewer.canClose && !closing && <CloseButton onClick={() => setClosing(true)} />}
          </div>
        </>
      )}
      {closing && (
        <CloseForm
          onCancel={() => setClosing(false)}
          onClose={(note) => {
            closeDecision(decision, note);
            setClosing(false);
          }}
        />
      )}
      {talk && (
        <ThreadBody
          decision={decision}
          readOnly={!viewer.canComment}
          autoFocus={chosenTalk}
          placeholder={
            askBack ? t("decision.askBackOf", { name: nameOf(answerer, "") }) : t("decision.commentOnQuestion")
          }
          className="mt-1.5"
        />
      )}
      <DecisionMentions taskId={useThreadTaskOrChat(decision.thread_id)?.row.id ?? ""} decisionId={decision.id} />

      {prompt && <NoteDialog prompt={prompt} onClose={() => setPrompt(null)} />}
      {editing && <EditDecisionDialog decision={decision} onClose={() => setEditing(false)} />}
      {compare && (
        <CompareView
          decision={decision}
          options={options}
          media={media}
          viewer={viewer}
          start={compare}
          onClose={() => setCompare(null)}
          onPick={answer}
          onPickWithChanges={askChanges}
          onNone={askNone}
        />
      )}
    </article>
  );
}
