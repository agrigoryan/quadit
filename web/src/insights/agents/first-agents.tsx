// On a new install, at the top of My work: the programs agents work with,
// which of them are ready, and a sign-in for those that are not. For an
// install admin, who can get them ready; until the workspace has a project
// and a program that works, or they put it away.

import { useState } from "react";
import { Bot } from "lucide-react";
import { Link } from "react-router";
import { useChangeAgents } from "@/admin/agents-data";
import { useSession } from "@/auth/session";
import { errorMessage } from "@/data/api";
import { programState, useAgentsHost } from "@/data/agents-host";
import { useProjects } from "@/data/selectors";
import { OwnSignInNote, ProgramBadge, ProgramWayOut } from "@/insights/agents/sign-in";
import { programName } from "@/insights/agents/run-words";
import { readAgain } from "@/insights/agents/use-sign-in";
import { t } from "@/lib/i18n";
import { keep, readKept } from "@/lib/kept";
import type { Program } from "@/types/core";
import { Button } from "@/ui/button";
import { FormAlert } from "@/ui/form";

const PROGRAMS: readonly Program[] = ["claude", "codex", "agy"];
const AWAY = "quadit:first-agents-away";

export function FirstAgents() {
  const installAdmin = useSession((s) => !!s.user?.is_admin);
  const [away, setAway] = useState(() => readKept(AWAY, false));
  return installAdmin && !away ? (
    <Programs
      onAway={() => {
        keep(AWAY, true);
        setAway(true);
      }}
    />
  ) : null;
}

function Programs({ onAway }: { onAway: () => void }) {
  const host = useAgentsHost(PROGRAMS);
  const first = useProjects().length === 0;
  const change = useChangeAgents();
  const states = PROGRAMS.flatMap((program) => {
    const state = programState(host, program);
    return state ? [{ program, state }] : [];
  });
  const ready = states.some(({ state }) => state === "ready");
  if (states.length === 0 || (!first && ready)) return null;
  return (
    <section aria-labelledby="first-agents" className="border-b border-line bg-sunken px-4 py-4">
      <div className="flex flex-wrap items-start gap-x-4 gap-y-3">
        <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-press text-ink-2">
          <Bot className="size-5" aria-hidden />
        </span>
        <div className="flex min-w-0 flex-1 basis-56 flex-col gap-2">
          <div>
            <h2 id="first-agents" className="text-base font-semibold">
              {t("agents.first.title")}
            </h2>
            <p className="text-sm text-ink-2">{t(ready ? "agents.first.leadReady" : "agents.first.lead")}</p>
          </div>
          <ul className="flex flex-col gap-1.5">
            {states.map(({ program, state }) => (
              <li key={program} className="flex min-h-7 flex-wrap items-center gap-x-3 gap-y-1 text-sm">
                <span className="w-28 font-medium">{programName(program)}</span>
                <ProgramBadge state={state} />
                {state === "signed_out" && <ProgramWayOut program={program} state={state} />}
              </li>
            ))}
          </ul>
          {states.some(({ state }) => state === "signed_out") ? (
            <OwnSignInNote host={host} />
          ) : (
            <Link to="/admin/agents" className="w-fit text-sm text-accent-text underline-offset-2 hover:underline">
              {t("agents.first.settings")}
            </Link>
          )}
          {host?.enabled === false && (
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-sm">
              <Button
                size="sm"
                disabled={change.isPending}
                onClick={() => change.mutate({ enabled: true }, { onSuccess: readAgain })}
              >
                {t("agents.first.turnOn")}
              </Button>
              <span className="text-ink-2">{t("agents.first.off")}</span>
            </div>
          )}
          <FormAlert>{change.error ? errorMessage(change.error) : ""}</FormAlert>
        </div>
        <Button variant="ghost" size="sm" onClick={onAway}>
          {t("agents.first.away")}
        </Button>
      </div>
    </section>
  );
}
