// The computers that start agents' runs, on the agents page: for each,
// whether it is online or when it was last seen, whether it is paused, and
// whose it is when that is not me; for my own (every one for an admin),
// its programs and whether each is signed in, as the server shows them.
// They are the ones Settings → Computers lists, read again every 30 s;
// changing one is done there.

import { Monitor } from "lucide-react";
import { Link } from "react-router";
import { useCan } from "@/data/access";
import { errorMessage } from "@/data/api";
import { useMe, useMember } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { Panel, PanelEmpty } from "@/insights/ui/panel";
import { useSettingsBase } from "@/settings/base";
import type { useComputers } from "@/settings/computers/data";
import type { Computer } from "@/types/runners";
import { Badge } from "@/ui/badge";
import { When } from "@/ui/when";
import { inDesktopApp } from "@/settings/computers/this-computer-data";

/** One computer, on one line where it fits. */
function ComputerLine({ computer }: { computer: Computer }) {
  const me = useMe();
  const owner = useMember(computer.owner_id);
  const programs = computer.programs ?? [];
  return (
    <li
      aria-label={computer.name}
      className="flex min-h-8 min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 py-1 text-sm"
    >
      <Monitor className="size-4 shrink-0 text-ink-3" aria-hidden />
      <span className="min-w-0 truncate font-medium">{computer.name}</span>
      {computer.owner_id !== me.user_id && (
        <span className="text-xs text-ink-2">{owner?.name ?? t("computers.ownerGone")}</span>
      )}
      {computer.online ? (
        <Badge tone="ok">{t("computers.online")}</Badge>
      ) : (
        <span className="text-xs text-ink-3">
          {t("agents.computers.offline")} <When ms={computer.seen_at} />
        </span>
      )}
      {computer.paused && <Badge tone="wait">{t("computers.paused")}</Badge>}
      <span className="flex-1" />
      {/* Its programs are its owner's and admins' to see. */}
      {computer.details && (
        <span className="text-xs text-ink-2">
          {programs.length === 0
            ? t("computers.noPrograms")
            : programs
                .map((p) =>
                  t(p.signed_in ? "agents.computers.signedIn" : "agents.computers.notSignedIn", {
                    program: t(`program.${p.program}`),
                  }),
                )
                .join(" · ")}
        </span>
      )}
    </li>
  );
}

/** The computers the reader may see (as useComputers reads them), or what to do when there are none. */
export function Computers({ computers }: { computers: ReturnType<typeof useComputers> }) {
  const settings = useSettingsBase();
  const list = computers.data ?? [];
  return (
    <Panel
      title={t("agents.computers.title")}
      meta={
        // With none, the sentence that says what to do leads there.
        list.length > 0 && (
          <Link
            to={`${settings}/computers`}
            className="text-xs text-accent-text underline-offset-2 hover:underline max-sm:hidden"
          >
            {t("agents.computers.settings")}
          </Link>
        )
      }
      flush
    >
      {computers.error ? (
        <p role="alert" className="px-4 py-1 text-sm text-danger">
          {t("ins.loadFailed", { why: errorMessage(computers.error) })}
        </p>
      ) : list.length === 0 ? (
        computers.data && (
          <PanelEmpty>
            <NoComputer />
          </PanelEmpty>
        )
      ) : (
        <ul className="flex flex-col border-t border-line px-4 py-1">
          {list.map((c) => (
            <ComputerLine key={c.id} computer={c} />
          ))}
        </ul>
      )}
    </Panel>
  );
}

/**
 * That no computer in the workspace runs agents, and, for whoever may set
 * one up, how; one who may only read is told only that.
 */
function NoComputer() {
  const settings = useSettingsBase();
  const mayWrite = useCan().write;
  return (
    <>
      {t(
        !mayWrite
          ? "agents.computers.noneReadOnly"
          : inDesktopApp()
            ? "agents.computers.noneInApp"
            : "agents.computers.none",
      )}{" "}
      <Link to={`${settings}/computers`} className="text-accent-text underline-offset-2 hover:underline">
        {t(mayWrite && inDesktopApp() ? "agents.computers.setUpHere" : "agents.computers.settings")}
      </Link>
    </>
  );
}
