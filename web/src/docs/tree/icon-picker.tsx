import type { ReactNode } from "react";
import { t } from "@/lib/i18n";
import { updateDoc } from "@/docs/actions";
import { EmojiGrid } from "@/ui/emoji-grid";
import { Popover, PopoverContent, PopoverTrigger } from "@/ui/popover";

interface Props {
  docId: string;
  current?: string;
  children: ReactNode;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}

/** Pick an emoji for a page, type any other one, or take the icon away. */
export function IconPicker({ docId, current, children, open, onOpenChange }: Props) {
  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverTrigger asChild>{children}</PopoverTrigger>
      <PopoverContent aria-label={t("icon.pick")} className="w-64 p-2">
        <EmojiGrid
          current={current}
          onPick={(icon) => updateDoc(docId, { icon })}
          onClose={() => onOpenChange?.(false)}
        />
      </PopoverContent>
    </Popover>
  );
}
