// An icon as one is picked for a project, an epic or a page: one of the
// workspace's own emoji, kept as "emoji:" and its id and drawn as its
// image, or text (an emoji, or whatever was typed before icons were
// emoji), drawn as it is. A custom emoji in the trash, or whose image does
// not load, is drawn as what the caller falls back to, as is no icon.

import { type ReactNode, useState } from "react";
import { useRow } from "@/data/selectors";
import { cx } from "@/lib/cx";
import { isEmoji } from "@/lib/emoji";
import type { CustomEmoji } from "@/types/core";

const CUSTOM = "emoji:";

/** The icon that names a custom emoji. */
export const customEmojiIcon = (emoji: Pick<CustomEmoji, "id">) => CUSTOM + emoji.id;

/** Where a custom emoji's image is: its file, under its name. */
export const customEmojiSrc = (emoji: Pick<CustomEmoji, "file_id" | "name">) =>
  `/f/${emoji.file_id}/${encodeURIComponent(emoji.name)}`;

/** Whether an icon names one of the workspace's own emoji. */
export const isCustomIcon = (icon: string | undefined) => !!icon?.startsWith(CUSTOM);

/** The custom emoji an icon names, while it is out of the trash. */
export function useCustomEmojiOf(icon: string | undefined): CustomEmoji | undefined {
  return useRow("emoji", isCustomIcon(icon) ? icon?.slice(CUSTOM.length) : undefined);
}

/** Whether an icon draws as something of its own (its text, or the image of an emoji that is there), not as its caller's fallback. */
export const drawsIcon = (icon: string | undefined, custom: CustomEmoji | undefined) =>
  !!icon && (!isCustomIcon(icon) || !!custom);

/**
 * The icon a project shows: as any, except that text other than an emoji
 * (a project's icon from before) draws nothing, so its key's letters show.
 */
export const projectIcon = (icon: string | undefined) =>
  icon && (isCustomIcon(icon) || isEmoji(icon)) ? icon : undefined;

/** An icon inline with a title (a database row's), the size of a letter; nothing when it draws nothing. */
export function InlineIcon({ icon, className }: { icon: string | undefined; className?: string }) {
  const custom = useCustomEmojiOf(icon);
  if (!drawsIcon(icon, custom)) return null;
  return (
    <span className={cx("inline-flex size-[1.1em] shrink-0 items-center justify-center align-[-0.15em]", className)}>
      <IconValue icon={icon} />
    </span>
  );
}

interface Props {
  icon: string | undefined;
  /** What is drawn when the icon draws nothing. */
  fallback?: ReactNode;
  /** The image's words; its :name: when left out. */
  alt?: string;
}

/**
 * The icon in a box the caller sizes: text in the box's font size, a custom
 * emoji's image filling the box.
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
          className="size-full rounded-[inherit] object-cover"
        />
      );
    }
  } else if (icon && !isCustomIcon(icon)) {
    return <>{icon}</>;
  }
  return <>{fallback}</>;
}
