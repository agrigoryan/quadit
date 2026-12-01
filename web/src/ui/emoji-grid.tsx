// Picking an icon: one of the workspace's own emoji (found by name, or
// uploaded here), one emoji from a short, useful set, any other typed into
// the box, or none. It sits inside a popover (ui/popover) and closes it when
// an icon is taken.

import { useState } from "react";
import { useCustomEmoji } from "@/data/selectors";
import { t } from "@/lib/i18n";
import type { CustomEmoji } from "@/types/core";
import { customEmojiIcon, customEmojiSrc } from "@/ui/icon";
import { EmojiUpload } from "@/ui/emoji-upload";
import { PopoverClose } from "@/ui/popover";

const EMOJI =
  "📄 📝 📌 📎 📚 📖 🗂️ 🗒️ 📋 📊 📈 🗓️ ✅ ☑️ ⭐ 💡 🔥 🚀 🎯 🏁 🧭 🗺️ 🧪 🔬 🛠️ ⚙️ 🧩 🧱 🐛 🔒 🔑 💬 📣 🤝 👥 🧠 🤖 👾 🎮 🕹️ 🎨 🖌️ 🎬 🎵 🎧 📷 🌍 🌱 🌊 ⚡ ❄️ ☀️ 🌙 ❤️ 💎 🏆 🎁 🍀 🍎 ☕ 🏠 🏢 💰 🧾 ✈️ 🚧 ⚠️ ❓ ❗ 🔗 🧵 📦".split(
    " ",
  );

interface Props {
  current?: string;
  /** Called with the emoji taken, or "" to take the icon away. */
  onPick: (icon: string) => void;
  /** Closes the popover after an emoji is typed; a click on the grid closes it by itself. */
  onClose?: () => void;
}

/** The workspace's own emoji, those whose name has what is typed, and the way to add one. */
function CustomSection({ current, onPick, onClose }: Props) {
  const all = useCustomEmoji();
  const [query, setQuery] = useState("");
  const words = query.trim().toLowerCase().replace(/:/g, "");
  const shown = words ? all.filter((e) => e.name.includes(words)) : all;
  const added = (emoji: CustomEmoji) => {
    onPick(customEmojiIcon(emoji));
    onClose?.();
  };
  return (
    <section aria-label={t("emoji.custom")} className="mb-2 border-b border-line pb-2">
      <div className="mb-1.5 flex items-center gap-2">
        <h3 className="px-0.5 text-xs font-medium text-ink-3">{t("emoji.custom")}</h3>
        {all.length > 0 && (
          <input
            type="search"
            aria-label={t("emoji.search")}
            placeholder={t("emoji.search")}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="h-6 min-w-0 flex-1 rounded-md border border-line-strong bg-surface px-1.5 text-xs outline-none focus:border-accent"
          />
        )}
      </div>
      {all.length === 0 ? (
        <p className="px-0.5 pb-1.5 text-xs text-ink-3">{t("emoji.none")}</p>
      ) : shown.length === 0 ? (
        <p className="px-0.5 pb-1.5 text-xs text-ink-3">{t("emoji.noMatch")}</p>
      ) : (
        <div className="mb-1.5 grid max-h-32 grid-cols-8 gap-0.5 overflow-y-auto">
          {shown.map((emoji) => (
            <PopoverClose asChild key={emoji.id}>
              <button
                type="button"
                aria-label={`:${emoji.name}:`}
                title={`:${emoji.name}:`}
                aria-pressed={customEmojiIcon(emoji) === current}
                className="flex size-7 items-center justify-center rounded-sm hover:bg-hover aria-pressed:bg-press"
                onClick={() => onPick(customEmojiIcon(emoji))}
              >
                <img src={customEmojiSrc(emoji)} alt="" className="size-5 object-cover" draggable={false} />
              </button>
            </PopoverClose>
          ))}
        </div>
      )}
      <EmojiUpload onAdded={added} />
    </section>
  );
}

export function EmojiGrid({ current, onPick, onClose }: Props) {
  return (
    <>
      <CustomSection current={current} onPick={onPick} onClose={onClose} />
      <div className="grid grid-cols-8 gap-0.5">
        {EMOJI.map((emoji) => (
          <PopoverClose asChild key={emoji}>
            <button
              type="button"
              aria-pressed={emoji === current}
              className="flex size-7 items-center justify-center rounded-sm text-base hover:bg-hover aria-pressed:bg-press"
              onClick={() => onPick(emoji)}
            >
              {emoji}
            </button>
          </PopoverClose>
        ))}
      </div>
      <div className="mt-2 flex items-center gap-2 border-t border-line pt-2">
        <input
          aria-label={t("icon.type")}
          placeholder={t("icon.type")}
          maxLength={8}
          className="h-7 min-w-0 flex-1 rounded-md border border-line-strong bg-surface px-2 text-sm outline-none focus:border-accent"
          onKeyDown={(e) => {
            const value = e.currentTarget.value.trim();
            if (e.key === "Enter" && value) {
              e.preventDefault();
              onPick(value);
              onClose?.();
              e.currentTarget.blur();
            }
          }}
        />
        {current && (
          <PopoverClose asChild>
            <button
              type="button"
              className="h-7 rounded-md px-2 text-sm text-ink-2 hover:bg-hover hover:text-ink"
              onClick={() => onPick("")}
            >
              {t("icon.remove")}
            </button>
          </PopoverClose>
        )}
      </div>
    </>
  );
}
