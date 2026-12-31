// Reviews before merging: the project's setting, a task's, and how one stands.
export const reviews = {
  "reviews.rule": "Review before merging",
  "reviews.ruleHint":
    "Another agent checks the change first. Whatever you choose here, you can say otherwise in the chat.",
  "reviews.rule.asked": "When I ask",
  "reviews.rule.large": "Every change except small ones",
  "reviews.rule.every": "Every change",
  "reviews.small": "A small change is up to",
  "reviews.smallHint":
    "Quadit counts the added and removed lines. An agent can still ask for a review of a small change.",
  "reviews.lines": "{n} line | {n} lines",
  "reviews.reviewer": "Reviewer",
  "reviews.reviewerHint": "Works best with a different agent from the one that builds.",
  "reviews.reviewerSame":
    "All your agents run {program}, so a review is a fresh start of it, without the builder's notes.",
  "reviews.reviewerAny": "A different agent from the builder",
  "reviews.reviewerAnyHint": "Picked by Quadit",
  "reviews.inPlace":
    "Reviews need each task on a branch of its own. Here agents work straight in the project's folder. You can change that under {source}.",

  "reviews.wish.default": "As the project is set",
  "reviews.wish.yes": "Review before merging",
  "reviews.wish.no": "Merge without a review",
  "reviews.set": "Change review…",

  "reviews.stands.passed": "Passed",
  "reviews.stands.asked": "In review",
  "reviews.stands.needsFix": "Needs a fix",
  "reviews.stands.failed": "Not finished",
  "reviews.stands.needed": "Before merging",
  "reviews.stands.not": "Not reviewed",
  "reviews.why.passed": "{name} reviewed it",
  "reviews.why.asked": "{name} is checking the change",
  "reviews.why.found": "{name} found something",
  "reviews.why.failed": "The change isn't merged until it is",
  "reviews.why.unreviewed": "Merged without it",
  "reviews.why.you": "You asked for it",
  "reviews.why.other": "{name} asked for it",
  "reviews.why.goal": "Changes for this goal are reviewed",
  "reviews.why.every": "Every change here is reviewed",
  "reviews.why.large": "Only small changes skip it here",
  "reviews.why.fix": "An earlier version was reviewed",
  "reviews.why.small": "Small change, {lines}",
  "reviews.whyNot.you": "You said to just merge it",
  "reviews.whyNot.goal": "Changes for this goal aren't reviewed",
  "reviews.whyNot.other": "{name} said to just merge it",

  "reviews.verdict.passed": "Passed",
  "reviews.verdict.needs_fix": "Needs a fix",
  "reviews.run": "Reviews the change",
  "reviews.runAgain": "Reviews the change again",
  "reviews.again": "Review again",
  "reviews.notes": "{n} note, nothing to do | {n} notes, nothing to do",

  "reviews.merge.title": "Merge {key} without a review?",
  "reviews.merge.asked":
    "This change is set to be reviewed first, and {name} hasn't finished. If you merge now, the task shows that it wasn't reviewed.",
  "reviews.merge.needsFix":
    "{name} found something to fix, and it isn't fixed and reviewed yet. If you merge now, the task shows that it wasn't reviewed.",
  "reviews.merge.failed":
    "This change is set to be reviewed first, and the review wasn't finished. If you merge now, the task shows that it wasn't reviewed.",
  "reviews.merge.needed":
    "This change is set to be reviewed first, and that hasn't happened yet. If you merge now, the task shows that it wasn't reviewed.",
  "reviews.merge.wait": "Wait for the review",
  "reviews.merge.anyway": "Merge anyway",

  "reviews.card.asked": "In review",
  "reviews.card.fixing": "Being fixed",

  "timeline.review.yes": "asked for a review before merging",
  "timeline.review.no": "said to merge this without a review",
  "timeline.review.default": "left the review to the project's setting",
} as const;
