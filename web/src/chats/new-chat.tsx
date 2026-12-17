// A new chat, at /:ws/chats/new: its project (the last used, at first), its
// agent (the last used in that project; only agents with a program to
// start), and the first message with its files. Before it is sent, the line
// under the box says what starting it would do now (the one of a new task
// from a prompt): that no computer of the reader's serves the project, for
// one. Cmd/Ctrl+Enter, or Enter alone, starts it and opens it.

import { useState } from "react";
import { ChevronDown } from "lucide-react";
import { useNavigate } from "react-router";
import { createChat } from "@/chats/actions";
import { readLastChat } from "@/chats/data";
import { useCan } from "@/data/access";
import { errorMessage } from "@/data/api";
import { readyFiles, uploadWaiting, type WaitingFile } from "@/data/comment-files";
import { useMe, useMember, useProjects, useSlug } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { toast } from "@/lib/toast";
import { usePageTitle } from "@/lib/ui-state";
import { chatPath } from "@/nav/task-link";
import { OutlookLine, useAgentsFor } from "@/tasks/prompt-task";
import { ProjectSelect } from "@/tasks/project-select";
import { memberItems } from "@/tasks/property-picker";
import { Avatar } from "@/ui/avatar";
import { Button } from "@/ui/button";
import { AttachButton, useDropFiles, WaitingFiles } from "@/ui/comment-files";
import { MentionTextarea } from "@/ui/mention-textarea";
import { Picker } from "@/ui/picker";
import { cx } from "@/lib/cx";

export function NewChatPage() {
  usePageTitle(t("chats.newTitle"));
  const slug = useSlug();
  const navigate = useNavigate();
  const can = useCan();
  const me = useMe();
  const projects = useProjects().filter((p) => can.edit(p.id));
  const last = readLastChat();
  const [projectId, setProjectId] = useState<string>(() =>
    projects.some((p) => p.id === last.project) ? (last.project ?? "") : (projects[0]?.id ?? ""),
  );
  const project = projects.find((p) => p.id === projectId);
  const agents = useAgentsFor(project?.id);
  const [picked, setPicked] = useState<Record<string, string>>({});
  // The one picked in this project, else (at first only) the last used there, else the first. Once picked, or
  // once writing began, the agent stays: if it can no longer be given work here, sending is off and it says so,
  // never sending to another.
  const fallback = agents.find((a) => a.user_id === last.agents?.[projectId]) ?? agents[0];
  const chosen = picked[projectId];
  const agent = chosen ? agents.find((a) => a.user_id === chosen) : fallback;
  const gone = useMember(chosen && !agent ? chosen : undefined);
  const [text, setText] = useState("");
  const write = (next: string) => {
    if (!chosen && fallback && next.trim() !== "") setPicked((p) => ({ ...p, [projectId]: fallback.user_id }));
    setText(next);
  };
  const [files, setFiles] = useState<WaitingFile[]>([]);
  const [sending, setSending] = useState(false);
  const addFiles = (list: File[]) => uploadWaiting(list, setFiles);
  const { over, drop } = useDropFiles(addFiles);
  const ready = readyFiles(files);
  const handle = agent ? `@${agent.handle}` : "";
  const canSend = !!project && !!agent && text.trim() !== "" && !ready.uploading && !sending;

  async function send() {
    if (!canSend || !project || !agent) return;
    setSending(true);
    try {
      const key = await createChat({
        projectId: project.id,
        agentId: agent.user_id,
        message: text.trim(),
        files: ready.files,
      });
      if (key) void navigate(chatPath(slug, key));
    } catch (err) {
      // A refusal is shown as a toast by mutate; anything else is said here.
      if (!(err instanceof Error && err.name === "ApiError")) toast.error(errorMessage(err));
      setSending(false);
    }
  }

  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto flex max-w-2xl flex-col gap-3 px-4 pt-8 pb-10 md:px-6">
        <h1 className="text-lg font-semibold tracking-tight">{t("chats.newTitle")}</h1>
        <p className="text-sm text-ink-2">{t("chats.what")}</p>
        {me.kind === "agent" ? (
          <p className="text-sm text-ink-2">{t("chats.notForAgents")}</p>
        ) : projects.length === 0 ? (
          <p className="text-sm text-ink-2">{t("chats.noProjects")}</p>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-2">
              <ProjectSelect
                value={projectId}
                onPick={setProjectId}
                name={project ? `${t("chats.project")}: ${project.name}` : t("chats.project")}
              />
              {agents.length > 0 && (
                <Picker
                  label={t("chats.agent")}
                  placeholder={t("chats.agent")}
                  value={agent?.user_id ?? ""}
                  items={memberItems(agents, undefined)}
                  onPick={(id) => setPicked((p) => ({ ...p, [projectId]: id }))}
                >
                  <Button
                    size="sm"
                    className="min-w-0"
                    aria-label={agent ? `${t("chats.agent")}: ${handle}` : t("chats.pickAgent")}
                  >
                    {agent && <Avatar member={agent} size="xs" />}
                    <span className="truncate">
                      {agent ? t("chats.with", { agent: handle }) : t("chats.pickAgent")}
                    </span>
                    <ChevronDown className="size-3 shrink-0 text-ink-3" aria-hidden />
                  </Button>
                </Picker>
              )}
            </div>
            {agents.length === 0 && !gone ? (
              <p className="text-sm text-ink-2">{t("chats.noAgents")}</p>
            ) : (
              <div
                {...drop}
                className={cx(
                  "rounded-lg border bg-surface focus-within:border-accent focus-within:ring-2 focus-within:ring-accent/25",
                  over ? "border-accent ring-2 ring-accent/25" : "border-line-strong",
                )}
              >
                <MentionTextarea
                  bare
                  autoFocus
                  aria-label={t("chats.label", { agent: handle })}
                  placeholder={t("chats.placeholder", { agent: handle })}
                  value={text}
                  readOnly={sending}
                  projectId={projectId}
                  onChange={write}
                  // Enter alone starts it, as Cmd/Ctrl+Enter does; Shift+Enter is a new line.
                  submitOnEnter
                  onSubmit={() => void send()}
                  onFiles={addFiles}
                  className="block min-h-24 px-3 pt-2.5 pb-1 text-sm leading-[1.375rem]"
                />
                <WaitingFiles
                  files={files}
                  onRemove={(key) => setFiles((list) => list.filter((f) => f.key !== key))}
                  className="px-3 pb-1.5"
                />
                <div aria-live="polite" className="flex flex-col gap-0.5 px-3 pb-1 text-xs text-ink-2 empty:hidden">
                  {project && agent && <OutlookLine project={project} agent={agent} chat />}
                  {!agent && gone && (
                    <p role="alert" className="text-danger">
                      {t("chats.agentGone", { agent: `@${gone.handle}` })}
                    </p>
                  )}
                </div>
                <div className="flex items-center justify-end gap-1 px-1.5 pb-1.5">
                  <AttachButton size="sm" onFiles={addFiles} className="mr-auto max-md:size-9" />
                  <Button variant="primary" size="sm" disabled={!canSend} onClick={() => void send()}>
                    {t("chats.start")}
                  </Button>
                </div>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
}
