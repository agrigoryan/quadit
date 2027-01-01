// The install admin's Agents page (runners design v3.2, 4.1 and 3.8): one
// read of GET /api/v1/admin/agents for every part. Whether agents run, how
// many at once, and the pause, saved as they change; which machine runs
// them, and moving them here (admin/agents-host.tsx); the programs and
// sign-ins found there, checked again on request; what is held, leftover
// folders and the requests to that machine (admin/agents-held.tsx).

import { type FormEvent, useState } from "react";
import { errorMessage } from "@/data/api";
import { useNow } from "@/data/live";
import { t } from "@/lib/i18n";
import { ago, exact } from "@/lib/time";
import { programName } from "@/insights/agents/run-words";
import { askRefusalWords } from "@/insights/agents/request-words";
import {
  type AgentsAdmin,
  type AgentsChange,
  PARALLEL_MAX,
  PARALLEL_MIN,
  useAgentsAdmin,
  readAgain,
  useAskHost,
  useChangeAgents,
} from "@/admin/agents-data";
import { useHostRequest } from "@/data/host-request";
import { HostSection } from "@/admin/agents-host";
import { SetupSection } from "@/admin/agents-setup";
import { SignIn } from "@/insights/agents/sign-in";
import { InstallAccountsSection } from "@/admin/agents-accounts";
import { WorkspacesSection } from "@/admin/agents-workspaces";
import { LeftoversSection, QuarantineSection, RequestsSection } from "@/admin/agents-held";
import { NumberField } from "@/admin/setting-form";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { FormAlert, FormField, FormFoot, NativeSelect, Note, SwitchRow } from "@/ui/form";
import { Input } from "@/ui/input";
import { LoadGate } from "@/ui/load-gate";
import { Card, Page, Row, Rows, Section } from "@/ui/page-layout";
import { CopyField } from "@/ui/reveal-dialog";

/** On/off and the pause, each saved as it is flipped; how many at once, saved with its button. */
function SettingsSection({ data }: { data: AgentsAdmin }) {
  const change = useChangeAgents();
  const [parallel, setParallel] = useState<number | undefined>(data.parallel);
  const currentIsolation = data.isolation ?? "host";
  const currentImage = data.container_image ?? "";
  const [isolation, setIsolation] = useState<"host" | "container">(currentIsolation);
  const [containerImage, setContainerImage] = useState(currentImage);
  const [wrong, setWrong] = useState("");
  // A save (here or elsewhere) hands back the stored values: start again from them.
  const [base, setBase] = useState({ parallel: data.parallel, isolation: currentIsolation, image: currentImage });
  if (base.parallel !== data.parallel || base.isolation !== currentIsolation || base.image !== currentImage) {
    setBase({ parallel: data.parallel, isolation: currentIsolation, image: currentImage });
    setParallel(data.parallel);
    setIsolation(currentIsolation);
    setContainerImage(currentImage);
  }
  const save = (next: AgentsChange) => change.mutateAsync(next).catch(() => {});
  const dirty = parallel !== data.parallel || isolation !== currentIsolation || containerImage.trim() !== currentImage;
  function submit(e: FormEvent) {
    e.preventDefault();
    setWrong("");
    if (parallel === undefined || parallel < PARALLEL_MIN || parallel > PARALLEL_MAX) {
      setWrong(t("admin.agents.parallelBad", { min: PARALLEL_MIN, max: PARALLEL_MAX }));
      return;
    }
    const patch: AgentsChange = {};
    if (parallel !== data.parallel) patch.parallel = parallel;
    if (isolation !== currentIsolation) patch.isolation = isolation;
    if (containerImage.trim() !== currentImage) patch.container_image = containerImage.trim();
    if (Object.keys(patch).length > 0) void save(patch);
  }
  const { runs, operations } = data.open;
  return (
    <Section title={t("admin.agents.settings")}>
      <div className="flex flex-col gap-3">
        <Rows>
          <div className="px-3 py-2">
            <SwitchRow
              title={t("admin.agents.enabled")}
              hint={t("admin.agents.enabledHint")}
              checked={data.enabled}
              disabled={change.isPending}
              onChange={(enabled) => void save({ enabled })}
            />
          </div>
          <div className="px-3 py-2">
            <SwitchRow
              title={t("admin.agents.paused")}
              hint={t("admin.agents.pausedHint")}
              checked={data.paused}
              disabled={change.isPending || !data.enabled}
              onChange={(paused) => void save({ paused })}
            />
          </div>
          {data.continue_interrupted !== undefined && (
            <div className="px-3 py-2">
              <SwitchRow
                title={t("admin.agents.continues")}
                hint={t("admin.agents.continuesHint")}
                checked={data.continue_interrupted}
                disabled={change.isPending}
                onChange={(on) => void save({ continue_interrupted: on })}
              />
            </div>
          )}
          {data.new_workspaces_allowed !== undefined && (
            <div className="px-3 py-2">
              <SwitchRow
                title={t("admin.agents.newWorkspaces")}
                hint={t("admin.agents.newWorkspacesHint")}
                checked={data.new_workspaces_allowed}
                disabled={change.isPending}
                onChange={(allowed) => void save({ new_workspaces_allowed: allowed })}
              />
            </div>
          )}
        </Rows>
        <Card>
          <form onSubmit={submit} className="flex flex-col gap-3.5" noValidate>
            <NumberField
              label={t("admin.agents.parallel")}
              value={parallel}
              onChange={setParallel}
              min={PARALLEL_MIN}
              max={PARALLEL_MAX}
              hint={t("admin.agents.parallelHint", { min: PARALLEL_MIN, max: PARALLEL_MAX })}
              error={wrong}
            />
            {data.isolation !== undefined && (
              <>
                <FormField
                  label={t("admin.agents.isolation")}
                  htmlFor="agents-isolation"
                  hint={t(`admin.agents.isolation.${isolation}Hint`)}
                >
                  <NativeSelect
                    id="agents-isolation"
                    value={isolation}
                    onChange={(v) => setIsolation(v as "host" | "container")}
                    options={[
                      { value: "host", label: t("admin.agents.isolation.host") },
                      { value: "container", label: t("admin.agents.isolation.container") },
                    ]}
                    className="max-w-xs"
                  />
                </FormField>
                {isolation === "container" && (
                  <FormField
                    label={t("admin.agents.containerImage")}
                    htmlFor="agents-container-image"
                    hint={t("admin.agents.containerImageHint")}
                  >
                    <Input
                      id="agents-container-image"
                      value={containerImage}
                      onChange={(e) => setContainerImage(e.target.value)}
                      placeholder="ghcr.io/org/quadit-agent:latest"
                      spellCheck={false}
                      autoComplete="off"
                      className="max-w-md font-mono"
                    />
                  </FormField>
                )}
              </>
            )}
            <FormFoot>
              <Button type="submit" variant="primary" disabled={change.isPending || !dirty}>
                {change.isPending ? t("s.saving") : t("common.save")}
              </Button>
            </FormFoot>
          </form>
        </Card>
        <FormAlert>{change.error ? errorMessage(change.error) : ""}</FormAlert>
        {(runs > 0 || operations > 0) && (
          <Note>
            {t("admin.agents.open", {
              runs: t("admin.agents.openRuns", { n: runs }),
              operations: t("admin.agents.openOperations", { n: operations }),
            })}
          </Note>
        )}
      </div>
    </Section>
  );
}

/** Each program as last found, its version, and the machine's sign-in of it with any usage hold. */
function ProgramsSection({ data, now }: { data: AgentsAdmin; now: number }) {
  const ask = useAskHost();
  const probe = useHostRequest(
    ask.data?.request ?? undefined,
    data.requests.find((r) => r.kind === "probe" && r.state === "open"),
    readAgain,
  );
  const checking = ask.isPending || probe?.state === "open";
  const signedOut = data.programs.filter(
    (p) => p.found && data.logins.some((l) => l.program === p.program && !l.looking && !l.signed_in),
  );
  return (
    <Section
      title={t("admin.agents.programs")}
      lead={t("admin.agents.programsLead")}
      actions={
        <Button disabled={checking} onClick={() => ask.mutate("/check")}>
          {checking ? t("admin.agents.checking") : t("admin.agents.check")}
        </Button>
      }
    >
      <div className="flex flex-col gap-3">
        <FormAlert>{ask.error ? (askRefusalWords(ask.error) ?? errorMessage(ask.error)) : ""}</FormAlert>
        <Rows>
          {data.programs.map((p) => {
            const login = data.logins.find((l) => l.program === p.program);
            const held = login?.held_until && login.held_until > now ? login.held_until : null;
            return (
              <Row
                key={p.program}
                title={programName(p.program)}
                sub={
                  !p.checked_at ? (
                    t("admin.agents.program.notChecked")
                  ) : (
                    <span title={exact(p.checked_at)}>
                      {[
                        p.found && p.version ? t("admin.agents.program.version", { version: p.version }) : "",
                        held ? t("admin.agents.login.held", { time: exact(held) }) : "",
                        held && login && login.limit_streak > 1
                          ? t("admin.agents.login.streak", { n: login.limit_streak })
                          : "",
                        t("admin.agents.program.checked", { time: ago(p.checked_at, now) }),
                      ]
                        .filter(Boolean)
                        .join(" · ")}
                    </span>
                  )
                }
                meta={
                  <>
                    {p.found ? (
                      <Badge tone="ok">{t("admin.agents.program.found")}</Badge>
                    ) : (
                      p.checked_at && <Badge tone="danger">{t("admin.agents.program.missing")}</Badge>
                    )}
                    {p.found && login?.looking && <Badge>{t("admin.agents.checking")}</Badge>}
                    {p.found && login && !login.looking && (
                      <Badge tone={login.signed_in ? "ok" : "wait"}>
                        {t(login.signed_in ? "admin.agents.login.signedIn" : "admin.agents.login.signedOut")}
                      </Badge>
                    )}
                    {data.can_sign_in && p.found && login && !login.looking && !login.signed_in && (
                      <SignIn program={p.program} />
                    )}
                  </>
                }
              />
            );
          })}
        </Rows>
        {signedOut.length > 0 && data.setup === "clean" && (
          <p className="text-sm text-ink-2">{t("agents.signIn.whyOwn")}</p>
        )}
        {/* From another computer a sign-in cannot open in the reader's browser: it is typed there. */}
        {(data.can_sign_in ? [] : signedOut).map((p) => {
          const program = programName(p.program);
          return (
            <div key={p.program} className="flex flex-col gap-1.5">
              <p className="text-sm text-ink-2">{t("admin.agents.login.how", { program })}</p>
              {p.sign_in_command && (
                <CopyField label={t("admin.agents.login.command", { program })} value={p.sign_in_command} multiline />
              )}
            </div>
          );
        })}
        {/* Read-only: the server's own flag says it, never its values. */}
        <div className="flex flex-col gap-0.5 text-sm">
          <p>
            {t("admin.agents.passEnv")}{" "}
            {(data.pass_env ?? []).length > 0 ? (
              <span className="font-mono text-xs">{(data.pass_env ?? []).join(", ")}</span>
            ) : (
              t("admin.agents.passEnvNone")
            )}
          </p>
          <p className="text-xs text-ink-3">{t("admin.agents.passEnvHint")}</p>
        </div>
      </div>
    </Section>
  );
}

export function AgentsPage() {
  const agents = useAgentsAdmin();
  const now = useNow();
  return (
    <Page title={t("admin.agents.title")} lead={t("admin.agents.lead")} back="/admin">
      <LoadGate of={agents}>
        {(data) => (
          <>
            <SetupSection data={data} />
            <SettingsSection data={data} />
            <WorkspacesSection />
            <HostSection hold={data.hold} canHold={data.can_hold} now={now} />
            <ProgramsSection data={data} now={now} />
            <InstallAccountsSection accounts={data.accounts ?? []} now={now} />
            <QuarantineSection data={data} />
            <LeftoversSection data={data} />
            <RequestsSection requests={data.requests} now={now} />
          </>
        )}
      </LoadGate>
    </Page>
  );
}
