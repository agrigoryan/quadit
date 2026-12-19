// A new chat, at /:ws/chats/new, and a project's chats page while it has
// none (chats/chats-page.tsx), with the project named and fixed: the empty
// chat itself, no form. A question
// in the middle of the page, "What should we work on in [project]?", with
// the project picked inside it (the one asked for in the address, else the
// last chat's, else the first the reader may write), and the message box
// under it. In the box's footer the agent, by name with its program: those
// of the project that can run, the one picked for this draft first, else
// the last chat's agent in the project, else the first. Under the box a
// muted line says where it would run (chats/start-line.tsx). What is
// written, and the agent picked, is kept per project in this browser until
// the chat starts. Enter sends (Shift+Enter is a new line): the page turns
// into the chat at once (its message shown, its agent starting), the
// address moves to the chat with nothing reloaded, and the sidebar lists
// it as starting; a refusal puts the text back in the box with the
// server's words.

import { useEffect, useRef, useState } from "react";
import { ArrowUp, ChevronDown } from "lucide-react";
import { useNavigate, useSearchParams } from "react-router";
import { createChat, sendStandingChat } from "@/chats/actions";
import { readLastChat } from "@/chats/data";
import { clearNewDraft, keepNewDraft, readNewDraft } from "@/chats/new-draft";
import { StartLine } from "@/chats/start-line";
import { forgetStartingChat, notStartedChat, type StartingChat, startedChat, startingChat } from "@/chats/starting";
import type { Chat } from "@/types/chats";
import { StartingChatView } from "@/chats/starting-view";
import { useCan } from "@/data/access";
import { errorMessage } from "@/data/api";
import { readyFiles, uploadWaiting, type WaitingFile } from "@/data/comment-files";
import { useMe, useMember, useProjects, useSlug } from "@/data/selectors";
import { programName } from "@/insights/agents/run-words";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { newId } from "@/lib/ids";
import { usePageTitle } from "@/lib/ui-state";
import { chatPath } from "@/nav/task-link";
import { useAgentsFor } from "@/tasks/prompt-task";
import type { Member, Project } from "@/types/core";
import { Avatar } from "@/ui/avatar";
import { AttachButton, useDropFiles, WaitingFiles } from "@/ui/comment-files";
import { MentionTextarea } from "@/ui/mention-textarea";
import { Picker } from "@/ui/picker";
import { ProjectGlyph } from "@/ui/project-glyph";
import { Tooltip } from "@/ui/tooltip";

const NO_PROJECT = "__none__";

function projectPickerItems(projects: Project[]) {
  return [
    { id: NO_PROJECT, label: t("chats.noProject") },
    ...projects.map((p) => ({ id: p.id, label: p.name, icon: <ProjectGlyph project={p} />, hint: p.key })),
  ];
}

/** The project picked inside the question: its name, as a part of the sentence. */
function ProjectInSentence({
  projects,
  project,
  onPick,
}: {
  projects: Project[];
  project: Project | undefined;
  onPick: (id: string) => void;
}) {
  return (
    <Picker
      label={t("chats.project")}
      value={project?.id ?? NO_PROJECT}
      items={projectPickerItems(projects)}
      onPick={(id) => onPick(id === NO_PROJECT ? "" : id)}
    >
      <button
        type="button"
        // Named by the project it shows, read as a part of the question.
        className="inline-flex max-w-full items-center gap-1.5 rounded-md px-1.5 text-accent-text hover:bg-hover data-[state=open]:bg-hover"
      >
        {project && <ProjectGlyph project={project} />}
        <span className="truncate">{project?.name ?? t("chats.noProject")}</span>
        <ChevronDown className="size-4 shrink-0 opacity-70" aria-hidden />
      </button>
    </Picker>
  );
}

/** Compact project picker in the box's footer when "No project" is picked, so a project can be chosen again. */
function ProjectInFooter({ projects, onPick }: { projects: Project[]; onPick: (id: string) => void }) {
  return (
    <Picker
      label={t("chats.project")}
      value={NO_PROJECT}
      items={projectPickerItems(projects)}
      onPick={(id) => onPick(id === NO_PROJECT ? "" : id)}
    >
      <button
        type="button"
        aria-label={`${t("chats.project")}: ${t("chats.noProject")}`}
        className="flex h-8 min-w-0 items-center gap-1 rounded-full px-2 text-xs text-ink-3 hover:bg-hover hover:text-ink data-[state=open]:bg-hover max-md:h-9"
      >
        <span className="truncate">{t("chats.noProject")}</span>
        <ChevronDown className="size-3 shrink-0" aria-hidden />
      </button>
    </Picker>
  );
}

/** The agent, in the box's footer: by name, its program beside it. */
function AgentPicker({
  agents,
  agent,
  onPick,
}: {
  agents: Member[];
  agent: Member | undefined;
  onPick: (id: string) => void;
}) {
  return (
    <Picker
      label={t("chats.agent")}
      value={agent?.user_id}
      items={agents.map((m) => ({
        id: m.user_id,
        label: m.name,
        icon: <Avatar member={m} size="xs" />,
        hint: programName(m.program),
        keywords: `@${m.handle}`,
      }))}
      onPick={onPick}
    >
      <button
        type="button"
        aria-label={agent ? `${t("chats.agent")}: @${agent.handle}` : t("chats.pickAgent")}
        className="flex h-8 min-w-0 items-center gap-1.5 rounded-full px-2 text-xs text-ink-2 hover:bg-hover hover:text-ink data-[state=open]:bg-hover max-md:h-9"
      >
        {agent && <Avatar member={agent} size="xs" />}
        <span className="truncate font-medium text-ink">{agent?.name ?? t("chats.pickAgent")}</span>
        {agent && <span className="shrink-0 text-ink-3">{programName(agent.program)}</span>}
        <ChevronDown className="size-3 shrink-0 text-ink-3" aria-hidden />
      </button>
    </Picker>
  );
}

/** The project the page opens on: the one in the address, else the last chat's, else the first. */
function firstProject(projects: Project[], asked: string | null): string {
  if (asked === "none") return "";
  const byKey = asked ? projects.find((p) => p.key === asked.toUpperCase()) : undefined;
  if (byKey) return byKey.id;
  const last = readLastChat().project;
  if (last === "") return "";
  return projects.some((p) => p.id === last) ? (last ?? "") : (projects[0]?.id ?? "");
}

/** The page at /:ws/chats/new: a project asked for (?project=KEY), and an agent (?agent=handle). */
export function NewChatPage() {
  usePageTitle(t("chats.newTitle"));
  const [params] = useSearchParams();
  return <NewChat askedProject={params.get("project")} askedAgent={params.get("agent")} />;
}

interface NewChatProps {
  /** The project's key to start in; else the last chat's, else the first. */
  askedProject?: string | null;
  /** An agent's handle to start with ("New chat with @ada"), if it can run in that project. */
  askedAgent?: string | null;
  /** The project is the page's (a project's own chats): named, not picked. */
  fixed?: boolean;
  /** The agent is the page's (an agent's own page): named, not picked; the draft is kept for it apart. */
  agent?: Member;
  /** Sends to the person's one standing chat with this agent (C18h): no project picker. */
  standing?: boolean;
  /** The existing standing chat, when already present in the copy (used for run-outlook and sidebar state). */
  standingChat?: Chat;
  /** Laid out in a page among other parts (an agent's page), not as a page of its own, and takes no focus. */
  inline?: boolean;
}

/** The plain agent in the box's footer, where it is the page's: by name, with its program. */
function FixedAgent({ agent }: { agent: Member }) {
  return (
    <span className="flex h-8 min-w-0 items-center gap-1.5 px-2 text-xs text-ink-2">
      <Avatar member={agent} size="xs" />
      <span className="truncate font-medium text-ink">{agent.name}</span>
      <span className="shrink-0 text-ink-3">{programName(agent.program)}</span>
    </span>
  );
}

/** The empty chat: the question, the box, the agent, and where it would run. */
export function NewChat({
  askedProject = null,
  askedAgent: askedHandle = null,
  fixed = false,
  agent: fixedAgent,
  standing = false,
  standingChat,
  inline = false,
}: NewChatProps) {
  const slug = useSlug();
  const navigate = useNavigate();
  const can = useCan();
  const me = useMe();
  const projects = useProjects().filter((p) => can.edit(p.id));
  const [projectId, setProjectId] = useState(() => (standing ? "" : firstProject(projects, askedProject)));
  const project = standing ? undefined : projects.find((p) => p.id === projectId);
  const missingProject = !standing && projectId !== "" && !project;
  const agents = useAgentsFor(project?.id);
  // Kept per project; projectless and standing drafts are scoped to workspace + starter so they never leak across workspaces.
  const draftKey = (id: string) => {
    const scope = standing ? `${slug}:${me.user_id}:standing` : id || `${slug}:${me.user_id}:none`;
    return fixedAgent ? `${scope}:${fixedAgent.user_id}` : scope;
  };
  const [draft, setDraft] = useState(() => readNewDraft(draftKey(projectId)));
  // An agent asked for in the address ("New chat with @ada"), for the project it opened on.
  const [asked] = useState(() => askedHandle?.replace(/^@/, ""));
  const askedAgent = agents.find((a) => a.handle === asked);
  const last = readLastChat().agents?.[projectId];
  const agent = fixedAgent
    ? agents.find((a) => a.user_id === fixedAgent.user_id)
    : (agents.find((a) => a.user_id === draft.agentId) ??
      askedAgent ??
      agents.find((a) => a.user_id === last) ??
      agents[0]);
  // Picked for this draft, and no longer one that can run here: sending is off and it says so.
  const gone = useMember(
    !fixedAgent && draft.agentId && !agents.some((a) => a.user_id === draft.agentId) ? draft.agentId : undefined,
  );
  // The page's agent, and it cannot be given work in the project picked.
  const notHere = !!fixedAgent && !!project && !agent;
  const [files, setFiles] = useState<WaitingFile[]>([]);
  const [sending, setSending] = useState<StartingChat | null>(null);
  const [refused, setRefused] = useState("");
  const addFiles = (list: File[]) => uploadWaiting(list, setFiles);
  const { over, drop } = useDropFiles(addFiles);
  const ready = readyFiles(files);
  const box = useRef<HTMLTextAreaElement>(null);
  const chosen = gone ? undefined : agent;
  const canSend =
    (!fixed || !!project) && !missingProject && !!chosen && draft.text.trim() !== "" && !ready.uploading && !sending;

  // Kept as it is written, per project (or workspace+user standing/none).
  useEffect(() => {
    const scope = standing ? `${slug}:${me.user_id}:standing` : projectId || `${slug}:${me.user_id}:none`;
    keepNewDraft(fixedAgent ? `${scope}:${fixedAgent.user_id}` : scope, draft);
  }, [projectId, draft, fixedAgent, standing, slug, me.user_id]);

  const pickProject = (id: string) => {
    setProjectId(id);
    setDraft(readNewDraft(draftKey(id)));
    setRefused("");
    box.current?.focus();
  };

  async function send() {
    if (!canSend || !chosen) return;
    if ((fixed && !project) || missingProject) return;
    const pid = standing ? "" : (project?.id ?? "");
    const starting: StartingChat = {
      id: newId(),
      projectId: pid,
      agentId: chosen.user_id,
      message: draft.text.trim(),
      at: Date.now(),
    };
    const trackPending = !(standing && standingChat);
    setRefused("");
    setSending(starting);
    if (trackPending) startingChat(starting);
    try {
      let key = "";
      let reused = false;
      if (standing) {
        const res = await sendStandingChat({
          id: starting.id,
          agentId: chosen.user_id,
          message: starting.message,
          files: ready.files,
        });
        key = res.key;
        reused = !!res.ref && res.ref !== starting.id;
      } else {
        key = await createChat({ ...starting, files: ready.files });
      }
      clearNewDraft(draftKey(pid));
      if (trackPending) {
        if (reused) forgetStartingChat(starting.id);
        else startedChat(starting.id, key);
      }
      // The chat's page takes over showing it starting, until its row arrives: nothing reloads.
      void navigate(chatPath(slug, key), {
        replace: true,
        state: trackPending && !reused ? { starting: starting.id } : undefined,
      });
    } catch (err) {
      if (trackPending) notStartedChat(starting.id);
      setSending(null);
      setRefused(errorMessage(err));
    }
  }

  // As a page, it turns into the chat at once; among other parts, the chat's page takes over as it opens.
  if (sending && !inline) return <StartingChatView chat={sending} />;

  const unusable =
    me.kind === "agent"
      ? t("chats.notForAgents")
      : !can.write
        ? t("chats.readOnly")
        : fixed && !project
          ? t("chats.noProjects")
          : "";

  return (
    <div {...drop} className={inline ? "flex flex-col" : "flex h-full flex-col overflow-y-auto"}>
      <div
        className={cx(
          "flex w-full max-w-3xl flex-col px-4 md:px-6",
          inline ? "mx-auto gap-4 py-6" : "m-auto gap-5 py-10",
        )}
      >
        <h2
          className={cx(
            "flex flex-wrap items-center justify-center gap-x-1.5 text-center font-semibold tracking-tight",
            inline ? "text-xl" : "text-2xl",
          )}
        >
          <span>
            {fixedAgent ? t("chats.hero.questionFor", { agent: fixedAgent.name }) : t("chats.hero.question")}
            {!project && "?"}
          </span>
          {project && (
            <>
              {" "}
              <span className="inline-flex min-w-0 items-center gap-1">
                {t("chats.hero.in")}{" "}
                {fixed ? (
                  <span className="inline-flex min-w-0 items-center gap-1.5 px-1.5 text-accent-text">
                    <ProjectGlyph project={project} />
                    <span className="truncate">{project.name}</span>
                  </span>
                ) : (
                  <ProjectInSentence projects={projects} project={project} onPick={pickProject} />
                )}
              </span>
              {/* Against the project: back over the heading's gap and the project's padding (and a picker's chevron). */}
              <span className={fixed ? "-ml-3" : "-ml-2.5"}>?</span>
            </>
          )}
        </h2>
        {unusable ? (
          <p className="text-center text-sm text-ink-2">{unusable}</p>
        ) : (
          <>
            <div
              className={cx(
                "rounded-2xl border bg-surface shadow-sm transition-colors focus-within:border-accent focus-within:ring-2 focus-within:ring-accent/25",
                over ? "border-accent ring-2 ring-accent/25" : "border-line-strong",
              )}
            >
              <MentionTextarea
                ref={box}
                bare
                autoFocus={!inline}
                aria-label={t("chats.label", { agent: chosen ? `@${chosen.handle}` : "" })}
                placeholder={t("chats.placeholder", { agent: chosen ? `@${chosen.handle}` : t("common.agent") })}
                value={draft.text}
                projectId={projectId}
                // Written to an agent, it stays theirs: another is never put in its place under the reader's hands.
                onChange={(text) => setDraft((d) => ({ ...d, text, agentId: d.agentId ?? chosen?.user_id }))}
                // Enter alone starts it, as Cmd/Ctrl+Enter does; Shift+Enter is a new line.
                submitOnEnter
                onSubmit={() => void send()}
                onFiles={addFiles}
                className="block max-h-[40dvh] min-h-24 overflow-y-auto! px-4 pt-3 pb-1 text-[0.9375rem] leading-6"
              />
              <WaitingFiles
                files={files}
                onRemove={(key) => setFiles((list) => list.filter((f) => f.key !== key))}
                className="px-4 pb-1.5"
              />
              <div className="flex items-center gap-1 px-2 pb-2">
                {fixedAgent ? (
                  <FixedAgent agent={fixedAgent} />
                ) : (
                  <AgentPicker
                    agents={agents}
                    agent={chosen}
                    onPick={(id) => setDraft((d) => ({ ...d, agentId: id }))}
                  />
                )}
                {!fixed && !standing && !project && projects.length > 0 && (
                  <ProjectInFooter projects={projects} onPick={pickProject} />
                )}
                <span className="flex-1" />
                <AttachButton size="sm" onFiles={addFiles} className="max-md:size-9" />
                <Tooltip label={t("chats.start")} hint="Enter">
                  <button
                    type="button"
                    aria-label={t("chats.start")}
                    disabled={!canSend}
                    onClick={() => void send()}
                    className={cx(
                      "flex size-8 shrink-0 items-center justify-center rounded-full transition-colors max-md:size-9",
                      canSend ? "bg-accent text-accent-ink hover:bg-accent-hover" : "bg-sunken text-ink-3",
                    )}
                  >
                    <ArrowUp className="size-4" aria-hidden />
                  </button>
                </Tooltip>
              </div>
            </div>
            <div aria-live="polite" className="flex flex-col gap-0.5 px-4 text-xs text-ink-2 empty:hidden">
              {refused && (
                <p role="alert" className="text-danger">
                  {t("chats.refused", { why: refused })}
                </p>
              )}
              {!chosen && gone && (
                <p role="alert" className="text-danger">
                  {t("chats.agentGone", { agent: `@${gone.handle}` })}
                </p>
              )}
              {notHere && fixedAgent && (
                <p role="alert" className="text-danger">
                  {t("chats.agentNotHere", { agent: `@${fixedAgent.handle}` })}
                </p>
              )}
              {!fixedAgent && !chosen && !gone && agents.length === 0 && <p>{t("chats.noAgents")}</p>}
              {chosen && <StartLine project={project} chat={standingChat} agent={chosen} />}
            </div>
          </>
        )}
      </div>
    </div>
  );
}
