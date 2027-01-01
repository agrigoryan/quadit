// What an improvement waits for, on its page.

import { Link } from "react-router";
import { DecisionBlock } from "@/decisions/decision-block";
import { rich } from "@/decisions/who";
import type { Facts, Improving } from "@/improve/data";
import { t } from "@/lib/i18n";
import { useTaskLink } from "@/nav/task-link";

/** The questions open on it, each answered here as on its task; and, when nothing is at it, where to see why. */
export function Waiting({ of, facts }: { of: Improving; facts: Facts }) {
  const link = useTaskLink(of.task);
  return (
    <>
      {facts.asks.map((decision) => (
        <DecisionBlock key={decision.id} decision={decision} />
      ))}
      {facts.standing === "halted" && (
        <p className="rounded-md bg-wait-soft px-3 py-2 text-sm text-wait">
          {rich(t("improve.halted"), {
            link: (
              <Link {...link} className="font-medium underline underline-offset-2">
                {t("improve.halted.link")}
              </Link>
            ),
          })}
        </p>
      )}
    </>
  );
}
