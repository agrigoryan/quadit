// The form of a schedule: what Quadit posts in the chat, when, and what the
// agent answers it with. Its times are on the clock of whoever makes it, and
// one edited keeps its own.

import { useState } from "react";
import { useAnsweringAgent } from "@/chats/chat-agent";
import { addSchedule, editSchedule } from "@/chats/schedule-actions";
import { dayName, WEEKDAYS } from "@/chats/schedule-words";
import { useModelsFor, worksWith } from "@/data/agent-models";
import { t } from "@/lib/i18n";
import { browserZone, todayIn } from "@/lib/time";
import type { Chat, Schedule, Timing } from "@/types/chats";
import { DateField } from "@/ui/date-picker";
import { Checkbox, FormField, NativeSelect, refuse, useFieldErrors } from "@/ui/form";
import { FormDialog } from "@/ui/form-dialog";
import { Input, Textarea } from "@/ui/input";
import { ModelPicker } from "@/ui/model-picker";

const KINDS = ["daily", "every", "monthly", "once"] as const;

interface Props {
  chat: Chat;
  /** The schedule to edit; none to make one. */
  schedule?: Schedule;
  onClose: () => void;
}

export function ScheduleForm({ chat, schedule, onClose }: Props) {
  const was = schedule?.timing;
  const zone = was?.zone || browserZone();
  const agent = useAnsweringAgent(chat);
  const [body, setBody] = useState(schedule?.body ?? "");
  const [kind, setKind] = useState<string>(was?.kind ?? "daily");
  const [time, setTime] = useState(was?.time ?? "09:00");
  const [days, setDays] = useState<string[]>(was?.days?.length ? was.days : WEEKDAYS);
  const [dayOfMonth, setDayOfMonth] = useState(String(was?.day ?? 1));
  const [date, setDate] = useState(was?.date ?? todayIn(zone));
  const inHours = (was?.minutes ?? 60) % 60 === 0;
  const [unit, setUnit] = useState(inHours ? "hours" : "minutes");
  const [amount, setAmount] = useState(String((was?.minutes ?? 60) / (inHours ? 60 : 1)));
  const models = useModelsFor(agent);
  const [opened] = useState({ model: schedule?.model ?? "", effort: schedule?.effort ?? "" });
  const [choice, setChoice] = useState(opened);
  const errors = useFieldErrors(["body", "timing", "model"]);

  function timing(): Timing {
    switch (kind) {
      case "every":
        return { kind, minutes: Math.round(Number(amount) * (unit === "hours" ? 60 : 1)), zone };
      case "monthly":
        return { kind, day: Number(dayOfMonth), time, zone };
      case "once":
        return { kind, date, time, zone };
      default: {
        if (days.length === 0) refuse("timing", t("chats.schedule.noDays"));
        const picked = WEEKDAYS.filter((day) => days.includes(day));
        return { kind: "daily", time, zone, ...(picked.length < WEEKDAYS.length && { days: picked }) };
      }
    }
  }

  async function submit() {
    if (!body.trim()) refuse("body", t("chats.schedule.noBody"));
    // Left as it was, the choice is not sent: it may have been changed elsewhere meanwhile.
    const chosen = choice.model !== opened.model || choice.effort !== opened.effort ? choice : {};
    if (schedule) await editSchedule(schedule, body.trim(), timing(), chosen);
    else await addSchedule(chat, body.trim(), timing(), choice, agent?.user_id);
    onClose();
  }

  return (
    <FormDialog
      title={t(schedule ? "chats.schedule.edit" : "chats.schedule.new")}
      description={t("chats.schedule.lead")}
      submit={t(schedule ? "common.save" : "chats.schedule.create")}
      errors={errors}
      onSubmit={submit}
      onClose={onClose}
    >
      <FormField label={t("chats.schedule.body")} htmlFor="schedule-body" error={errors.fields.body}>
        <Textarea
          id="schedule-body"
          autoFocus
          autoGrow
          rows={3}
          placeholder={t("chats.schedule.bodyExample")}
          value={body}
          onChange={(e) => {
            setBody(e.target.value);
            errors.set("body", "");
          }}
        />
      </FormField>
      <FormField label={t("chats.schedule.when")} htmlFor="schedule-kind" error={errors.fields.timing}>
        <NativeSelect
          id="schedule-kind"
          value={kind}
          onChange={(next) => {
            setKind(next);
            errors.set("timing", "");
          }}
          options={KINDS.map((value) => ({ value, label: t(`chats.schedule.kind.${value}`) }))}
        />
      </FormField>
      {kind === "daily" && (
        <fieldset className="flex flex-wrap gap-x-4 gap-y-2">
          <legend className="sr-only">{t("chats.schedule.days")}</legend>
          {WEEKDAYS.map((day) => (
            <Checkbox
              key={day}
              checked={days.includes(day)}
              onChange={(on) => {
                setDays(on ? [...days, day] : days.filter((d) => d !== day));
                errors.set("timing", "");
              }}
            >
              {dayName(day)}
            </Checkbox>
          ))}
        </fieldset>
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        {kind === "every" && (
          <>
            <FormField label={t("chats.schedule.amount")} htmlFor="schedule-amount" hint={t("chats.schedule.shortest")}>
              <Input
                id="schedule-amount"
                type="number"
                min={unit === "hours" ? 1 : 15}
                step={1}
                required
                value={amount}
                onChange={(e) => setAmount(e.target.value)}
              />
            </FormField>
            <FormField label={t("chats.schedule.unit")} htmlFor="schedule-unit">
              <NativeSelect
                id="schedule-unit"
                value={unit}
                onChange={setUnit}
                options={[
                  { value: "hours", label: t("chats.schedule.hours") },
                  { value: "minutes", label: t("chats.schedule.minutes") },
                ]}
              />
            </FormField>
          </>
        )}
        {kind === "monthly" && (
          <FormField
            label={t("chats.schedule.dayOfMonth")}
            htmlFor="schedule-day"
            hint={Number(dayOfMonth) > 28 ? t("chats.schedule.shortMonths") : undefined}
          >
            <Input
              id="schedule-day"
              type="number"
              min={1}
              max={31}
              step={1}
              required
              value={dayOfMonth}
              onChange={(e) => setDayOfMonth(e.target.value)}
            />
          </FormField>
        )}
        {kind === "once" && (
          <FormField label={t("chats.schedule.date")} htmlFor="schedule-date">
            <DateField
              id="schedule-date"
              label={t("chats.schedule.date")}
              value={date}
              min={todayIn(zone)}
              onChange={(day) => setDate(day ?? todayIn(zone))}
            />
          </FormField>
        )}
        {kind !== "every" && (
          <FormField
            label={t("chats.schedule.time")}
            htmlFor="schedule-time"
            hint={t("chats.schedule.zone", { zone: zone.replace(/_/g, " ") })}
          >
            <Input id="schedule-time" type="time" required value={time} onChange={(e) => setTime(e.target.value)} />
          </FormField>
        )}
      </div>
      {agent && (
        <FormField label={t("agent.model")} htmlFor="schedule-model" error={errors.fields.model}>
          <ModelPicker
            id="schedule-model"
            models={models}
            base={{
              model: worksWith(models, agent, chat.model ?? "", "").model,
              effort: chat.effort || agent.effort,
            }}
            own={t("works.ownChat")}
            {...choice}
            look="field"
            onPick={setChoice}
          />
        </FormField>
      )}
    </FormDialog>
  );
}
