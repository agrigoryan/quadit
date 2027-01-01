// The one control a model and a reasoning level are chosen with, wherever
// they are: an agent's settings, a task, a chat, a schedule. A button names
// the model with its level beside it; its menu lists the models the agent's
// program offers, and a model with levels opens them in a menu at its side.
// Where there is no room for one, or no pointer to hover with, the levels
// take the list's place instead.

import { type ReactNode, type Ref, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { Check, ChevronDown, ChevronLeft, ChevronRight, Info } from "lucide-react";
import {
  type AgentModel,
  levelKept,
  levelName,
  levelsOf,
  makerOf,
  type ModelChoice,
  modelName,
  modelOf,
  worksWith,
} from "@/data/agent-models";
import { useMedia } from "@/hooks/use-media";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { MakerMark } from "@/ui/maker-mark";
import {
  Menu,
  MenuContent,
  MenuItem,
  MenuLabel,
  MenuRadioGroup,
  MenuRadioItem,
  MenuSeparator,
  MenuSub,
  MenuSubContent,
  MenuSubTrigger,
  MenuTrigger,
} from "@/ui/menu";
import { Tooltip } from "@/ui/tooltip";

const LOOKS = {
  /** In a form, as its other controls. */
  field:
    "h-8 w-full rounded-md border border-line-strong bg-surface px-2.5 text-sm transition-colors hover:border-ink-3 max-md:h-9",
  /** In the create dialog's row of pills. */
  pill: "h-7 max-w-60 rounded-md border border-line px-2 text-xs hover:bg-hover",
  /** The value of a row in a task's panel. */
  row: "-ml-1.5 h-7 max-w-full rounded-md px-1.5 text-sm hover:bg-hover max-md:h-9",
  /** Beside other small controls. */
  bare: "h-7 max-w-52 shrink-0 rounded-md px-1.5 text-xs hover:bg-hover max-md:h-9",
};

interface Props {
  /** The models the agent's program offers; none while no list is known. */
  models: AgentModel[];
  /** What holds where nothing is chosen. */
  base: Partial<ModelChoice>;
  /** What the row for nothing chosen is called: "Agent's default". */
  own: string;
  model: string;
  effort: string;
  look: keyof typeof LOOKS;
  onPick: (choice: ModelChoice) => void;
  /** Offers to name a model the list leaves out, which is then worked with as named. */
  onOther?: () => void;
  id?: string;
  disabled?: boolean;
  ref?: Ref<HTMLButtonElement>;
}

/** A row of the list: a model, or nothing chosen (id ""). */
interface Row {
  id: string;
  label: string;
  /** The model it comes to. */
  works: string;
  /** What picking it alone chooses, and the level it then works at. */
  pick: ModelChoice;
  level: string;
  levels: string[];
  /** The level that holds where none is chosen. */
  ownLevel: string;
}

function useRows({ models, base, own, model, effort }: Props) {
  const chosen = model && (modelOf(models, model)?.id ?? model);
  const row = (id: string, label: string): Row => {
    const is = id === "" ? model === "" : id === chosen;
    // The level chosen goes along to another model; back to nothing chosen, nothing stays.
    // One chosen by its other id stays named by that.
    const pick = { model: is ? model : id, effort: id === "" ? "" : levelKept(models, id, effort) };
    const works = id || (base.model ?? "");
    const at = (level: string) => levelKept(models, works, level || (base.effort ?? ""));
    return {
      id,
      label,
      works,
      pick,
      level: at(pick.effort),
      levels: levelsOf(models, works),
      ownLevel: at(""),
    };
  };
  const rowOf = (m: AgentModel) => row(m.id, m.name);
  return {
    chosen,
    first: [
      row("", own),
      ...(model && !modelOf(models, model) ? [row(model, t("agent.modelUnlisted", { model }))] : []),
      ...models.filter((m) => !m.older).map(rowOf),
    ],
    older: models.filter((m) => m.older).map(rowOf),
  };
}

/** A name, and dimmer beside it the model it comes to, where it says none, and the level. */
const Name = ({ name, model, level }: { name: string; model?: string; level: string }) => (
  <span className="min-w-0 flex-1 truncate">
    {name}
    {(model || level) && (
      <>
        {" "}
        <span className="font-normal text-ink-3">{[model, level && levelName(level)].filter(Boolean).join(" ")}</span>
      </>
    )}
  </span>
);

const rowClass = "max-md:h-10";

export function ModelPicker(props: Props) {
  const { models, base, model, effort, look, onPick, onOther, id, disabled, ref } = props;
  const [open, setOpen] = useState(false);
  /** Naming a model by hand was picked: asked for once the menu lets go of the focus. */
  const naming = useRef(false);
  // One that may be named by hand is worked with as it is, in the list or not.
  const works =
    onOther && model ? { model, effort: levelKept(models, model, effort) } : worksWith(models, base, model, effort);
  const maker = makerOf(models, works.model);
  const name = modelName(models, works.model) || t("agent.modelDefault");

  return (
    <Menu open={open} onOpenChange={setOpen}>
      <MenuTrigger asChild>
        <button
          ref={ref}
          id={id}
          type="button"
          disabled={disabled}
          aria-label={`${t("agent.model")}: ${name}${works.effort && ` ${levelName(works.effort)}`}`}
          className={cx(
            "flex min-w-0 items-center gap-1.5 text-left text-ink outline-none focus-visible:ring-2 focus-visible:ring-accent/25 disabled:pointer-events-none data-[state=open]:bg-hover",
            look === "field" && "disabled:opacity-60",
            LOOKS[look],
          )}
        >
          {maker && <MakerMark maker={maker} />}
          <Name name={name} level={works.effort} />
          {look !== "row" && <ChevronDown className="size-3 shrink-0 text-ink-3" aria-hidden />}
        </button>
      </MenuTrigger>
      <MenuContent
        onCloseAutoFocus={(e) => {
          if (!naming.current) return;
          naming.current = false;
          e.preventDefault();
          onOther?.();
        }}
        className="max-h-[var(--radix-dropdown-menu-content-available-height)] w-80 max-w-[calc(100vw-1rem)] overflow-y-auto"
      >
        <Choices
          {...props}
          onPick={(choice) => {
            setOpen(false);
            if (choice.model !== model || choice.effort !== effort) onPick(choice);
          }}
          onOther={
            onOther &&
            (() => {
              naming.current = true;
            })
          }
        />
      </MenuContent>
    </Menu>
  );
}

/** What the open menu holds: the models, or the levels of one of them in their place. */
function Choices(props: Props) {
  const { models, effort, onPick, onOther } = props;
  const { chosen, first, older } = useRows(props);
  const beside = useMedia("(min-width: 768px) and (hover: hover)");
  /** The model whose levels have taken the list's place, by its row's id. */
  const [inside, setInside] = useState<string | null>(null);
  /** The older models are listed too; from the start when one is chosen. */
  const [unfolded, setUnfolded] = useState(false);
  const folded = !unfolded && !older.some((row) => row.id === chosen);
  const list = useRef<HTMLDivElement>(null);

  /** Changes what the list shows, and moves the focus on: the row that had it is gone. */
  function turn(change: () => void, to: string) {
    flushSync(change);
    list.current?.querySelector<HTMLElement>(to)?.focus();
  }
  const rowAt = (id: string) => `[data-model="${CSS.escape(id)}"]`;

  const levelsFor = (row: Row): ReactNode => (
    <MenuRadioGroup
      value={row.id === chosen ? effort || "own" : undefined}
      onValueChange={(v) => onPick({ model: row.pick.model, effort: v === "own" ? "" : v })}
    >
      <MenuRadioItem value="own" className={rowClass}>
        <Name name={t("agent.effortDefault")} level={row.ownLevel} />
      </MenuRadioItem>
      {row.levels.map((l) => (
        <MenuRadioItem key={l} value={l} className={rowClass}>
          {levelName(l)}
        </MenuRadioItem>
      ))}
    </MenuRadioGroup>
  );

  const line = (row: Row) => {
    const what = (
      <>
        <MakerMark maker={makerOf(models, row.works)} />
        <Name name={row.label} model={row.id === "" ? modelName(models, row.works) : ""} level={row.level} />{" "}
        {row.id === chosen && <Check className="text-accent-text!" aria-label={t("works.chosen")} />}
      </>
    );
    if (row.levels.length === 0 || !beside)
      return (
        <MenuItem
          key={row.id}
          data-model={row.id}
          className={rowClass}
          onSelect={(e) => {
            if (row.levels.length === 0) return onPick(row.pick);
            e.preventDefault();
            turn(() => setInside(row.id), "[data-back]");
          }}
        >
          <span className="flex items-center gap-2 [&>svg]:size-4 [&>svg]:shrink-0">
            {what}
            {row.levels.length > 0 && <ChevronRight className="text-ink-2" aria-hidden />}
          </span>
        </MenuItem>
      );
    return (
      <MenuSub key={row.id}>
        <MenuSubTrigger
          data-model={row.id}
          // A click takes the model at the level it shows; the keyboard opens the levels.
          onClick={(e) => {
            e.preventDefault();
            onPick(row.pick);
          }}
        >
          {what}
        </MenuSubTrigger>
        <MenuSubContent aria-description={t("works.effortInfo")}>
          <div className="flex items-center justify-between gap-3 pr-2">
            <MenuLabel>{t("agent.effort")}</MenuLabel>
            <Tooltip label={t("works.effortInfo")} side="top">
              <span className="text-ink-3">
                <Info className="size-3.5" aria-hidden />
              </span>
            </Tooltip>
          </div>
          {levelsFor(row)}
        </MenuSubContent>
      </MenuSub>
    );
  };

  const at = inside === null ? undefined : [...first, ...older].find((row) => row.id === inside);
  return (
    <div ref={list}>
      {at ? (
        <>
          <MenuItem
            data-back
            icon={<ChevronLeft />}
            className={rowClass}
            onSelect={(e) => {
              e.preventDefault();
              turn(() => setInside(null), rowAt(at.id));
            }}
          >
            {modelName(models, at.works) || at.label}
          </MenuItem>
          <MenuLabel>{t("agent.effort")}</MenuLabel>
          {levelsFor(at)}
          <p className="px-2 pt-1 pb-1.5 text-xs text-ink-3">{t("works.effortInfo")}</p>
        </>
      ) : (
        <>
          <MenuLabel>{t("agent.model")}</MenuLabel>
          {first.map(line)}
          {older[0] && folded && (
            <MenuItem
              className={rowClass}
              onSelect={(e) => {
                e.preventDefault();
                turn(() => setUnfolded(true), rowAt(older[0]?.id ?? ""));
              }}
            >
              {t("agent.modelOlder")}…
            </MenuItem>
          )}
          {older[0] && !folded && <MenuLabel>{t("agent.modelOlder")}</MenuLabel>}
          {!folded && older.map(line)}
          {onOther && (
            <>
              <MenuSeparator />
              <MenuItem className={rowClass} onSelect={onOther}>
                {t("agent.modelOther")}
              </MenuItem>
            </>
          )}
        </>
      )}
    </div>
  );
}

/** What comes of a choice the agent's program does not take as it is, in words; "" when it takes it. */
export function choiceNote(
  models: AgentModel[],
  base: Partial<ModelChoice>,
  choice: ModelChoice,
  agent: string,
): string {
  if (models.length === 0) return "";
  const { effort } = worksWith(models, base, choice.model, choice.effort);
  return [
    choice.model && !modelOf(models, choice.model) && t("works.lacksModel", { agent }),
    choice.effort &&
      effort !== choice.effort &&
      (effort
        ? t("works.lowered", { asked: levelName(choice.effort), level: levelName(effort) })
        : t("works.noLevel", { asked: levelName(choice.effort) })),
  ]
    .filter(Boolean)
    .join(". ");
}
