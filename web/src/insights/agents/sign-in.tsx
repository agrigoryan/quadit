// An agent's program that cannot work yet: not installed where Quadit runs
// agents, or not signed in there, said in words with what gets it ready. At
// that computer an install admin signs it in with one button: the program's
// own sign-in opens in the browser, Quadit notices when it is done, and
// work that waited starts. Shown on the agent's page and its settings,
// beside a run that waits, in Admin → Agents and on a new install.

import type { ReactNode } from "react";
import { Link } from "react-router";
import { useSession } from "@/auth/session";
import { errorMessage } from "@/data/api";
import { type AgentsHost, type ProgramState, programState, useAgentsHost } from "@/data/agents-host";
import { askRefusalWords, refusalWords } from "@/insights/agents/request-words";
import { programName } from "@/insights/agents/run-words";
import { useSignIn } from "@/insights/agents/use-sign-in";
import { t } from "@/lib/i18n";
import type { Member, Program } from "@/types/core";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";

const link = "text-accent-text underline-offset-2 hover:underline";

/** The button that signs `program` in, and how that goes: for whoever can start one (AgentsHost.can_sign_in). */
export function SignIn({ program }: { program: Program }) {
  const { start, starting, request, error } = useSignIn(program);
  const open = request?.state === "open";
  const words = error
    ? (askRefusalWords(error) ?? errorMessage(error))
    : open
      ? t("agents.signIn.open")
      : request?.state === "refused"
        ? refusalWords(request)
        : request?.answer?.signed_in === false
          ? t("agents.signIn.unfinished")
          : "";
  return (
    <span className="inline-flex flex-wrap items-center gap-x-3 gap-y-1.5">
      <Button
        size="sm"
        variant={open ? "secondary" : "primary"}
        disabled={starting}
        aria-label={open ? undefined : t("agents.signIn.to", { program: programName(program) })}
        onClick={start}
      >
        {open ? t("agents.signIn.again") : t("agents.signIn")}
      </Button>
      <output className="text-sm text-ink-2">{words}</output>
    </span>
  );
}

/**
 * What gets a program ready, for who reads: the sign-in's button; the page
 * that says how, for an install admin elsewhere; whom to ask, for anyone
 * else.
 */
export function ProgramWayOut({ program, state }: { program: Program; state: ProgramState }) {
  const host = useAgentsHost([program]);
  const installAdmin = useSession((s) => !!s.user?.is_admin);
  if (state === "signed_out" && host?.can_sign_in) return <SignIn program={program} />;
  if (!installAdmin) return <>{t("agents.waits.adminFixes")}</>;
  return (
    <Link to="/admin/agents" className={link}>
      {t("agents.waits.fixIt")}
    </Link>
  );
}

/** Why a sign-in may be asked for that its person has already, and the other way: to an install admin, with the clean setup. */
export function OwnSignInNote({ host }: { host: AgentsHost | undefined }) {
  const installAdmin = useSession((s) => !!s.user?.is_admin);
  if (!installAdmin || host?.setup !== "clean") return null;
  return (
    <p className="text-xs text-ink-2">
      {t("agents.signIn.whyOwn")}{" "}
      <Link to="/admin/agents" className={link}>
        {t("agents.signIn.useMine")}
      </Link>
    </p>
  );
}

/** How the program an agent works with is, where it is the host's own sign-in that counts: an agent with an account of its own needs none. */
function useProgramOf(agent: Member) {
  const program = agent.account_id ? undefined : agent.program || undefined;
  const host = useAgentsHost(program ? [program] : []);
  return { program, host, state: program && programState(host, program) };
}

/** That an agent cannot work yet and what gets it ready; nothing for one that can. */
export function ProgramNotice({ agent, className }: { agent: Member; className?: string }) {
  const { program, host, state } = useProgramOf(agent);
  if (!program || (state !== "signed_out" && state !== "missing")) return null;
  return (
    <section aria-label={t("agents.program.notReady")} className={className}>
      <div className="flex flex-col gap-2 rounded-md bg-wait-soft px-3 py-2.5 text-sm">
        <p className="font-medium text-ink">
          {t(state === "missing" ? "agents.program.missing" : "agents.program.signedOut", {
            program: programName(program),
            agent: agent.name,
          })}
        </p>
        <ProgramWayOut program={program} state={state} />
        {state === "signed_out" && <OwnSignInNote host={host} />}
      </div>
    </section>
  );
}

/** `ready`, or, for an agent whose program cannot work, a badge that says so in its place. */
export function UnlessNotReady({ agent, children }: { agent: Member; children: ReactNode }) {
  const { state } = useProgramOf(agent);
  if (state !== "signed_out" && state !== "missing") return children;
  return <ProgramBadge state={state} />;
}

/** How a program is, in a word. */
export function ProgramBadge({ state }: { state: ProgramState }) {
  return (
    <Badge tone={state === "ready" ? "ok" : state === "looking" ? "neutral" : "wait"}>
      {t(`agents.program.state.${state}`)}
    </Badge>
  );
}
