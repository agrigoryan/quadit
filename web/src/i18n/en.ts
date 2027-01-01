// The English dictionary, one file per part of the app. A translation is
// another object with the same keys.

import { admin } from "@/i18n/en/admin";
import { changeWords } from "@/i18n/en/change-words";
import { chats } from "@/i18n/en/chats";
import { common } from "@/i18n/en/common";
import { decisions } from "@/i18n/en/decisions";
import { detail } from "@/i18n/en/detail";
import { docs } from "@/i18n/en/docs";
import { goals } from "@/i18n/en/goals";
import { improve } from "@/i18n/en/improve";
import { insights } from "@/i18n/en/insights";
import { pages } from "@/i18n/en/pages";
import { push } from "@/i18n/en/push.gen";
import { settings } from "@/i18n/en/settings";
import { tasks } from "@/i18n/en/tasks";
import { transcript } from "@/i18n/en/transcript";
import { reviews } from "@/i18n/en/reviews";
import { worktrees } from "@/i18n/en/worktrees";

export const en = {
  ...common,
  ...tasks,
  ...detail,
  ...transcript,
  ...reviews,
  ...goals,
  ...improve,
  ...worktrees,
  ...chats,
  ...decisions,
  ...pages,
  ...settings,
  ...docs,
  ...insights,
  ...admin,
  ...push,
  ...changeWords,
};
