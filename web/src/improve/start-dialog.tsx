// "Improve something": a person says what should get better and which agent
// works on it. The agent then finds a way to measure it, on the
// improvement's own page, which this leads to.

import { useState } from "react";
import { useNavigate } from "react-router";
import { NOTHING_CHOSEN } from "@/data/agent-models";
import { useSlug } from "@/data/selectors";
import { startImproving } from "@/improve/data";
import { improvementPath } from "@/insights/paths";
import { t } from "@/lib/i18n";
import { AgentChoice, type AgentChosen } from "@/tasks/agent-choice";
import { titleFromPrompt, useAgentsFor } from "@/tasks/prompt-task";
import type { Project } from "@/types/core";
import { useFieldErrors } from "@/ui/form";
import { FormDialog } from "@/ui/form-dialog";
import { Textarea } from "@/ui/input";

export function StartDialog({ project, onClose }: { project: Project; onClose: () => void }) {
  const slug = useSlug();
  const navigate = useNavigate();
  const agents = useAgentsFor(project.id);
  const [text, setText] = useState("");
  const [chosen, setChosen] = useState<AgentChosen>({ agentId: agents[0]?.user_id ?? "", ...NOTHING_CHOSEN });
  const agent = agents.find((a) => a.user_id === chosen.agentId);
  const errors = useFieldErrors(["text"]);

  async function start() {
    const said = text.trim();
    const what = titleFromPrompt(said);
    const key = await startImproving({
      project: project.id,
      what,
      details: said === what ? "" : said,
      agent: chosen.agentId,
      program: chosen.program,
      model: chosen.model,
      effort: chosen.effort,
    });
    void navigate(improvementPath(slug, project.key, key));
  }

  return (
    <FormDialog
      title={t("improve.dialog.title")}
      description={t("improve.dialog.lead")}
      submit={t("improve.dialog.submit")}
      ready={text.trim() !== "" && !!agent}
      errors={errors}
      onSubmit={start}
      onClose={onClose}
    >
      <div className="rounded-lg border border-line-strong bg-surface focus-within:border-accent focus-within:ring-2 focus-within:ring-accent/25">
        <Textarea
          bare
          // oxlint-disable-next-line jsx-a11y/no-autofocus -- the dialog's one field
          autoFocus
          value={text}
          aria-label={t("improve.dialog.title")}
          placeholder={t("improve.dialog.placeholder")}
          onChange={(e) => setText(e.target.value)}
          className="block min-h-20 px-3 pt-2.5 pb-1 text-sm leading-[1.375rem]"
        />
        <div className="px-1.5 pb-1.5">
          <AgentChoice agents={agents} agent={agent} choice={chosen} onPick={setChosen} />
        </div>
      </div>
      <p className="text-xs text-ink-2">{t("improve.dialog.hint")}</p>
    </FormDialog>
  );
}
