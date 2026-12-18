// The changes of the runners design v3.2 (4.2) the pages send before
// changes.gen.ts has them: added to its Changes by declaration merging.
// Delete with the next make generate, which writes them from the engine.

import "@/types/changes.gen";

declare module "@/types/changes.gen" {
  interface Changes {
    /** A person's answer to a merge approval: yes queues the merge it asks, no declines it. */
    "decision.merge.pick": {
      id: string;
      answer: "yes" | "no";
    };
    /** A merge approval no longer needed: by whom it was asked of, or a project admin; never the agent that asked. */
    "decision.merge.close": {
      id: string;
    };
  }
}
