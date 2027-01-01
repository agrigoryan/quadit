// Everything under a task's header: title, description, properties, the
// sections, the timeline (the conversation, with agents' runs and questions
// in it). In the panel it is one column. On the task's own page, where
// there is the width for it, the properties stand at the side with the
// facts of the runs at work, and the description and timeline take the rest.

import { useRef, useState } from "react";
import { taskOwner } from "@/data/threads";
import { FileText, GitFork, Link2, ListTree, Paperclip } from "lucide-react";
import { AskQuestion } from "@/decisions/ask-question";
import { FromTheChat } from "@/chats/chat-tasks";
import { useCan } from "@/data/access";
import { useHotkeys } from "@/hooks/hotkeys";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import type { Task } from "@/types/core";
import { Attachments } from "@/detail/attachments";
import { useSubtasks, useTaskAttachments, useTaskLinks, useTaskRelations } from "@/detail/data";
import { Links } from "@/detail/links";
import { ImprovementNote } from "@/improve/improvement-note";
import { HandBack } from "@/detail/hand-back";
import { MentionedIn } from "@/detail/mentions";
import { Pages, useTaskPages } from "@/detail/pages";
import { Properties } from "@/detail/properties";
import { useTakeRelationKeys } from "@/detail/relation-keys";
import { type Adding, Relations } from "@/detail/relations";
import { Subtasks } from "@/detail/subtasks";
import { Timeline } from "@/detail/timeline";
import { RunsAside } from "@/detail/transcript/run-aside";
import { useFamilyKeys } from "@/detail/family-keys";
import { Description, EditableTitle } from "@/detail/title-description";
import { attachToTask, useUploads } from "@/detail/uploads";
import type { PendingUpload } from "@/ui/file-grid";
import { TaskTrees } from "@/detail/task-trees";
import { plainLinks, TaskWork } from "@/insights/task-work";
import { Button } from "@/ui/button";

/** Where the task is shown: the panel over a list, or its own page. */
export type TaskLayout = "panel" | "page";

type Extra = "subtasks" | "links" | "pages";
const NO_UPLOADS: PendingUpload[] = [];

interface Props {
  task: Task;
  /** "loading", "waiting" (for the server to be reachable), "ready", or what went wrong fetching the task's details. */
  status: string;
  layout: TaskLayout;
}

export function TaskBody({ task, status, layout }: Props) {
  const subtasks = useSubtasks(task.id);
  const relations = useTaskRelations(task.id);
  // Branches, commits and pull requests are drawn by TaskWork; Links keeps the plain addresses.
  const links = plainLinks(useTaskLinks(task.id));
  const pages = useTaskPages(task.id);
  const files = useTaskAttachments(task.thread_id);
  const pending = useUploads((s) => s.pending[task.id]) ?? NO_UPLOADS;
  const chooser = useRef<HTMLInputElement>(null);
  const can = useCan();
  // Sections with nothing in them stay out of the way until asked for.
  const [opened, setOpened] = useState<Partial<Record<Extra, boolean>>>({});
  const open = (name: Extra) => setOpened((o) => ({ ...o, [name]: true }));
  const close = (name: Extra) => setOpened((o) => ({ ...o, [name]: false }));
  // The form that adds a relation, while it is open: from its button, or from M then a letter, which opens its list of tasks too.
  const [relating, setRelating] = useState<Adding | null>(null);
  const relate = (type: Adding["type"], pick: boolean) => setRelating((r) => ({ type, pick, n: (r?.n ?? 0) + 1 }));

  const waiting = status === "waiting";
  const loading = status === "loading" || waiting;
  const failed = !loading && status !== "ready";
  const readOnly = !can.editTask(task);
  const page = layout === "page";
  const show = {
    subtasks: subtasks.length > 0 || !!opened.subtasks,
    relations: relations.length > 0 || relating !== null,
    links: links.length > 0 || !!opened.links,
    pages: pages.length > 0 || !!opened.pages,
    files: files.length > 0 || pending.length > 0,
  };
  const attach = () => chooser.current?.click();

  useFamilyKeys(task);
  useTakeRelationKeys((type) => relate(type, true), !readOnly);
  // Cmd+Shift+O: the caret in the box that adds a sub-task, the section shown first if it is not yet.
  const body = useRef<HTMLDivElement>(null);
  useHotkeys(
    {
      "mod+shift+o": (e) => {
        if (readOnly) return;
        e.preventDefault();
        const box = body.current?.querySelector<HTMLInputElement>("input[data-subtask-add]");
        if (box) box.focus();
        else open("subtasks"); // it takes the caret as it appears
      },
    },
    { layer: "panel", guardChords: true },
  );
  // oxlint-disable-next-line react/refs -- `attach` reads the ref when a button is pressed, not while drawing; the list only carries it to the button
  const adders = [
    { on: !show.subtasks, icon: ListTree, label: t("detail.add.subtask"), run: () => open("subtasks") },
    { on: !show.relations, icon: GitFork, label: t("detail.add.relation"), run: () => relate("blocks", false) },
    { on: !show.links, icon: Link2, label: t("detail.add.link"), run: () => open("links") },
    { on: !show.pages, icon: FileText, label: t("detail.add.page"), run: () => open("pages") },
    { on: !show.files, icon: Paperclip, label: t("detail.add.attach"), run: attach },
  ].filter((a) => a.on && !readOnly);

  return (
    <div ref={body} data-task-scroll className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
      <input
        ref={chooser}
        type="file"
        multiple
        hidden
        onChange={(e) => {
          attachToTask(task, [...(e.target.files ?? [])]);
          e.target.value = "";
        }}
      />
      {/* One column; on a wide page two, the properties in the second from top to bottom. */}
      <div
        className={cx(
          page &&
            "mx-auto max-w-[78rem] lg:grid lg:min-h-full lg:grid-cols-[minmax(0,1fr)_19rem] lg:grid-rows-[auto_1fr]",
        )}
      >
        <div className={cx("px-4 pt-4 pb-3 md:px-6", page && "lg:px-10 lg:pt-7 lg:pb-5")}>
          <EditableTitle task={task} large={page} />
          <Description task={task} loading={loading} />
          <ImprovementNote task={task} />
          <HandBack key={task.id} task={task} />
          {failed && (
            <p role="alert" className="mt-2 text-sm text-danger">
              {t("detail.loadFailed")}: {status}
            </p>
          )}
        </div>

        <div className={cx(page && "lg:col-start-2 lg:row-span-2 lg:row-start-1 lg:border-l lg:border-line")}>
          {/* The side stays in view as one piece (the properties alone would lie over the runs' part), scrolling in itself when taller than the page. */}
          <div
            className={cx(
              page && "lg:sticky lg:top-0 lg:max-h-[calc(100dvh-5.5rem)] lg:overflow-y-auto lg:overscroll-contain",
            )}
          >
            <FromTheChat task={task} />
            <Properties task={task} side={page} />
            {page && <RunsAside threadId={task.thread_id} />}
          </div>
        </div>

        <div className={cx(page && "lg:col-start-1 lg:px-4")}>
          {!readOnly && (
            <div className="flex flex-wrap gap-1 border-t border-line px-2.5 py-1.5 md:px-4.5">
              <AskQuestion task={task} />
              {adders.map((a) => (
                <Button key={a.label} variant="ghost" size="sm" className="max-md:h-9 max-md:px-2.5" onClick={a.run}>
                  <a.icon className="size-3.5" aria-hidden />
                  {a.label}
                </Button>
              ))}
            </div>
          )}

          {show.subtasks && (
            <Subtasks task={task} subtasks={subtasks} focusAdd={!!opened.subtasks && subtasks.length === 0} />
          )}
          {show.relations && (
            <Relations
              task={task}
              relations={relations}
              adding={relating}
              onAdd={() => relate("blocks", false)}
              onAddDone={() => setRelating(null)}
            />
          )}
          {show.links && (
            <Links task={task} links={links} startAdding={!!opened.links} onEmptyClose={() => close("links")} />
          )}
          {show.pages && (
            <Pages task={task} pages={pages} startAdding={!!opened.pages} onEmptyClose={() => close("pages")} />
          )}
          <TaskWork task={task} />
          <TaskTrees task={task} />
          {show.files && <Attachments task={task} files={files} pending={pending} onAttach={attach} />}
          <MentionedIn task={task} />

          <Timeline task={taskOwner(task)} loading={loading} waiting={waiting} />
        </div>
      </div>
    </div>
  );
}
