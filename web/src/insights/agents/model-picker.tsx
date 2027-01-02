// The one control a provider, a model and a reasoning level are chosen with,
// wherever they are: an agent's settings, a task, a chat, a schedule. A
// button says what the work runs on; its popup has the providers at the
// left, the models of one of them in the middle and the levels of a model
// at the right. A model picked stays open for its level; a level picked
// closes it.

import { type KeyboardEvent, type ReactNode, type Ref, useState } from "react";
import { Command } from "cmdk";
import { Check, ChevronDown, ChevronRight, Search } from "lucide-react";
import {
  type AgentModel,
  type AgentRuns,
  choiceWords,
  levelKept,
  levelName,
  levelsOf,
  type ModelChoice,
  modelName,
  modelOf,
  modelsOn,
  NOTHING_CHOSEN,
  type Provider,
  sameChoice,
  worksWith,
} from "@/data/agent-models";
import { ProviderPlan } from "@/insights/agents/plan-usage";
import { programName } from "@/insights/agents/run-words";
import { ProgramWayOut } from "@/insights/agents/sign-in";
import { cx } from "@/lib/cx";
import { t } from "@/lib/i18n";
import { exact } from "@/lib/time";
import type { Program } from "@/types/core";
import { Popover, PopoverContent, PopoverTrigger } from "@/ui/popover";
import { ProviderMark } from "@/ui/provider-mark";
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
  providers: Provider[];
  /** What the agent that does the work is set to. */
  agent: AgentRuns;
  /** What holds before that where nothing is chosen here: a schedule's chat. */
  outer?: ModelChoice;
  choice: ModelChoice;
  /**
   * What the row for nothing chosen here is called: "Agent's default". Left
   * out where the choice is the agent's own setting: the row is then the
   * provider's default model.
   */
  own?: string;
  look: keyof typeof LOOKS;
  onPick: (choice: ModelChoice) => void;
  /** Offers to name a model of the provider that its list leaves out, which is then worked with as named. */
  onOther?: (program: Program) => void;
  id?: string;
  disabled?: boolean;
  ref?: Ref<HTMLButtonElement>;
}

export function ModelPicker(props: Props) {
  const { providers, agent, outer, choice, look, id, disabled, ref } = props;
  const [open, setOpen] = useState(false);
  const works = worksWith(providers, agent, choice, ...(outer ? [outer] : []));
  const words = choiceWords(providers, { ...works, effort: "" }) || t("agent.modelChoose");
  const level = works.effort && levelName(works.effort);

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          ref={ref}
          id={id}
          type="button"
          disabled={disabled}
          aria-label={`${t("agent.model")}: ${[words, level].filter(Boolean).join(" ")}`}
          className={cx(
            "flex min-w-0 items-center gap-1.5 text-left text-ink outline-none focus-visible:ring-2 focus-visible:ring-accent/25 disabled:pointer-events-none data-[state=open]:bg-hover",
            look === "field" && "disabled:opacity-60",
            LOOKS[look],
          )}
        >
          {works.program && <ProviderMark program={works.program} />}
          <span className="min-w-0 flex-1 truncate">
            {words}
            {level && <span className="font-normal text-ink-3"> {level}</span>}
          </span>
          {look !== "row" && <ChevronDown className="size-3 shrink-0 text-ink-3" aria-hidden />}
        </button>
      </PopoverTrigger>
      <PopoverContent aria-label={t("agent.model")} className="w-[30rem] max-w-[calc(100vw-1rem)] overflow-hidden p-0">
        <Choices {...props} works={works} close={() => setOpen(false)} />
      </PopoverContent>
    </Popover>
  );
}

const rowClass =
  "flex min-h-7 w-full cursor-default items-center gap-2 rounded-sm px-2 text-left text-sm outline-none select-none max-md:min-h-10";

const Chosen = () => <Check className="size-4 shrink-0 text-accent-text" aria-label={t("works.chosen")} />;

/** A model of a provider, as a row of the list. */
interface Row {
  program: Program;
  model: AgentModel;
}

/**
 * The models that typed words mean, of any provider, and the level their
 * end names: "codex high" is Codex's models at High.
 */
function search(providers: Provider[], typed: string): { rows: Row[]; level: string } {
  const words = typed.toLowerCase().split(/\s+/).filter(Boolean);
  const all = providers.flatMap(({ program, models }) => models.map((model) => ({ program, model })));
  for (let named = 0; named <= Math.min(2, words.length); named++) {
    const meant = words.slice(0, words.length - named);
    const end = words.slice(words.length - named).join(" ");
    const rows = all.filter(({ program, model }) => {
      const name = `${programName(program)} ${model.name} ${model.id}`.toLowerCase();
      return meant.every((word) => name.includes(word));
    });
    if (!named && rows.length) return { rows, level: "" };
    const levels = new Set(rows.flatMap((row) => row.model.levels ?? []));
    const level = [...levels].find((l) => levelName(l).toLowerCase().startsWith(end));
    if (level) return { rows: rows.filter((row) => row.model.levels?.includes(level)), level };
  }
  return { rows: [], level: "" };
}

/** What the open popup holds. */
function Choices({
  providers,
  agent,
  outer,
  choice,
  own,
  works,
  close,
  onPick,
  onOther,
}: Props & { works: ModelChoice; close: () => void }) {
  const [typed, setTyped] = useState("");
  const [viewed, setViewed] = useState<Program>(works.program || providers[0]?.program || "claude");
  const provider = providers.find((p) => p.program === viewed);
  const models = provider?.models ?? [];
  const here = works.program === viewed;
  /** The model the levels are of: the one worked with, else the provider's own. */
  const target = modelOf(models, here ? works.model : "");
  const found = typed.trim() ? search(providers, typed) : undefined;
  const older = models.filter((m) => m.older);
  const [unfolded, setUnfolded] = useState(older.some((m) => m === target));

  const pick = (picked: ModelChoice) => {
    if (!sameChoice(picked, choice)) onPick(picked);
  };
  /** Chooses a model: the level chosen goes along, as far as the model takes it. */
  function pickModel({ program, model }: Row, level = "") {
    // One chosen by its other id stays named by that.
    const same = choice.program === program && modelOf(modelsOn(providers, program), choice.model) === model;
    pick({
      program,
      model: choice.model && same ? choice.model : model.id,
      effort: level || levelKept(modelsOn(providers, program), model.id, choice.effort),
    });
    setViewed(program);
    setTyped("");
    if (level) close();
  }
  function pickLevel(level: string) {
    // Of the model worked with, the level alone is chosen: it goes on following what it follows.
    if (here) pick({ ...choice, effort: level });
    else pick({ program: viewed, model: target?.id ?? "", effort: level });
    close();
  }

  const nothing: ModelChoice = own === undefined ? { program: viewed, model: "", effort: "" } : NOTHING_CHOSEN;
  const nothingIs = worksWith(providers, own === undefined ? {} : agent, nothing, ...(outer ? [outer] : []));
  const nothingChosen = own === undefined ? here && !choice.model : !choice.program && !choice.effort;

  const line = (row: Row, mark: ReactNode, level = "") => (
    <Command.Item
      key={`${row.program}:${row.model.id}`}
      value={`${row.program}:${row.model.id}`}
      onSelect={() => pickModel(row, level)}
      className={cx(rowClass, "data-[selected=true]:bg-hover")}
    >
      {mark}
      <span className="min-w-0 flex-1 truncate">
        {row.model.name}
        {level && <span className="text-ink-3"> {levelName(level)}</span>}
      </span>
      {works.program === row.program && modelOf(modelsOn(providers, row.program), works.model) === row.model && (
        <Chosen />
      )}
    </Command.Item>
  );
  const levels = here || target ? levelsOf(models, here ? works.model : (target?.id ?? "")) : [];

  return (
    <Command label={t("agent.model")} shouldFilter={false} loop className="flex flex-col">
      <div className="flex h-9 shrink-0 items-center gap-2 border-b border-line px-3 max-md:h-11">
        <Search className="size-3.5 shrink-0 text-ink-3" aria-hidden />
        <Command.Input
          autoFocus
          value={typed}
          onValueChange={setTyped}
          placeholder={t("agent.modelSearch")}
          className="h-full min-w-0 flex-1 bg-transparent text-sm outline-none"
        />
      </div>
      <div className="flex h-72 max-h-[60vh]">
        <Beside label={t("agent.providers")} className="w-11 items-center gap-1 border-r border-line py-1.5">
          {providers.map((p) => (
            <Tooltip key={p.program} label={programName(p.program)} side="left">
              <button
                type="button"
                aria-label={programName(p.program)}
                aria-pressed={!found && p.program === viewed}
                onClick={() => {
                  setTyped("");
                  setUnfolded(false);
                  setViewed(p.program);
                }}
                className={cx(
                  "flex size-8 items-center justify-center rounded-md outline-none hover:bg-hover focus-visible:ring-2 focus-visible:ring-accent/25 max-md:size-9",
                  !found && p.program === viewed && "bg-press",
                )}
              >
                <ProviderMark program={p.program} className={cx("size-4", p.waits && "opacity-45")} />
              </button>
            </Tooltip>
          ))}
        </Beside>
        <Command.List label={t("agent.model")} className="min-w-0 flex-1 overflow-y-auto p-1">
          {found ? (
            <>
              {found.rows.map((row) => line(row, <ProviderMark program={row.program} />, found.level))}
              {found.rows.length === 0 && (
                <p className="px-2 py-3 text-center text-sm text-ink-3">{t("common.noMatches")}</p>
              )}
            </>
          ) : (
            <>
              {provider?.waits && <Waits provider={provider} />}
              <ProviderPlan program={viewed} />
              {works.model && here && !modelOf(models, works.model) && (
                <p className={cx(rowClass, "text-ink-2")}>
                  <span className="min-w-0 flex-1 truncate">{t("agent.modelUnlisted", { model: works.model })}</span>
                  <Chosen />
                </p>
              )}
              {models.filter((m) => !m.older || unfolded).map((model) => line({ program: viewed, model }, null))}
              {older.length > 0 && !unfolded && (
                <Command.Item
                  value="more"
                  onSelect={() => setUnfolded(true)}
                  className={cx(rowClass, "data-[selected=true]:bg-hover")}
                >
                  <span className="min-w-0 flex-1 truncate">{t("agent.modelMore", { n: older.length })}</span>
                  <ChevronRight className="size-4 shrink-0 text-ink-3" aria-hidden />
                </Command.Item>
              )}
              {models.length === 0 && provider?.waits !== "missing" && (
                <>
                  <p className="px-2 py-1.5 text-sm text-ink-3">{t("agent.modelNone")}</p>
                  {own !== undefined && (
                    <Command.Item
                      value="provider"
                      onSelect={() => {
                        pick({ program: viewed, model: "", effort: choice.effort });
                        close();
                      }}
                      className={cx(rowClass, "data-[selected=true]:bg-hover")}
                    >
                      <span className="min-w-0 flex-1 truncate">
                        {t("agent.modelOwn", { provider: programName(viewed) })}
                      </span>
                      {here && !works.model && <Chosen />}
                    </Command.Item>
                  )}
                </>
              )}
              {onOther && (
                <Command.Item
                  value="other"
                  onSelect={() => {
                    close();
                    onOther(viewed);
                  }}
                  className={cx(rowClass, "text-ink-2 data-[selected=true]:bg-hover")}
                >
                  {t("agent.modelOther")}
                </Command.Item>
              )}
            </>
          )}
        </Command.List>
        {!found && (
          <Beside label={t("agent.effort")} className="w-36 overflow-y-auto border-l border-line p-1 max-md:w-32">
            <p className="px-2 pt-1.5 pb-1 text-xs font-medium text-ink-3">{t("agent.effortShort")}</p>
            {levels.length === 0 && <p className="px-2 py-1 text-xs text-ink-3">{t("agent.effortNone")}</p>}
            {levels.length > 0 &&
              ["", ...levels].map((level) => {
                const chosen = here && choice.effort === level;
                return (
                  <button
                    key={level}
                    type="button"
                    aria-pressed={chosen}
                    onClick={() => pickLevel(level)}
                    className={cx(rowClass, "hover:bg-hover focus-visible:ring-2 focus-visible:ring-accent/25")}
                  >
                    <span className="min-w-0 flex-1 truncate">
                      {level ? levelName(level) : t("agent.effortDefault")}
                    </span>
                    {chosen && <Chosen />}
                  </button>
                );
              })}
          </Beside>
        )}
      </div>
      <Beside
        label={own ?? t("agent.modelOwn", { provider: programName(viewed) })}
        className="border-t border-line p-1"
      >
        <button
          type="button"
          aria-pressed={nothingChosen}
          onClick={() => {
            pick(nothing);
            close();
          }}
          className={cx(rowClass, "hover:bg-hover focus-visible:ring-2 focus-visible:ring-accent/25")}
        >
          <span className="min-w-0 flex-1 truncate">
            {own ?? t("agent.modelOwn", { provider: programName(viewed) })}
            <span className="text-ink-3"> {choiceWords(providers, nothingIs)}</span>
          </span>
          {nothingChosen && <Chosen />}
        </button>
      </Beside>
    </Command>
  );
}

/** A part of the popup beside the list of models: its keys are its own, not the list's. */
function Beside({ label, className, children }: { label: string; className: string; children: ReactNode }) {
  const keep = (e: KeyboardEvent) => e.stopPropagation();
  return (
    // oxlint-disable-next-line jsx-a11y/no-static-element-interactions, jsx-a11y/no-noninteractive-element-interactions -- it only keeps its buttons' keys from the list's.
    <fieldset aria-label={label} onKeyDown={keep} className={cx("flex shrink-0 flex-col", className)}>
      {children}
    </fieldset>
  );
}

/** What keeps a provider's work waiting, and what to do about it. */
function Waits({ provider: { program, waits, until } }: { provider: Provider }) {
  const provider = programName(program);
  return (
    <div className="mb-1 flex flex-col items-start gap-1.5 border-b border-line px-2 pt-1 pb-2 text-xs text-ink-2">
      {waits === "held" ? (
        t("agent.provider.held", { provider, time: exact(until ?? 0) })
      ) : (
        <>
          {waits === "missing"
            ? t("agent.provider.missing", { provider })
            : t("agent.provider.signedOut", { provider })}
          <ProgramWayOut program={program} state={waits === "missing" ? "missing" : "signed_out"} />
        </>
      )}
    </div>
  );
}

/** What comes of a choice that is not taken as it is, in words; "" when it is. */
export function choiceNote(providers: Provider[], works: ModelChoice, choice: ModelChoice): string {
  const program = choice.program || works.program;
  const models = modelsOn(providers, program);
  if (models.length === 0) return "";
  const asked = levelName(choice.effort);
  return [
    choice.model &&
      !modelOf(models, choice.model) &&
      t("works.lacksModel", { provider: programName(program), model: modelName(models, works.model) }),
    choice.effort &&
      works.effort !== choice.effort &&
      (works.effort ? t("works.lowered", { asked, level: levelName(works.effort) }) : t("works.noLevel", { asked })),
  ]
    .filter(Boolean)
    .join(". ");
}
