// How a task's change stands with its review, in words: what the task's own
// row says, with the reason under it, and what a merge that would skip it
// asks (engine.ReviewStanding).

import { t } from "@/lib/i18n";
import type { ReviewStanding } from "@/types/reviews";

/** Names a member by id; what `me` said is "you". */
interface Names {
  me: string;
  name: (userId: string | undefined) => string;
}

function why(s: ReviewStanding, { me, name }: Names): string {
  const yours = s.by === me;
  if (s.why === "asked") {
    if (s.needed || s.applies) return t(yours ? "reviews.why.you" : "reviews.why.other", { name: name(s.by) });
    return t(yours ? "reviews.whyNot.you" : "reviews.whyNot.other", { name: name(s.by) });
  }
  if (s.why === "small") return t("reviews.why.small", { lines: t("reviews.lines", { n: s.lines ?? 0 }) });
  if (s.why === "goal" && !s.applies) return t("reviews.whyNot.goal");
  return s.why === "none" ? "" : t(`reviews.why.${s.why}`);
}

/** How it stands in a word or two, and the line under it: who is at it, or why it is, or is not, reviewed. */
export function standingWords(s: ReviewStanding, names: Names): { word: string; why: string } {
  const name = names.name(s.last?.reviewer_id);
  if (s.unreviewed) return { word: t("reviews.stands.not"), why: t("reviews.why.unreviewed") };
  if (s.passed) return { word: t("reviews.stands.passed"), why: t("reviews.why.passed", { name }) };
  if (s.last?.state === "asked") return { word: t("reviews.stands.asked"), why: t("reviews.why.asked", { name }) };
  if (s.applies && s.last?.state === "needs_fix")
    return { word: t("reviews.stands.needsFix"), why: t("reviews.why.found", { name }) };
  if (s.applies && s.last?.state === "failed")
    return { word: t("reviews.stands.failed"), why: t("reviews.why.failed") };
  const comes = s.applies && s.why !== "small";
  return { word: t(comes ? "reviews.stands.needed" : "reviews.stands.not"), why: why(s, names) };
}

/** What merging without the review leaves out, for whom is about to. */
export function mergeAnywayWords(s: ReviewStanding, nameOf: Names["name"]): string {
  const name = nameOf(s.last?.reviewer_id);
  switch (s.last?.state) {
    case "asked":
      return t("reviews.merge.asked", { name });
    case "needs_fix":
      return t("reviews.merge.needsFix", { name });
    case "failed":
      return t("reviews.merge.failed");
    default:
      return t("reviews.merge.needed");
  }
}
