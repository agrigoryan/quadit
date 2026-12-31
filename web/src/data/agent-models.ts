// The models each agent program offers and the reasoning levels each model
// takes, as the programs themselves list them on the machine that runs the
// agents (GET /agents/host, internal/core/models.go).

import { useLive } from "@/data/live";
import type { Program } from "@/types/core";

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
  programs: { program: Program; models: AgentModel[] }[] | null;
}

/** The reasoning levels the programs know, the lightest first (core.levelOrder). */
const LEVELS = ["none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"];
/** Those to choose from while no list is known. */
const COMMON_LEVELS = ["low", "medium", "high"];

/**
 * The models `program` offers: undefined while they are being read, none
 * when no list is known (the program is not there, or was never asked).
 */
export function useAgentModels(program: Program | ""): AgentModel[] | undefined {
  const host = useLive<HostRead>(program ? "/agents/host" : null, { only: [] });
  if (!program) return [];
  if (host.data) return host.data.programs?.find((p) => p.program === program)?.models ?? [];
  return host.error ? [] : undefined;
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

/** The level that stays chosen as the model changes to `id`: the same, or the highest it takes below that (core.LevelFor). */
export function levelKept(models: AgentModel[], id: string, level: string): string {
  const levels = levelsOf(models, id);
  if (level === "" || levels.includes(level)) return level;
  return LEVELS.slice(0, Math.max(LEVELS.indexOf(level), 0)).findLast((lower) => levels.includes(lower)) ?? "";
}
