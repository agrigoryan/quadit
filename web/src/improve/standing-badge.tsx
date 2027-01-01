// What is going on with an improvement, as a badge.

import { useMe, useMember } from "@/data/selectors";
import { nameOf } from "@/decisions/data";
import type { Facts, Standing } from "@/improve/data";
import { t } from "@/lib/i18n";
import type { Improvement } from "@/types/improve";
import { Badge } from "@/ui/badge";
import { WorkingMark } from "@/ui/working-mark";

const TONES: Record<Standing, React.ComponentProps<typeof Badge>["tone"]> = {
  preparing: "accent",
  working: "accent",
  finishing: "accent",
  waits: "move",
  halted: "wait",
  done: "accent",
  merged: "ok",
  nothing: "neutral",
  dropped: "neutral",
};

const AT_WORK: ReadonlySet<Standing> = new Set(["preparing", "working", "finishing"]);

export function StandingBadge({ imp, facts: { standing, asks } }: { imp: Improvement; facts: Facts }) {
  const me = useMe();
  const asked = asks[0]?.asked_id ?? imp.person_id;
  const name = nameOf(useMember(asked), t("common.someone"));
  if (standing === "waits" && asked !== me.user_id)
    return <Badge tone="wait">{t("improve.standing.waitsFor", { name })}</Badge>;
  return (
    <Badge tone={TONES[standing]}>
      {AT_WORK.has(standing) && <WorkingMark className="size-2.5" />}
      {t(`improve.standing.${standing}`)}
    </Badge>
  );
}
