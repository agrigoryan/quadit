// The models each agent program offers and the reasoning levels each model
// takes, as the programs themselves list them on the machine that runs the
// agents (GET /agents/host, internal/core/models.go).

import { liveKey, useLastRead, useLive } from "@/data/live";
import { queryClient } from "@/data/query";
import { useStore } from "@/data/store";
import { tMaybe } from "@/lib/i18n";
import type { Member, Program } from "@/types/core";

/** A model a program offers (core.Model). */
export interface AgentModel {
  /** What an agent is set to for it. */
  id: string;
  name: string;
  /** Another id of the same model. */
  same?: string;
  /** The one the program works with when none is chosen. */
  default?: boolean;
  /** One the program keeps apart from those it suggests. */
  older?: boolean;
  /** The reasoning levels it takes, the lightest first; absent for one that takes none. */
  levels?: string[];
}

interface HostRead {
  programs: { program: Program; found: boolean; models: AgentModel[] }[] | null;
}

/** The reasoning levels the programs know, the lightest first (core.levelOrder). */
const LEVELS = ["none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"];
export const levelName = (level: string) => tMaybe(`agent.effort.${level}`, level);
/** Those to choose from while no list is known. */
const COMMON_LEVELS = ["low", "medium", "high"];

/**
 * The models `program` offers: undefined while they are being read, none
 * when no list is known (the program is not there, or was never asked).
 */
export function useAgentModels(program: Program | ""): AgentModel[] | undefined {
  const path = "/agents/host";
  const last = useLastRead<HostRead>(path)?.programs?.find((p) => p.program === program);
  // A program there that has given no list may be about to: it is asked as the server starts.
  const awaited = !!last?.found && last.models.length === 0;
  const host = useLive<HostRead>(program ? path : null, { only: [], everyMs: awaited ? 5000 : undefined });
  if (!program) return [];
  if (host.data) return host.data.programs?.find((p) => p.program === program)?.models ?? [];
  return host.error ? [] : undefined;
}

/** A model's name for the timeline, from the list last read; its id until one was. */
export function lastKnownName(id: string): string {
  const host = queryClient.getQueryData<HostRead>(liveKey(useStore.getState().slug, "/agents/host"));
  return modelName(host?.programs?.flatMap((p) => p.models) ?? [], id);
}

/** Those for one agent, which may have an account of its own. */
export function useModelsFor(agent: Member | undefined): AgentModel[] {
  const models = useAgentModels(agent?.program ?? "") ?? [];
  return agent?.account_id ? withoutDefault(models) : models;
}

/** A model and a reasoning level chosen together, "" each for nothing chosen. */
export interface ModelChoice {
  model: string;
  effort: string;
}

/**
 * What the work is done with where `model` and `effort` were chosen for it:
 * core.Works. `base` is what holds where nothing was: how the agent is set,
 * or the chat of a schedule. "" is the program's own.
 */
export function worksWith(
  models: AgentModel[],
  base: Partial<ModelChoice>,
  model: string,
  effort: string,
): ModelChoice {
  const works = model && modelOf(models, model) ? model : (base.model ?? "");
  return { model: works, effort: levelKept(models, works, effort || (base.effort ?? "")) };
}

/** A model by its name; by its id where it is not in the list, and "" where the program's own is not known. */
export const modelName = (models: AgentModel[], id: string) => modelOf(models, id)?.name ?? id;

/** A company whose models the programs offer. */
export type Maker = "anthropic" | "google" | "openai";

/** Who makes a model, told by its id: a program may offer other makers' too. */
export function makerOf(models: AgentModel[], id: string): Maker | undefined {
  const words = `${id} ${modelOf(models, id)?.id ?? ""} ${modelOf(models, id)?.name ?? ""}`.toLowerCase();
  if (/claude|opus|sonnet|haiku|fable/.test(words)) return "anthropic";
  if (/gpt|codex/.test(words)) return "openai";
  if (/gemini/.test(words)) return "google";
  return undefined;
}

/** The model an agent set to `id` works with; undefined for one that is not in the list. */
export function modelOf(models: AgentModel[], id: string): AgentModel | undefined {
  return models.find((m) => (id === "" ? m.default : m.id === id || m.same === id));
}

/** The models for an agent with an account of its own, whose default is not known (core.WithoutDefault). */
export const withoutDefault = (models: AgentModel[]) => models.map((m) => ({ ...m, default: false }));

/** The reasoning levels to choose from for an agent set to the model `id`: every one its program has when the model is not known. */
export function levelsOf(models: AgentModel[], id: string): string[] {
  const model = modelOf(models, id);
  if (model) return model.levels ?? [];
  if (models.length === 0) return COMMON_LEVELS;
  return LEVELS.filter((level) => models.some((m) => m.levels?.includes(level)));
}

/** The level that stays chosen as the model changes to `id`: the same, or the highest it takes below that; as it is for a model that is not known (core.LevelFor). */
export function levelKept(models: AgentModel[], id: string, level: string): string {
  const levels = modelOf(models, id)?.levels ?? [];
  if (level === "" || !modelOf(models, id) || levels.includes(level)) return level;
  return LEVELS.slice(0, Math.max(LEVELS.indexOf(level), 0)).findLast((lower) => levels.includes(lower)) ?? "";
}
