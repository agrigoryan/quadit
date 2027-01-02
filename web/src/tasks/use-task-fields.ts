// The project of the task (or tasks) being created and the properties the
// row under the title sets. Changing the project drops what belonged to the
// old one.

import { useState } from "react";
import { NOTHING_CHOSEN } from "@/data/agent-models";
import type { TaskFields } from "@/tasks/properties/property";
import { useCreatableProjects } from "@/tasks/data";
import type { NewTaskDraft } from "@/tasks/draft";

/** `shared`: for several tasks at once, which have no parent of their own. */
export function useTaskFields(draft: NewTaskDraft, { shared = false }: { shared?: boolean } = {}) {
  // Only a project the member may create in; none for one who is read-only.
  const projects = useCreatableProjects();
  const [projectId, setProjectId] = useState(draft.projectId ?? projects[0]?.id ?? "");
  const [fields, setFields] = useState<TaskFields>({
    statusId: draft.statusId ?? "",
    assigneeId: draft.assigneeId ?? "",
    ...NOTHING_CHOSEN,
    mergeInto: "",
    priority: 0,
    labelIds: draft.labelIds ?? [],
    epicId: draft.epicId ?? "",
    parentId: shared ? "" : (draft.parentId ?? ""),
    dueOn: "",
    templateId: "",
  });

  // What was chosen for one agent is not for another, which starts as it is set.
  const change = (patch: Partial<TaskFields>) =>
    setFields((f) => ({
      ...f,
      ...(patch.assigneeId !== undefined && patch.assigneeId !== f.assigneeId && NOTHING_CHOSEN),
      ...patch,
    }));

  function changeProject(id: string) {
    setProjectId(id);
    // Status, labels, epic, parent, template and branch belong to a project; an estimate is on its scale.
    change({
      statusId: "",
      labelIds: [],
      epicId: "",
      parentId: "",
      templateId: "",
      estimate: undefined,
      mergeInto: "",
    });
  }

  return { projectId, project: projects.find((p) => p.id === projectId), fields, change, changeProject };
}
