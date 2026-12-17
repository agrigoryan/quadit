// A new task from a prompt: a box that reads "New task for @ada: …", the
// agent picked beside it, and under it what making the task would do now,
// as the server works it out before the task exists (GET
// /projects/KEY/run-outlook). Sending makes the task, titled by the first
// line of what was written (cut at a word to 80 characters), assigned to
// the agent, with the whole text as its first message (task.create
// `message`), and opens it. On a project's page, and in the "new task"
// dialog, which also picks the project.

import { useState } from "react";
import { Bot, ChevronDown } from "lucide-react";
import { mayBeGivenWork, useCan } from "@/data/access";
import { errorMessage } from "@/data/api";
import { useLive, useNow } from "@/data/live";
import { useMembers } from "@/data/selectors";
import { MOD } from "@/hooks/hotkeys";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { toast } from "@/lib/toast";
import { useTaskNav } from "@/nav/task-link";
import type { Member, Project } from "@/types/core";
import type { Outlook } from "@/types/runs";
import { outlookWords } from "@/detail/run-outlook";
import { createTask } from "@/tasks/actions";
import { memberItems } from "@/tasks/property-picker";
import { Avatar } from "@/ui/avatar";
import { Button } from "@/ui/button";
import { MentionTextarea } from "@/ui/mention-textarea";
import { Picker } from "@/ui/picker";
import { Tooltip } from "@/ui/tooltip";

/** How long a title made from a prompt may be. */
const TITLE_MOST = 80;

/**
 * A task's title from a prompt: its first line with words, cut at a word to
 * 80 characters (a first word longer than that is cut where it reaches 80).
 */
export function titleFromPrompt(text: string): string {
  const line =
    text
      .split(/\r?\n/)
      .find((l) => l.trim() !== "")
      ?.trim() ?? "";
  // Characters as a reader counts them: an emoji or an accented letter is one.
  const chars = Array.from(new Intl.Segmenter().segment(line), (part) => part.segment);
  if (chars.length <= TITLE_MOST) return line;
  const head = chars.slice(0, TITLE_MOST + 1).join("");
  const space = head.lastIndexOf(" ");
  return (space > 0 ? head.slice(0, space) : chars.slice(0, TITLE_MOST).join("")).trimEnd();
}

/** The agents a task in the project may be made for: present agents that may read it. */
export function useAgentsFor(projectId: string | undefined): Member[] {
  return useMembers().filter(
    (m) => m.kind === "agent" && !m.suspended_at && !m.removed_at && mayBeGivenWork(m, projectId),
  );
}

/** What making the task for the agent would do now, in words; nothing while the server has not said. */
function OutlookLine({ project, agent }: { project: Project; agent: Member }) {
  const now = useNow();
  // Read again as runs and members change, and on a beat: a computer coming or going is no event.
  const { data } = useLive<Outlook>(`/projects/${project.key}/run-outlook?agent=@${agent.handle}`, {
    only: ["run", "member", "project"],
    everyMs: 30_000,
  });
  const words = data ? outlookWords(data, agent, project.key, now) : "";
  if (!words) return null;
  return (
    <p className="flex items-start gap-1.5">
      <Bot className="mt-px size-3.5 shrink-0 text-ink-3" aria-hidden />
      {words}
    </p>
  );
}

interface Props {
  /** The project the task is made in; none yet, and nothing can be sent. */
  project: Project | undefined;
  /** The task was made and is opening. */
  onMade?: () => void;
  autoFocus?: boolean;
  className?: string;
}

/** The box, its agent picker and its outlook; nothing for someone who may not make a task there, or with no agent to make it for. */
export function PromptTaskBox({ project, onMade, autoFocus, className }: Props) {
  const nav = useTaskNav();
  const can = useCan();
  const agents = useAgentsFor(project?.id);
  const [picked, setPicked] = useState<string | null>(null);
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);
  // The one picked while it may still be given the task, else the first.
  const agent = (picked ? agents.find((a) => a.user_id === picked) : undefined) ?? agents[0];
  if (!agent || (project && !can.edit(project.id))) return null;
  const handle = `@${agent.handle}`;
  const canSend = !!project && text.trim() !== "" && !sending;

  async function send() {
    if (!canSend || !project) return;
    setSending(true);
    try {
      const key = await createTask({
        projectId: project.id,
        title: titleFromPrompt(text),
        assigneeId: agent?.user_id,
        message: text.trim(),
      });
      setText("");
      onMade?.();
      nav.peek(key);
    } catch (err) {
      // A refusal is shown as a toast by mutate; anything else is said here.
      if (!(err instanceof Error && err.name === "ApiError")) toast.error(errorMessage(err));
    } finally {
      setSending(false);
    }
  }

  return (
    <div
      className={cx(
        "rounded-lg border border-line-strong bg-surface focus-within:border-accent focus-within:ring-2 focus-within:ring-accent/25",
        className,
      )}
    >
      <MentionTextarea
        bare
        autoFocus={autoFocus}
        aria-label={t("prompt.label", { agent: handle })}
        placeholder={t("prompt.placeholder", { agent: handle })}
        value={text}
        projectId={project?.id ?? ""}
        onChange={setText}
        onSubmit={() => void send()}
        className="block min-h-16 px-3 pt-2.5 pb-1 text-sm leading-[1.375rem]"
      />
      <div aria-live="polite" className="flex flex-col gap-0.5 px-3 pb-1 text-xs text-ink-2 empty:hidden">
        {project && <OutlookLine project={project} agent={agent} />}
      </div>
      <div className="flex items-center gap-1 px-1.5 pb-1.5">
        <Picker
          label={t("prompt.agent")}
          placeholder={t("prompt.agent")}
          value={agent.user_id}
          items={memberItems(agents, undefined)}
          onPick={setPicked}
        >
          <Button variant="ghost" size="sm" className="mr-auto min-w-0 max-md:h-9">
            <Avatar member={agent} size="xs" />
            <span className="truncate">{t("prompt.for", { agent: handle })}</span>
            <ChevronDown className="size-3 shrink-0 text-ink-3" aria-hidden />
          </Button>
        </Picker>
        <Tooltip label={`${MOD} Enter`}>
          <Button variant="primary" size="sm" className="max-md:h-9" disabled={!canSend} onClick={() => void send()}>
            {t("prompt.send")}
          </Button>
        </Tooltip>
      </div>
    </div>
  );
}
