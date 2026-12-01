// An epic's description: Markdown, edited in place.

import { useState } from "react";
import { t } from "@/lib/i18n";
import type { Epic } from "@/types/core";
import { updateEpic } from "@/insights/plan/actions";
import { Description } from "@/insights/plan/description";

/** readOnly: shown, not edited (the member may not change this project). */
export function EpicDescription({ epic, readOnly }: { epic: Epic; readOnly: boolean }) {
  const [editing, setEditing] = useState(false);
  return (
    <Description
      text={epic.description ?? ""}
      projectId={epic.project_id}
      onSave={(description) => updateEpic(epic, { description })}
      readOnly={readOnly}
      editing={editing}
      onEditingChange={setEditing}
      words={{
        label: t("epic.description"),
        placeholder: t("epic.descriptionPlaceholder"),
        edit: t("epic.editDescription"),
        add: t("epic.addDescription"),
      }}
      className={editing || epic.description ? "mt-2" : "mt-1"}
    />
  );
}
