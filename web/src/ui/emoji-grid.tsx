// Picking an icon: one emoji from a short, useful set, any other typed into
// the box, or none. It sits inside a popover (ui/popover) and closes it when
// an icon is taken.

import { t } from "@/lib/i18n";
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

export function EmojiGrid({ current, onPick, onClose }: Props) {
  return (
    <>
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
