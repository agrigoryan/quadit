// Settings → Emoji: the workspace's own emoji, each an image uploaded once
// and used as an icon anywhere; adding one, and taking one away. What uses
// one taken away shows its fallback (ui/icon.tsx) until it is put back.

import { Trash2 } from "lucide-react";
import { useCan } from "@/data/access";
import { send } from "@/data/mutate";
import { useCustomEmoji, useMember } from "@/data/selectors";
import { t } from "@/lib/i18n";
import { useSettingsBase } from "@/settings/base";
import type { CustomEmoji } from "@/types/core";
import { IconButton } from "@/ui/button";
import { EmojiUpload } from "@/ui/emoji-upload";
import { customEmojiSrc } from "@/ui/icon";
import { EmptyRow, Page, Row, Rows } from "@/ui/page-layout";

function EmojiRow({ emoji }: { emoji: CustomEmoji }) {
  const by = useMember(emoji.created_by);
  const can = useCan();
  return (
    <Row
      lead={<img src={customEmojiSrc(emoji)} alt="" className="size-7 rounded-sm object-cover" />}
      title={`:${emoji.name}:`}
      sub={by && t("emoji.addedBy", { name: by.name })}
      actions={
        can.editMadeBy(emoji.created_by) && (
          <IconButton
            label={t("emoji.delete", { name: emoji.name })}
            variant="ghost"
            onClick={() =>
              send({ type: "emoji.delete", args: { id: emoji.id } }, (tx) =>
                tx.patch("emoji", emoji.id, { deleted_at: Date.now() }),
              )
            }
          >
            <Trash2 className="size-4" />
          </IconButton>
        )
      }
    />
  );
}

export function EmojiPage() {
  const base = useSettingsBase();
  const all = useCustomEmoji();
  const can = useCan();
  return (
    <Page title={t("settings.nav.emoji")} lead={t("emoji.lead")} back={base}>
      {can.write && <EmojiUpload onAdded={() => {}} />}
      {all.length === 0 ? (
        <EmptyRow>{t("emoji.none")}</EmptyRow>
      ) : (
        <Rows>
          {all.map((emoji) => (
            <EmojiRow key={emoji.id} emoji={emoji} />
          ))}
        </Rows>
      )}
    </Page>
  );
}
