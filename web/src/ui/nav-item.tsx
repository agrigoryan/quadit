// One destination in a navigation list: an icon, a label and a count.

import type { ReactNode } from "react";
import { CircleSlash, Clock, X } from "lucide-react";
import { Link, NavLink } from "react-router";
import { cx } from "@/lib/cx";
import { formatNumber } from "@/lib/i18n";
import { ui } from "@/lib/ui-state";
import { Tooltip } from "@/ui/tooltip";
import { WorkingMark } from "@/ui/working-mark";

/**
 * What a destination has to say beside its name, one look for each kind
 * wherever it is shown: `new`, something the reader has not seen (a blue
 * dot, gone once they have); `needs`, it waits for the reader (a yellow
 * dot, until they answer); `working`, an agent is at work (the four squares);
 * `waiting`, one waits to start (a clock); `failed` (a cross); `off`, it
 * cannot work as it is set up. More than one of it is a number beside the
 * mark. Its label says it to those who point at it, and to screen readers.
 */
export interface NavMark {
  kind: "new" | "needs" | "working" | "waiting" | "failed" | "off";
  label: string;
  count?: number;
}

interface Props {
  to: string;
  icon: ReactNode;
  label: string;
  /** A count at the right; `loud` gives it the highlighter. */
  count?: number;
  loud?: boolean;
  /** Shown at the right when there is no count to show. */
  mark?: NavMark;
  /** Icons only: the label moves into a tooltip. */
  collapsed?: boolean;
  /** The keys that go here, shown in that tooltip. */
  hint?: string;
  /** Indented under a project. */
  nested?: boolean;
  end?: boolean;
  /** Whether it is marked as the page that is open, where that is not told by its address: it stands for several pages. */
  current?: boolean;
}

function MarkShape({ kind }: { kind: NavMark["kind"] }) {
  switch (kind) {
    case "new":
      return <span className="size-1.5 rounded-full bg-accent" />;
    case "needs":
      return <span className="size-1.5 rounded-full bg-move" />;
    case "working":
      return <WorkingMark className="size-3 text-ink-2" />;
    case "waiting":
      return <Clock className="size-3 text-ink-3" aria-hidden />;
    case "failed":
      return <X className="size-3 text-danger" strokeWidth={2.4} aria-hidden />;
    case "off":
      return <CircleSlash className="size-3 text-ink-3" aria-hidden />;
  }
}

/** The mark in its row: as wide as a count, so that it is easy to point at; folded to icons, at the icon's corner. */
function Mark({ mark, collapsed }: { mark: NavMark; collapsed?: boolean }) {
  const shape = (
    <span
      // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- a mark drawn with CSS or an icon, said by its label
      role="img"
      aria-label={mark.label}
      className={cx(
        "flex shrink-0 items-center justify-center gap-1",
        collapsed ? "absolute mt-[-14px] ml-[14px] rounded-full bg-sunken p-0.5" : "h-[18px] min-w-[18px]",
      )}
    >
      {!collapsed && (mark.count ?? 0) > 1 && (
        <span className="text-2xs font-semibold text-ink-2 tnum">{formatNumber(mark.count ?? 0)}</span>
      )}
      <MarkShape kind={mark.kind} />
    </span>
  );
  // Folded, the row's own tooltip says it.
  return collapsed ? (
    shape
  ) : (
    <Tooltip label={mark.label} side="right">
      {shape}
    </Tooltip>
  );
}

export function NavItem({ to, icon, label, count, loud, mark, collapsed, hint, nested, end, current }: Props) {
  const said = count ? undefined : mark;
  const words = said ? `${label} · ${said.label}` : label;
  // The current page is marked by aria-current, not by a className function: folded to icons the link is the
  // tooltip's trigger, which joins class names as strings and would drop a function.
  const shared = {
    to,
    onClick: () => ui.setDrawer(false),
    "aria-label": collapsed ? words : undefined,
    className: cx(
      "group flex h-7 items-center gap-2 rounded-md text-sm text-ink-2 transition-colors hover:bg-press/60 hover:text-ink",
      "[&>svg]:size-4 [&>svg]:shrink-0 [&>svg]:text-ink-3",
      "aria-[current=page]:bg-press aria-[current=page]:font-medium aria-[current=page]:text-ink aria-[current=page]:[&>svg]:text-ink",
      collapsed ? "w-8 justify-center" : nested ? "pr-2 pl-7" : "px-2",
    ),
  };
  const content = (
    <>
      {icon}
      {!collapsed && <span className="min-w-0 flex-1 truncate">{label}</span>}
      {!collapsed && !!count && (
        <span
          className={cx(
            "flex h-[18px] min-w-[18px] items-center justify-center rounded-full px-1 text-2xs font-semibold tnum",
            loud ? "bg-move text-move-ink" : "text-ink-3",
          )}
        >
          {formatNumber(count)}
        </span>
      )}
      {collapsed && !!count && loud && (
        <span className="absolute mt-[-14px] ml-[14px] size-2 rounded-full bg-move ring-2 ring-sunken" />
      )}
      {said && <Mark mark={said} collapsed={collapsed} />}
    </>
  );
  const link =
    current === undefined ? (
      <NavLink {...shared} end={end}>
        {content}
      </NavLink>
    ) : (
      <Link {...shared} aria-current={current ? "page" : undefined}>
        {content}
      </Link>
    );
  if (!collapsed) return link;
  return (
    <Tooltip label={words} hint={hint} side="right">
      {link}
    </Tooltip>
  );
}

export function NavSection({
  title,
  collapsed,
  children,
}: {
  title: string;
  collapsed?: boolean;
  children: ReactNode;
}) {
  return (
    <section className="mt-4">
      {collapsed ? (
        <div className="mx-auto mb-1.5 h-px w-5 bg-line" />
      ) : (
        <h2 className="mb-1 px-2 text-xs font-medium text-ink-3">{title}</h2>
      )}
      <div className={cx("flex flex-col gap-px", collapsed && "items-center")}>{children}</div>
    </section>
  );
}
