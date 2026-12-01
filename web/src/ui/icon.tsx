// An icon as one is picked for a project, an epic or a page: an emoji, or
// one of the workspace's own emoji, kept as "emoji:" and its id, drawn as
// its image. Anything else (no icon, text from before icons were emoji, a
// custom emoji in the trash or whose image does not load) is drawn as what
// the caller falls back to.

import { type ReactNode, useState } from "react";
import { useRow } from "@/data/selectors";
import { isEmoji } from "@/lib/emoji";
import type { CustomEmoji } from "@/types/core";

const CUSTOM = "emoji:";

/** The icon that names a custom emoji. */
export const customEmojiIcon = (emoji: Pick<CustomEmoji, "id">) => CUSTOM + emoji.id;

/** Where a custom emoji's image is: its file, under its name. */
export const customEmojiSrc = (emoji: Pick<CustomEmoji, "file_id" | "name">) =>
  `/f/${emoji.file_id}/${encodeURIComponent(emoji.name)}`;

/** The custom emoji an icon names, while it is out of the trash. */
export function useCustomEmojiOf(icon: string | undefined): CustomEmoji | undefined {
  return useRow("emoji", icon?.startsWith(CUSTOM) ? icon.slice(CUSTOM.length) : undefined);
}

/** Whether an icon draws as something of its own, not as what its caller falls back to. */
export const drawsIcon = (icon: string | undefined, custom: CustomEmoji | undefined) =>
  !!custom || (!!icon && isEmoji(icon));

interface Props {
  icon: string | undefined;
  /** What is drawn when the icon draws nothing. */
  fallback?: ReactNode;
  /** The image's words; its :name: when left out. */
  alt?: string;
}

/**
 * The icon in a box the caller sizes: an emoji as text in the box's font
 * size, a custom emoji's image filling the box.
 */
export function IconValue({ icon, fallback = null, alt }: Props) {
  const custom = useCustomEmojiOf(icon);
  // The image that would not load: its fallback stands in until another is named.
  const [broken, setBroken] = useState<string | null>(null);
  if (custom) {
    const src = customEmojiSrc(custom);
    if (broken !== src) {
      return (
        <img
          src={src}
          alt={alt ?? `:${custom.name}:`}
          draggable={false}
          onError={() => setBroken(src)}
          className="size-full object-cover"
        />
      );
    }
  } else if (icon && isEmoji(icon)) {
    return <>{icon}</>;
  }
  return <>{fallback}</>;
}
