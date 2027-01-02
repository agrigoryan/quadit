// Beside a run that waits for its provider's usage limit: a button for each
// other provider that could go on with the work now. It is then chosen for
// the run's task or chat, until another is; or, ticked, it goes on every
// time that provider is at its limit, and the work is back with its own
// after. Which those are, the server says (engine.WaitsFor).

import { useState } from "react";
import { setChatModel } from "@/chats/actions";
import { useCan } from "@/data/access";
import { choiceOf } from "@/data/agent-models";
import { errorMessage } from "@/data/api";
import { useMe } from "@/data/selectors";
import { isChat, useThreadTaskOrChat } from "@/data/threads";
import { maySetWorkspaceAgents, setAtLimit, useWorkspaceAgents } from "@/data/workspace-agents";
import { programName } from "@/insights/agents/run-words";
import { t } from "@/lib/i18n";
import { setModel } from "@/tasks/actions";
import type { Program } from "@/types/core";
import type { Run, WaitsFor } from "@/types/runs";
import { Button } from "@/ui/button";
import { Checkbox, FormAlert } from "@/ui/form";
import { ProviderMark } from "@/ui/provider-mark";

export function GoOnWith({ run, waits }: { run: Run; waits: WaitsFor }) {
  const owner = useThreadTaskOrChat(run.thread_id);
  const can = useCan();
  const admin = maySetWorkspaceAgents(can, useMe());
  const workspace = useWorkspaceAgents();
  const [always, setAlways] = useState(false);
  const [refused, setRefused] = useState("");
  const { program, goes_on_with: others = [] } = waits;
  if (!program || others.length === 0 || !owner || !can.edit(owner.row.project_id)) return null;

  function goOn(other: Program) {
    setRefused("");
    if (always && workspace && program) {
      setAtLimit(workspace, program, other).catch((err: unknown) => setRefused(errorMessage(err)));
      return;
    }
    // The model chosen was of the other provider; the level holds as far as this one's takes it.
    const choice = { program: other, model: "", effort: choiceOf(owner?.row).effort };
    if (owner && isChat(owner)) setChatModel(owner.row, choice);
    else if (owner) setModel(owner.row, choice);
  }
  return (
    <span className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1.5">
      {others.map((other) => (
        <Button key={other} size="sm" className="max-md:h-9" onClick={() => goOn(other)}>
          <ProviderMark program={other} />
          {t("agents.goOnWith", { provider: programName(other) })}
        </Button>
      ))}
      {admin && workspace && (
        <Checkbox checked={always} onChange={setAlways}>
          <span className="text-xs text-ink-2">{t("agents.goOnAlways", { provider: programName(program) })}</span>
        </Checkbox>
      )}
      <FormAlert>{refused}</FormAlert>
    </span>
  );
}
