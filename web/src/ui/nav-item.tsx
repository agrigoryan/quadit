// One destination in a navigation list: an icon, a label and a count.

import type { ReactNode } from "react";
import { Link, NavLink } from "react-router";
import { cx } from "@/lib/cx";
import { formatNumber } from "@/lib/i18n";
import { ui } from "@/lib/ui-state";
import { Tooltip } from "@/ui/tooltip";

interface Props {
  to: string;
  icon: ReactNode;
  label: string;
  /** A count at the right; `loud` gives it the highlighter. */
  count?: number;
  loud?: boolean;
  /** With no count to show: a quiet dot there instead, said by this label (something waits, none of it urgent). */
  dot?: string;
  /** The dot's colour: quiet (the default), the highlighter (it needs the person), or the accent (at work). */
  dotTone?: "quiet" | "loud" | "working";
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

export function NavItem({
  to,
  icon,
  label,
  count,
  loud,
  dot,
  dotTone = "quiet",
  collapsed,
  hint,
  nested,
  end,
  current,
}: Props) {
  const quiet = !count && dot;
  // The current page is marked by aria-current, not by a className function: folded to icons the link is the
  // tooltip's trigger, which joins class names as strings and would drop a function.
  const shared = {
    to,
    onClick: () => ui.setDrawer(false),
    "aria-label": collapsed ? label : undefined,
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
      {quiet && (
        <span
          // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- a dot drawn with CSS, said by its label
          role="img"
          aria-label={dot}
          className={cx(
            "size-1.5 rounded-full",
            dotTone === "loud" ? "bg-move" : dotTone === "working" ? "bg-accent" : "bg-ink-3",
            collapsed ? "absolute mt-[-14px] ml-[14px] ring-2 ring-sunken" : "mr-1.5 shrink-0",
          )}
        />
      )}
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
    <Tooltip label={label} hint={hint} side="right">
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
