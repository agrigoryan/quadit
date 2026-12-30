// Limiting how many times a task may pass from agent to agent, asked for in
// the task's menu: few tasks need it, so a task with no limit shows no row
// for it. Once set, the limit is a row among the task's properties, changed
// or emptied there (tasks/properties/handoff-limit.tsx).

import { useId, useState } from "react";
import { t } from "@/lib/i18n";
import { setHandoffLimit } from "@/tasks/actions";
import type { Task } from "@/types/core";
import { FormDialog } from "@/ui/form-dialog";
import { FormField, useFieldErrors } from "@/ui/form";
import { Input } from "@/ui/input";

interface Props {
  task: Task;
  onClose: () => void;
  /** What takes the cursor back when it closes. */
  finalFocus: () => HTMLElement | null;
}

export function HandoffLimitDialog({ task, onClose, finalFocus }: Props) {
  const [typed, setTyped] = useState("");
  const errors = useFieldErrors(["handoff_limit"]);
  const field = useId();
  const limit = Number(typed);
  return (
    <FormDialog
      title={t("handoffLimit.title")}
      description={t("handoffLimit.what")}
      size="sm"
      submit={t("common.save")}
      ready={Number.isInteger(limit) && limit > 0}
      errors={errors}
      onSubmit={() => setHandoffLimit([task], limit)}
      onClose={onClose}
      finalFocus={finalFocus}
    >
      <FormField label={t("prop.handoffLimit")} htmlFor={field} error={errors.fields.handoff_limit}>
        <Input
          id={field}
          type="number"
          inputMode="numeric"
          min={1}
          step={1}
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
          className="w-28 tnum"
        />
      </FormField>
    </FormDialog>
  );
}
