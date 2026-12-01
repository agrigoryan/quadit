import { useState } from "react";
import { t } from "@/lib/i18n";
import { isEmoji } from "@/lib/emoji";
import { ColorPicker } from "@/ui/color-picker";
import { EmojiGrid } from "@/ui/emoji-grid";
import { type FieldErrors, FormField } from "@/ui/form";
import { Input, Textarea } from "@/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/ui/popover";
import { ProjectGlyph } from "@/ui/project-glyph";

export interface ProjectDraft {
  key: string;
  name: string;
  icon: string;
  color: string;
  description: string;
}

export const PROJECT_FIELDS = ["key", "name", "icon", "color", "description"];
export const KEY_RE = /^[A-Z][A-Z0-9]{1,9}$/;

/** A key made from a name: the first letters of its words, or its first three letters. */
function keyFrom(name: string): string {
  const words = name
    .toUpperCase()
    .replace(/[^A-Z0-9 ]/g, "")
    .split(/\s+/)
    .filter(Boolean);
  const key = words.length > 1 ? words.map((w) => w[0]).join("") : (words[0] ?? "").slice(0, 3);
  return key.replace(/^[0-9]+/, "").slice(0, 10);
}

interface Props {
  draft: ProjectDraft;
  set: (patch: Partial<ProjectDraft>) => void;
  errors: FieldErrors;
  /** The key the project has now; changing it gets a warning. */
  currentKey?: string;
  disabled?: boolean;
}

export function ProjectFields({ draft, set, errors, currentKey, disabled }: Props) {
  const keyChanged = !!currentKey && draft.key !== currentKey;
  const [picking, setPicking] = useState(false);
  return (
    <div className="flex flex-col gap-3.5">
      {/* The icon, then the name, as the project shows them everywhere; the key last (below on a phone). */}
      <div className="grid grid-cols-[2rem_1fr] gap-3.5 sm:grid-cols-[2rem_1fr_8rem]">
        <FormField label={t("project.icon")} htmlFor="project-icon" error={errors.fields.icon}>
          <Popover open={picking} onOpenChange={setPicking}>
            <PopoverTrigger asChild>
              <button
                id="project-icon"
                type="button"
                disabled={disabled}
                className="flex size-8 items-center justify-center rounded-md border border-line-strong bg-surface transition-colors hover:border-ink-3 disabled:opacity-60 data-[state=open]:border-accent"
              >
                <ProjectGlyph
                  project={{ key: draft.key || "?", name: draft.name, color: draft.color, icon: draft.icon }}
                />
              </button>
            </PopoverTrigger>
            <PopoverContent aria-label={t("icon.pick")} className="w-64 p-2">
              {/* An icon from before icons were emoji shows as the key's letters: say what it is and that it can go. */}
              {draft.icon && !isEmoji(draft.icon) && (
                <p className="mb-2 px-0.5 text-xs text-ink-3">{t("project.iconNotEmoji", { icon: draft.icon })}</p>
              )}
              <EmojiGrid current={draft.icon} onPick={(icon) => set({ icon })} onClose={() => setPicking(false)} />
            </PopoverContent>
          </Popover>
        </FormField>
        <FormField label={t("project.name")} htmlFor="project-name" error={errors.fields.name}>
          <Input
            id="project-name"
            value={draft.name}
            disabled={disabled}
            maxLength={80}
            onChange={(e) => {
              const name = e.target.value;
              // Until the key is typed by hand it follows the name.
              set(!currentKey && draft.key === keyFrom(draft.name) ? { name, key: keyFrom(name) } : { name });
            }}
          />
        </FormField>
        <FormField
          label={t("project.key")}
          htmlFor="project-key"
          error={errors.fields.key}
          className="max-sm:col-span-2"
        >
          <Input
            id="project-key"
            value={draft.key}
            disabled={disabled}
            maxLength={10}
            autoCapitalize="characters"
            spellCheck={false}
            className="font-mono uppercase"
            onChange={(e) => set({ key: e.target.value.toUpperCase().replace(/[^A-Z0-9]/g, "") })}
          />
        </FormField>
      </div>
      {!errors.fields.key && (
        <p className={keyChanged ? "-mt-2 text-xs text-wait" : "-mt-2 text-xs text-ink-3"}>
          {keyChanged ? t("project.keyChange") : t("project.keyHint", { key: draft.key || "KEY" })}
        </p>
      )}
      <FormField label={t("project.color")} error={errors.fields.color}>
        <ColorPicker
          value={draft.color}
          onChange={(color) => set({ color })}
          label={t("project.color")}
          disabled={disabled}
        />
      </FormField>
      <FormField label={t("project.description")} htmlFor="project-desc" error={errors.fields.description}>
        <Textarea
          id="project-desc"
          rows={2}
          value={draft.description}
          disabled={disabled}
          onChange={(e) => set({ description: e.target.value })}
        />
      </FormField>
    </div>
  );
}
