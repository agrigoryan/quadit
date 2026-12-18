// The parts of the Agents page about what the machine that runs the agents
// keeps: what is held (quarantined), each cleared on request, and still
// held when what it started is not proven gone; the leftover folders,
// listed on request, each with its path, size and when it changed, to be
// deleted by hand (the list lives only in its request's answer); and the
// recent requests with their answers.

import { CircleAlert, CircleCheck, LoaderCircle } from "lucide-react";
import { errorMessage } from "@/data/api";
import { fileSize } from "@/data/files";
import { t } from "@/lib/i18n";
import { ago, exact } from "@/lib/time";
import { askRefusalWords, refusalWords } from "@/insights/agents/request-words";
import { type AgentsAdmin, type Quarantine, readAgain, useAskHost } from "@/admin/agents-data";
import { useHostRequest } from "@/data/host-request";
import type { HostRequest, Leftover } from "@/types/host-requests";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { FormAlert } from "@/ui/form";
import { CopyField } from "@/ui/reveal-dialog";
import { EmptyRow, Row, Rows, Section } from "@/ui/page-layout";

/** The newest request of `kind`, if any. */
const newest = (requests: readonly HostRequest[], kind: HostRequest["kind"]) =>
  requests
    .filter((r) => r.kind === kind)
    .reduce<HostRequest | undefined>((a, b) => (!a || b.asked_at > a.asked_at ? b : a), undefined);

/** When a leftover folder last changed, by either name the answer gives it. */
const changedAt = (f: Leftover) => f.modified ?? f.mtime ?? 0;

/** What still holds a quarantined group, in words: its processes, and what else the answer says. */
function stillHeldWords(request: HostRequest | undefined): string {
  const procs = request?.answer?.processes ?? [];
  const unreadable = request?.answer?.unreadable ?? [];
  const by = procs.map((p) => t("admin.agents.quarantine.process", { command: p.command, pid: String(p.pid) }));
  return [
    t("admin.agents.quarantine.stillHeld"),
    by.length > 0 ? t("admin.agents.quarantine.heldBy", { what: by.join(", ") }) : "",
    unreadable.length > 0 ? t("admin.agents.quarantine.unreadable", { files: unreadable.join(", ") }) : "",
    request?.answer?.words ?? "",
  ]
    .filter(Boolean)
    .join(" ");
}

const quarantineWords = (q: Quarantine) =>
  q.kind === "everything" ? `${t("admin.agents.quarantine.everything")}: ${q.words}` : q.words;

function QuarantineRow({ quarantine, data }: { quarantine: Quarantine; data: AgentsAdmin }) {
  const ask = useAskHost();
  // A request names no quarantine to the page: the one asked here is followed by its id.
  const asked = ask.data?.request ?? undefined;
  const last = useHostRequest(asked, asked ? data.requests.find((r) => r.id === asked.id) : undefined, readAgain);
  const clearing = ask.isPending || last?.state === "open";
  const stillHeld = last?.state === "refused" && last.reason === "still_held";
  const words = quarantineWords(quarantine);
  return (
    <div>
      <Row
        lead={<CircleAlert className="size-4 text-wait" aria-hidden />}
        title={<span title={words}>{words}</span>}
        sub={
          <span title={exact(quarantine.since)}>
            {t("admin.agents.quarantine.since", { time: exact(quarantine.since) })}
          </span>
        }
        meta={quarantine.foreign ? <Badge tone="wait">{t("admin.agents.quarantine.foreign")}</Badge> : undefined}
        actions={
          <Button
            size="sm"
            disabled={clearing}
            aria-label={t("admin.agents.quarantine.clearLabel", { words })}
            onClick={() => ask.mutate(`/quarantine/${encodeURIComponent(quarantine.id)}/clear`)}
          >
            {clearing ? t("admin.agents.quarantine.clearing") : t("admin.agents.quarantine.clear")}
          </Button>
        }
      />
      {(stillHeld || ask.error) && (
        <p role="alert" className="px-3 pb-2 text-xs text-danger">
          {ask.error ? (askRefusalWords(ask.error) ?? errorMessage(ask.error)) : stillHeldWords(last)}
        </p>
      )}
    </div>
  );
}

export function QuarantineSection({ data }: { data: AgentsAdmin }) {
  return (
    <Section title={t("admin.agents.quarantine")} lead={t("admin.agents.quarantineLead")}>
      {data.quarantine.length === 0 ? (
        <EmptyRow>{t("admin.agents.quarantine.none")}</EmptyRow>
      ) : (
        <Rows>
          {data.quarantine.map((q) => (
            <QuarantineRow key={q.id} quarantine={q} data={data} />
          ))}
        </Rows>
      )}
    </Section>
  );
}

/** The newest listing of leftover folders, asked for here; nothing until one is asked. */
export function LeftoversSection({ data }: { data: AgentsAdmin }) {
  const ask = useAskHost();
  const last = useHostRequest(ask.data?.request ?? undefined, newest(data.requests, "leftovers"), readAgain);
  const listing = ask.isPending || last?.state === "open";
  const folders = last?.state === "done" ? (last.answer?.folders ?? []) : null;
  return (
    <Section
      title={t("admin.agents.leftovers")}
      lead={t("admin.agents.leftoversLead")}
      actions={
        <Button disabled={listing} onClick={() => ask.mutate("/leftovers")}>
          {listing ? t("admin.agents.leftovers.listing") : t("admin.agents.leftovers.list")}
        </Button>
      }
    >
      <div className="flex flex-col gap-3">
        <FormAlert>
          {ask.error
            ? (askRefusalWords(ask.error) ?? errorMessage(ask.error))
            : last && !listing
              ? refusalWords(last)
              : ""}
        </FormAlert>
        {folders && last?.answered_at && (
          <p className="text-xs text-ink-3">{t("admin.agents.leftovers.asOf", { time: exact(last.answered_at) })}</p>
        )}
        {folders &&
          (folders.length === 0 ? (
            <EmptyRow>{t("admin.agents.leftovers.none")}</EmptyRow>
          ) : (
            <ul aria-label={t("admin.agents.leftovers")} className="flex flex-col gap-3">
              {folders.map((f) => (
                <li key={f.path} className="flex flex-col gap-1">
                  <CopyField label={t("admin.agents.leftovers.path", { path: f.path })} value={f.path} />
                  <span className="text-xs text-ink-3 tnum">
                    {fileSize(f.size)} ·{" "}
                    <span title={exact(changedAt(f))}>
                      {t("admin.agents.leftovers.modified", { time: exact(changedAt(f)) })}
                    </span>
                  </span>
                </li>
              ))}
            </ul>
          ))}
      </div>
    </Section>
  );
}

function RequestMark({ request }: { request: HostRequest }) {
  if (request.state === "open") return <LoaderCircle className="size-4 animate-spin text-ink-3" aria-hidden />;
  if (request.state === "refused") return <CircleAlert className="size-4 text-danger" aria-hidden />;
  return <CircleCheck className="size-4 text-ok" aria-hidden />;
}

export function RequestsSection({ requests, now }: { requests: readonly HostRequest[]; now: number }) {
  return (
    <Section title={t("admin.agents.requests")} lead={t("admin.agents.requestsLead")}>
      {requests.length === 0 ? (
        <EmptyRow>{t("admin.agents.requests.none")}</EmptyRow>
      ) : (
        <Rows>
          {requests.map((r) => {
            const why = refusalWords(r);
            const when = [
              t("admin.agents.request.asked", { time: ago(r.asked_at, now) }),
              r.answered_at ? t("admin.agents.request.answered", { time: ago(r.answered_at, now) }) : "",
            ]
              .filter(Boolean)
              .join(", ");
            return (
              <Row
                key={r.id}
                lead={<RequestMark request={r} />}
                title={t(`admin.agents.request.kind.${r.kind}`)}
                sub={why ? <span className="text-danger">{why}</span> : <span title={exact(r.asked_at)}>{when}</span>}
                meta={
                  <Badge tone={r.state === "refused" ? "danger" : r.state === "done" ? "ok" : "neutral"}>
                    {t(`admin.agents.request.${r.state}`)}
                  </Badge>
                }
              />
            );
          })}
        </Rows>
      )}
    </Section>
  );
}
