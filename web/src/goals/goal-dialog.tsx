// The dialog in which a person writes an epic's promises themselves, or
// changes them: saved, the list is agreed.

import { useState } from "react";
import { Plus, X } from "lucide-react";
import { agreeGoal } from "@/goals/data";
import { t } from "@/lib/i18n";
import { newId } from "@/lib/ids";
import type { Epic } from "@/types/core";
import { Button, IconButton } from "@/ui/button";
import { FormField, NativeSelect, useFieldErrors } from "@/ui/form";
import { FormDialog } from "@/ui/form-dialog";
import { Input } from "@/ui/input";

interface Line {
  id: string;
  /** The number of a promise there is already. */
  n?: number;
  text: string;
  proof: string;
}

const empty = (): Line => ({ id: newId(), text: "", proof: "" });

export function GoalDialog({ epic, onClose }: { epic: Epic; onClose: () => void }) {
  const goal = epic.goal;
  // A list still asked is the newer one.
  const from = goal?.asked ?? goal;
  const [lines, setLines] = useState<Line[]>(() => {
    const now = (from?.promises ?? []).map((p) => ({ id: newId(), n: p.n, text: p.text, proof: p.proof ?? "" }));
    return now.length > 0 ? now : [empty()];
  });
  const [leftOut, setLeftOut] = useState(from?.left_out ?? "");
  const [review, setReview] = useState(goal?.asked?.review || goal?.review || "");
  const errors = useFieldErrors(["promises"]);
  const set = (id: string, patch: Partial<Line>) =>
    setLines((all) => all.map((l) => (l.id === id ? { ...l, ...patch } : l)));
  const kept = lines.filter((l) => l.text.trim());

  return (
    <FormDialog
      title={t("goals.dialog.title", { name: epic.name })}
      description={t("goals.dialog.lead")}
      submit={t("common.save")}
      // An epic that has a goal may be left without one.
      ready={kept.length > 0 || !!goal}
      errors={errors}
      onSubmit={() =>
        agreeGoal({
          epic: epic.id,
          promises: kept.map(({ n, text, proof }) => ({
            ...(n ? { n } : {}),
            text: text.trim(),
            proof: proof.trim(),
          })),
          left_out: leftOut.trim(),
          review: review || null,
        })
      }
      onClose={onClose}
    >
      <FormField label={t("goals.promises")} error={errors.fields.promises}>
        <ol className="flex flex-col gap-2">
          {lines.map((line, i) => (
            <li key={line.id} className="flex items-center gap-2">
              <Input
                value={line.text}
                aria-label={t("goals.dialog.promise", { n: i + 1 })}
                placeholder={t("goals.dialog.promisePlaceholder")}
                maxLength={500}
                className="min-w-0 flex-[3]"
                onChange={(e) => set(line.id, { text: e.target.value })}
              />
              <Input
                value={line.proof}
                aria-label={t("goals.dialog.proof", { n: i + 1 })}
                placeholder={t("goals.dialog.proofPlaceholder")}
                maxLength={500}
                className="min-w-0 flex-1"
                onChange={(e) => set(line.id, { proof: e.target.value })}
              />
              <IconButton
                label={t("goals.dialog.remove", { n: i + 1 })}
                size="sm"
                onClick={() => setLines((all) => all.filter((l) => l.id !== line.id))}
              >
                <X className="size-3.5" />
              </IconButton>
            </li>
          ))}
        </ol>
      </FormField>
      <div>
        <Button variant="ghost" size="sm" onClick={() => setLines((all) => [...all, empty()])}>
          <Plus className="size-3.5" aria-hidden />
          {t("goals.dialog.add")}
        </Button>
      </div>
      <FormField label={t("goals.dialog.leftOut")} htmlFor="goal-left-out">
        <Input id="goal-left-out" value={leftOut} onChange={(e) => setLeftOut(e.target.value)} />
      </FormField>
      <FormField label={t("goals.dialog.review")} htmlFor="goal-review">
        <NativeSelect
          id="goal-review"
          value={review}
          onChange={setReview}
          options={[
            { value: "", label: t("reviews.wish.default") },
            { value: "yes", label: t("goals.reviewEach") },
            { value: "no", label: t("reviews.wish.no") },
          ]}
        />
      </FormField>
    </FormDialog>
  );
}
