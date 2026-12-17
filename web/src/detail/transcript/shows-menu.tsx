// The timeline's own menu for how much of agents' work shows: the same
// setting Account settings has.

import { Eye } from "lucide-react";
import { t } from "@/lib/i18n";
import type { TranscriptShows } from "@/types/transcript";
import { setTranscriptShows, transcriptShows, useTranscriptShows } from "@/detail/transcript/shows";
import { IconButton } from "@/ui/button";
import { Menu, MenuContent, MenuLabel, MenuRadioGroup, MenuRadioItem, MenuTrigger } from "@/ui/menu";

const isShows = (value: string): value is TranscriptShows => transcriptShows.some((choice) => choice === value);

export function ShowsMenu() {
  const shows = useTranscriptShows();
  return (
    <Menu>
      <MenuTrigger asChild>
        <IconButton label={t("transcript.shows")} size="sm" className="max-md:size-9">
          <Eye className="size-3.5" />
        </IconButton>
      </MenuTrigger>
      <MenuContent align="end" className="w-64">
        <MenuLabel>{t("transcript.shows")}</MenuLabel>
        <MenuRadioGroup
          value={shows}
          onValueChange={(value) => {
            if (isShows(value)) void setTranscriptShows(value);
          }}
        >
          {transcriptShows.map((choice) => (
            <MenuRadioItem key={choice} value={choice}>
              {t(`transcript.shows.${choice}`)}
            </MenuRadioItem>
          ))}
        </MenuRadioGroup>
      </MenuContent>
    </Menu>
  );
}
