// The schedules of a chat: listed at its side, to add, run, pause, edit and
// delete; and, under the turn of the agent that made one, as a card, so
// that the person sees it there and can pause or delete it at once.

import { useMemo, useState } from "react";
import { Clock, MoreHorizontal, Pause, Pencil, Play, Plus, Send, Trash2 } from "lucide-react";
import { deleteSchedule, pauseSchedule, runSchedule } from "@/chats/schedule-actions";
import { ScheduleForm } from "@/chats/schedule-form";
import { standingOf, timesOf } from "@/chats/schedule-words";
import { useCan } from "@/data/access";
import { choiceOf, choiceWords, useProviders, worksWith } from "@/data/agent-models";
import { errorMessage } from "@/data/api";
import { useNow } from "@/data/live";
import { useMe, useMember, useRows } from "@/data/selectors";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { exact } from "@/lib/time";
import { toast } from "@/lib/toast";
import type { Chat, Schedule } from "@/types/chats";
import { Button, IconButton } from "@/ui/button";
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from "@/ui/menu";

/** The schedules of a chat, the oldest first. */
export function useSchedules(chat: Chat): Schedule[] {
  const all = useRows("schedules");
  return useMemo(
    () => all.filter((s) => s.chat_id === chat.id).sort((a, b) => a.created_at - b.created_at),
    [all, chat.id],
  );
}

/** What the reader may do to a schedule: its words and times are its person's, an admin may stop it and start it again too. */
function useMayChange(schedule: Schedule, chat: Chat) {
  const me = useMe();
  const can = useCan();
  return {
    stop: can.editMadeBy(schedule.person_id, chat.project_id),
    words: can.edit(chat.project_id) && schedule.person_id === me.user_id,
  };
}

/** What its replies are made with, in words, where that is chosen for it: a model it can't have is not what it works with. */
function useChosen(schedule: Schedule, chat: Chat): string {
  const agent = useMember(chat.agent_id);
  const providers = useProviders(agent);
  const choice = choiceOf(schedule);
  if (!agent || !(choice.program || choice.effort)) return "";
  return choiceWords(providers, worksWith(providers, agent, choice, choiceOf(chat)));
}

/** How its last times went: the last run failed, the last time was passed over, or when it last posted. */
function lastOf(schedule: Schedule): string {
  const { posted_at: posted = 0, skipped_at: skipped = 0 } = schedule;
  if (skipped > posted) return t("chats.schedule.skipped", { when: exact(skipped) });
  if (!posted) return "";
  return t(schedule.failures ? "chats.schedule.lastFailed" : "chats.schedule.last", { when: exact(posted) });
}

function ScheduleRow({ schedule, chat }: { schedule: Schedule; chat: Chat }) {
  const may = useMayChange(schedule, chat);
  const me = useMe();
  const person = useMember(schedule.person_id);
  const now = useNow(60_000);
  const [editing, setEditing] = useState(false);
  const standing = standingOf(schedule, !!chat.agent_id, now);
  const last = lastOf(schedule);
  const chosen = useChosen(schedule, chat);
  const paused = !!schedule.paused_at;
  return (
    <li className="flex items-start gap-2 rounded-md px-1.5 py-1.5" data-schedule={schedule.id}>
      <div className="min-w-0 flex-1">
        <p className={cx("line-clamp-2 text-sm [overflow-wrap:anywhere]", paused ? "text-ink-3" : "text-ink")}>
          {schedule.body}
        </p>
        <p className="text-xs text-ink-2">
          {timesOf(schedule.timing)}
          {chosen && ` · ${chosen}`}
          {schedule.person_id !== me.user_id && person && ` · ${t("chats.schedule.for", { name: person.name })}`}
        </p>
        <p className={cx("text-xs", standing.bad ? "text-danger" : "text-ink-3")}>{standing.text}</p>
        {last && <p className="text-xs text-ink-3">{last}</p>}
      </div>
      {may.stop && (
        <Menu>
          <MenuTrigger asChild>
            <IconButton label={t("chats.schedule.actions")} size="sm" className="max-md:size-9">
              <MoreHorizontal className="size-3.5" />
            </IconButton>
          </MenuTrigger>
          <MenuContent align="end">
            {may.words && chat.agent_id && (
              <MenuItem
                icon={<Send />}
                onSelect={() => void runSchedule(schedule).catch((err) => toast.error(errorMessage(err)))}
              >
                {t("chats.schedule.runNow")}
              </MenuItem>
            )}
            <MenuItem icon={paused ? <Play /> : <Pause />} onSelect={() => pauseSchedule(schedule, !paused)}>
              {t(paused ? "chats.schedule.resume" : "chats.schedule.pause")}
            </MenuItem>
            {may.words && (
              <MenuItem icon={<Pencil />} onSelect={() => setEditing(true)}>
                {t("common.edit")}
              </MenuItem>
            )}
            <MenuSeparator />
            <MenuItem danger icon={<Trash2 />} onSelect={() => deleteSchedule(schedule)}>
              {t("s.delete")}
            </MenuItem>
          </MenuContent>
        </Menu>
      )}
      {editing && <ScheduleForm chat={chat} schedule={schedule} onClose={() => setEditing(false)} />}
    </li>
  );
}

/** "Schedules", at the chat's side. */
export function ChatSchedules({ chat }: { chat: Chat }) {
  const schedules = useSchedules(chat);
  const can = useCan();
  const [adding, setAdding] = useState(false);
  return (
    <section aria-labelledby="chat-schedules">
      <div className="mb-1 flex items-center justify-between">
        <h3 id="chat-schedules" className="text-xs font-medium text-ink-3">
          {t("chats.schedules")}
        </h3>
        {can.keepChat(chat) && (
          <IconButton
            label={t("chats.schedule.new")}
            size="sm"
            className="max-md:size-9"
            onClick={() => setAdding(true)}
          >
            <Plus className="size-3.5" />
          </IconButton>
        )}
      </div>
      {schedules.length === 0 ? (
        <p className="text-xs text-ink-2">{t("chats.schedule.none")}</p>
      ) : (
        <ul className="-mx-1.5 flex flex-col">
          {schedules.map((schedule) => (
            <ScheduleRow key={schedule.id} schedule={schedule} chat={chat} />
          ))}
        </ul>
      )}
      {adding && <ScheduleForm chat={chat} onClose={() => setAdding(false)} />}
    </section>
  );
}

/** A schedule an agent made, under the turn it made it in. */
export function ScheduleCard({ schedule, chat }: { schedule: Schedule; chat: Chat }) {
  const may = useMayChange(schedule, chat);
  const paused = !!schedule.paused_at;
  return (
    <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 rounded-lg border border-line bg-surface px-3 py-2 text-sm">
      <Clock className="size-4 shrink-0 text-ink-3" aria-hidden />
      <span className="min-w-0 flex-1 truncate text-ink">{schedule.body}</span>
      <span className="shrink-0 text-xs text-ink-2">
        {paused ? t("chats.schedule.paused") : timesOf(schedule.timing)}
      </span>
      {may.stop && (
        <span className="flex shrink-0 gap-1">
          <Button variant="ghost" size="sm" onClick={() => pauseSchedule(schedule, !paused)}>
            {t(paused ? "chats.schedule.resume" : "chats.schedule.pause")}
          </Button>
          <Button variant="ghost" size="sm" className="text-danger" onClick={() => deleteSchedule(schedule)}>
            {t("s.delete")}
          </Button>
        </span>
      )}
    </div>
  );
}
