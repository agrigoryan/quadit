// An epic's colour and icon, picked together in one popover: the colour
// swatches on top, the emoji under them. The page and the dialog open it.

import { type ReactNode, useState } from "react";
import { t } from "@/lib/i18n";
import type { Epic } from "@/types/core";
import { ColorPicker } from "@/ui/color-picker";
import { EmojiGrid } from "@/ui/emoji-grid";
import { Popover, PopoverContent, PopoverTrigger } from "@/ui/popover";

interface Props {
  look: Pick<Epic, "color" | "icon">;
  /** Called with the one field that changed; an icon taken away is "". */
  onChange: (patch: { color: string } | { icon: string }) => void;
  /** The button that opens it. */
  children: ReactNode;
}

export function EpicLookPicker({ look, onChange, children }: Props) {
  const [open, setOpen] = useState(false);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>{children}</PopoverTrigger>
      <PopoverContent aria-label={t("epic.look")} className="w-64 p-2">
        <p className="mb-1.5 px-0.5 text-xs font-medium text-ink-3">{t("epic.color")}</p>
        <div className="px-0.5 pb-2">
          <ColorPicker value={look.color ?? ""} onChange={(color) => onChange({ color })} label={t("epic.color")} />
        </div>
        <p className="mb-1.5 border-t border-line px-0.5 pt-2 text-xs font-medium text-ink-3">{t("epic.icon")}</p>
        <EmojiGrid current={look.icon} onPick={(icon) => onChange({ icon })} onClose={() => setOpen(false)} />
      </PopoverContent>
    </Popover>
  );
}
