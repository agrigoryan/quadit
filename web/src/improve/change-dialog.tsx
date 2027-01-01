// Changes an improvement that runs: when it stops, and which agent works on
// it with what model.

import { changeImproving, type Improving } from "@/improve/data";
import { LIMIT_FIELDS } from "@/improve/limit-fields";
import { SettingsFields, useSettings } from "@/improve/settings-fields";
import { t } from "@/lib/i18n";
import { useFieldErrors } from "@/ui/form";
import { FormDialog } from "@/ui/form-dialog";

export function ChangeDialog({ of, onClose }: { of: Improving; onClose: () => void }) {
  const typed = useSettings(of, of.imp.limits);
  const errors = useFieldErrors(LIMIT_FIELDS);
  const { settings } = typed;
  return (
    <FormDialog
      title={t("improve.change.title")}
      description={t("improve.change.lead")}
      submit={t("common.save")}
      ready={!!settings}
      errors={errors}
      onSubmit={async () => {
        if (settings) await changeImproving(of, settings);
      }}
      onClose={onClose}
    >
      <SettingsFields of={typed} unit={of.imp.measure?.unit} refused={errors.fields} />
    </FormDialog>
  );
}
