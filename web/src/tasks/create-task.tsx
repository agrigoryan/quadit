// The "new task" dialog (C): one task with its title, description and
// properties, or, on request, several at once (tasks/multi-create.tsx), or
// one for an agent from a prompt (tasks/prompt-task.tsx).
// Files (by the paperclip, a paste or a drop on the description) upload at
// once and links are added by their own form; the task is made with both.
// Like the title and description, they are the dialog's own: closing it
// drops them.

import { type FormEvent, useRef, useState } from "react";
import { Link2 } from "lucide-react";
import { choiceOf } from "@/data/agent-models";
import { errorMessage } from "@/data/api";
import { readyFiles, uploadWaiting, type WaitingFile } from "@/data/comment-files";
import { cx } from "@/lib/cx";
import { MOD } from "@/hooks/hotkeys";
import { t } from "@/lib/i18n";
import { sendOnModEnter } from "@/lib/mod-enter";
import { useCan } from "@/data/access";
import { getRow } from "@/data/selectors";
import { newId } from "@/lib/ids";
import { useTaskNav } from "@/nav/task-link";
import { AddLink, LinkChip, webAddress } from "@/detail/links";
import { toast } from "@/lib/toast";
import { ui } from "@/lib/ui-state";
import { createTask } from "@/tasks/actions";
import { CreateFields } from "@/tasks/create-fields";
import type { TaskFields } from "@/tasks/properties/property";
import type { NewTaskDraft } from "@/tasks/draft";
import { MultiCreateDialog } from "@/tasks/multi-create";
import { type PromptDraft, PromptTaskBox, useAgentsFor } from "@/tasks/prompt-task";
import { ProjectSelect } from "@/tasks/project-select";
import { presetOf } from "@/tasks/template-preset";
import { useTaskFields } from "@/tasks/use-task-fields";
import { Button } from "@/ui/button";
import { AttachButton, useDropFiles, WaitingFiles } from "@/ui/comment-files";
import { Dialog } from "@/ui/dialog";
import { Kbd } from "@/ui/kbd";
import { Markdown } from "@/ui/markdown";
import { MentionTextarea } from "@/ui/mention-textarea";
import { Radio, RadioGroup } from "@/ui/radio-group";

const NO_LINK = { url: "", title: "" };

/**
 * The "new task" dialog (C), for one task or, on request, for several at
 * once or for an agent from a prompt. The project picked, and what is
 * written in the prompt and for whom, are the dialog's: they stay as its
 * mode changes.
 */
export function CreateTaskDialog({ draft }: { draft: NewTaskDraft }) {
  const [mode, setMode] = useState<"one" | "many" | "prompt">(draft.many ? "many" : "one");
  const [projectId, setProjectId] = useState(draft.projectId);
  const [prompt, setPrompt] = useState<PromptDraft>({ text: "", agentId: null });
  const held = { ...draft, projectId };
  if (mode === "many") return <MultiCreateDialog draft={held} onSingle={() => setMode("one")} />;
  if (mode === "prompt")
    return (
      <PromptDialog
        draft={held}
        onProject={setProjectId}
        prompt={prompt}
        onPrompt={setPrompt}
        onSingle={() => setMode("one")}
      />
    );
  return (
    <SingleDialog
      draft={held}
      onProject={setProjectId}
      onMany={() => setMode("many")}
      onPrompt={() => setMode("prompt")}
    />
  );
}

interface PromptDialogProps {
  draft: NewTaskDraft;
  onProject: (id: string) => void;
  prompt: PromptDraft;
  onPrompt: (change: (prompt: PromptDraft) => PromptDraft) => void;
  onSingle: () => void;
}

/** A task for an agent from a prompt, in the project picked. */
function PromptDialog({ draft, onProject, prompt, onPrompt, onSingle }: PromptDialogProps) {
  const { projectId, project, changeProject } = useTaskFields(draft);
  const agents = useAgentsFor(project?.id);
  return (
    <Dialog open onOpenChange={(open) => !open && ui.closeNewTask()} title={t("prompt.title")} hideTitle size="md">
      <div className="flex flex-col gap-2.5">
        <div className="flex items-center gap-2">
          <ProjectSelect
            value={projectId}
            onPick={(id) => {
              changeProject(id);
              onProject(id);
            }}
          />
          <span className="text-xs text-ink-3 max-sm:hidden">{t("prompt.title")}</span>
          <Button variant="ghost" size="sm" className="ml-auto" onClick={onSingle}>
            {t("create.title")}
          </Button>
        </div>
        {agents.length === 0 ? (
          <p className="text-sm text-ink-2">{t("prompt.noAgents")}</p>
        ) : (
          <PromptTaskBox project={project} autoFocus onMade={ui.closeNewTask} draft={prompt} onDraft={onPrompt} />
        )}
      </div>
    </Dialog>
  );
}

/** One task. Cmd/Ctrl-Enter creates; "Create more" keeps it open for the next one. */
function SingleDialog({
  draft,
  onProject,
  onMany,
  onPrompt,
}: {
  draft: NewTaskDraft;
  onProject: (id: string) => void;
  onMany: () => void;
  onPrompt: () => void;
}) {
  const nav = useTaskNav();
  // Opened by someone who may change nothing, the dialog offers nothing to create.
  const readOnly = !useCan().write;
  const titleBox = useRef<HTMLInputElement>(null);
  const { projectId, project, fields, change: changeFields, changeProject } = useTaskFields(draft);
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [preview, setPreview] = useState(false);
  const [files, setFiles] = useState<WaitingFile[]>([]);
  const [links, setLinks] = useState<{ key: string; url: string; title?: string }[]>([]);
  const [addingLink, setAddingLink] = useState(false);
  /** What is typed in the link form, sent with the task if Create comes before Add. */
  const [typedLink, setTypedLink] = useState(NO_LINK);
  /** "Create more": the dialog stays for the next task. */
  const [more, setMore] = useState(false);
  /** What is missing, found before anything is sent: the project or the title. Editing either drops it. */
  const [error, setError] = useState("");

  function closeLinkForm() {
    setAddingLink(false);
    setTypedLink(NO_LINK);
  }

  const addFiles = (picked: File[]) => {
    if (!readOnly) uploadWaiting(picked, setFiles);
  };
  const { over, drop } = useDropFiles(addFiles);
  const ready = readyFiles(files);
  const uploading = ready.uploading;

  function change(patch: Partial<TaskFields>) {
    if (patch.templateId !== undefined && project) {
      // Picking a template fills what is still empty, so its effect is visible before creating.
      const template = getRow("templates", patch.templateId);
      if (template?.title && !title.trim()) setTitle(template.title);
      if (template?.description && !description.trim()) setDescription(template.description);
      patch = { ...presetOf(template, project, fields), ...patch };
    }
    changeFields(patch);
  }

  /**
   * The dialog closes, or empties for the next task, before the task is sent;
   * the toast that says it was made offers to open it.
   */
  async function submit(e?: FormEvent) {
    e?.preventDefault();
    if (readOnly) return;
    if (!project) return setError(t("create.noProject"));
    if (!title.trim()) {
      setError(t("create.needTitle"));
      titleBox.current?.focus();
      return;
    }
    // Create is off while files upload; Cmd/Ctrl-Enter is told why.
    if (uploading) return setError(t("create.waitForFiles"));
    const sentLinks = links.map(({ url, title: name }) => ({ url, title: name }));
    if (addingLink && (typedLink.url.trim() || typedLink.title.trim())) {
      if (!typedLink.url.trim()) return setError(t("create.linkNeedsAddress"));
      sentLinks.push({ url: webAddress(typedLink.url), title: typedLink.title.trim() || undefined });
    }
    setError("");
    const task = {
      projectId: project.id,
      title,
      description,
      ...fields,
      statusId: fields.statusId || undefined,
      assigneeId: fields.assigneeId || undefined,
      choice: choiceOf(fields),
      epicId: fields.epicId || undefined,
      parentId: fields.parentId || undefined,
      cycleId: draft.cycleId,
      dueOn: fields.dueOn || undefined,
      estimate: fields.estimate,
      templateId: fields.templateId || undefined,
      fileIds: ready.files.map((f) => f.id),
      links: sentLinks,
    };
    if (more) {
      setTitle("");
      setDescription("");
      setPreview(false);
      setFiles([]);
      setLinks([]);
      closeLinkForm();
      titleBox.current?.focus();
    } else ui.closeNewTask();
    try {
      const key = await createTask(task);
      toast.info(t("create.created", { key }), {
        label: t("create.open"),
        run: () => nav.peek(key),
      });
    } catch (err) {
      // A refusal is shown as a toast by mutate; anything else is said here.
      if (!(err instanceof Error && err.name === "ApiError")) toast.error(errorMessage(err));
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => !open && ui.closeNewTask()}
      title={t("create.title")}
      hideTitle
      size="md"
      footer={
        <>
          <div className="mr-auto flex items-center gap-1">
            {!readOnly && (
              <>
                <AttachButton size="sm" onFiles={addFiles} className="max-sm:size-10" />
                <Button
                  variant="ghost"
                  size="sm"
                  className="max-sm:h-10"
                  disabled={addingLink}
                  onClick={() => setAddingLink(true)}
                >
                  <Link2 className="size-3.5" aria-hidden />
                  {t("create.addLink")}
                </Button>
              </>
            )}
          </div>
          <label className="flex cursor-pointer items-center gap-2 text-xs text-ink-2 select-none">
            <input
              type="checkbox"
              checked={more}
              onChange={(e) => setMore(e.target.checked)}
              className="size-3.5 accent-(--accent)"
            />
            {t("create.more")}
          </label>
          <Button variant="ghost" onClick={ui.closeNewTask}>
            {t("common.cancel")}
          </Button>
          <Button
            variant="primary"
            disabled={readOnly || uploading}
            onClick={() => void submit()}
            className="max-sm:h-10 max-sm:px-4"
          >
            {uploading ? t("create.uploading") : t("create.submit")}
            <span className="max-sm:hidden">
              <Kbd onDark>{`${MOD} ↵`}</Kbd>
            </span>
          </Button>
        </>
      }
    >
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- keys typed in the form's fields bubble up to here; the form itself is not a control */}
      <form onSubmit={submit} onKeyDown={(e) => sendOnModEnter(e, submit)} className="flex flex-col gap-2.5">
        <div className="flex items-center gap-2">
          <ProjectSelect
            value={projectId}
            onPick={(id) => {
              changeProject(id);
              onProject(id);
              setError("");
            }}
          />
          <span className="text-xs text-ink-3 max-sm:hidden">{t("create.title")}</span>
          <Button variant="ghost" size="sm" className="ml-auto" onClick={onPrompt}>
            {t("prompt.open")}
          </Button>
          <Button variant="ghost" size="sm" onClick={onMany} aria-label={t("multi.open")}>
            <span className="max-sm:hidden">{t("multi.open")}</span>
            <span className="sm:hidden">{t("multi.openShort")}</span>
          </Button>
          <RadioGroup
            label={t("create.descriptionMode")}
            value={preview ? "preview" : "write"}
            onChange={(mode) => setPreview(mode === "preview")}
            className="flex rounded-md bg-sunken p-0.5 text-xs"
          >
            {(["write", "preview"] as const).map((mode) => (
              <Radio
                key={mode}
                value={mode}
                className={`h-5 rounded-sm px-2 font-medium ${preview === (mode === "preview") ? "bg-surface text-ink shadow-card" : "text-ink-2"}`}
              >
                {t(`create.${mode}`)}
              </Radio>
            ))}
          </RadioGroup>
        </div>
        <input
          ref={titleBox}
          autoFocus
          value={title}
          onChange={(e) => {
            setTitle(e.target.value);
            setError("");
          }}
          placeholder={t("create.titlePlaceholder")}
          aria-label={t("create.titlePlaceholder")}
          aria-invalid={!!error}
          className="w-full bg-transparent text-lg font-semibold tracking-tight outline-none"
        />
        <div {...drop} className={cx("-mx-1.5 min-h-24 rounded-md px-1.5", over && "ring-2 ring-accent/40")}>
          {preview ? (
            description.trim() ? (
              <Markdown text={description} by="shared" />
            ) : (
              <p className="text-sm text-ink-3">{t("create.descPlaceholder")}</p>
            )
          ) : (
            <MentionTextarea
              bare
              value={description}
              projectId={projectId}
              onChange={setDescription}
              onFiles={addFiles}
              placeholder={t("create.descPlaceholder")}
              aria-label={t("create.descPlaceholder")}
              className="min-h-24 text-sm leading-6"
            />
          )}
        </div>
        {(files.length > 0 || links.length > 0) && (
          <div className="flex flex-wrap items-center gap-1.5">
            <WaitingFiles files={files} onRemove={(key) => setFiles((list) => list.filter((f) => f.key !== key))} />
            {links.length > 0 && (
              <ul aria-label={t("detail.links")} className="flex flex-wrap gap-1.5">
                {links.map((link) => (
                  <LinkChip
                    key={link.key}
                    link={{ kind: "url", url: link.url, title: link.title }}
                    onRemove={() => setLinks((list) => list.filter((l) => l.key !== link.key))}
                  />
                ))}
              </ul>
            )}
          </div>
        )}
        {error && (
          <p role="alert" className="text-xs text-danger">
            {error}
          </p>
        )}
        {project && <CreateFields project={project} value={fields} onChange={change} onLeave={ui.closeNewTask} />}
      </form>
      {/* A form of its own, so it sits after the task's: forms do not nest. */}
      {addingLink && (
        <AddLink
          onAdd={(url, name) => setLinks((list) => [...list, { key: newId(), url, title: name }])}
          onDone={closeLinkForm}
          onTyped={setTypedLink}
        />
      )}
    </Dialog>
  );
}
