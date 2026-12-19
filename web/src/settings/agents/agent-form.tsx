// The fields of an agent, shared by "New agent" and the agent's own page.

import { t, tMaybe } from "@/lib/i18n";
import { useProjects } from "@/data/selectors";
import type { Program } from "@/types/core";
import { useWorkspaceAccounts } from "@/settings/agents/workspace-accounts";
import { ASKS_FIRST, AsksBefore } from "@/settings/agents/asks-before";
import { type AgentMember, toLimit } from "@/settings/agents/data";
import { AvatarInput } from "@/settings/ui/avatar-input";
import { MultiPick } from "@/settings/ui/multi-pick";
import { type FieldErrors, FormField, NativeSelect, SwitchRow } from "@/ui/form";
import { ProjectGlyph } from "@/ui/project-glyph";
import { Input, Textarea } from "@/ui/input";

export interface AgentDraft {
  name: string;
  handle: string;
  description: string;
  /** A picture's address, an emoji or a letter or two; "" for initials. */
  avatar: string;
  role: "member" | "admin";
  projects: string[];
  readOnly: boolean;
  approval: string[];
  /** How many times a week it may pass work on to another agent, as typed; "" for no limit. */
  handoffLimit: string;
  /** "" until one is chosen: an agent made before agents had a program has none. */
  program: Program | "";
  /** "" uses the install's host sign-in; else an API-key account id. */
  accountId: string;
  /** "" for the program's own. */
  model: string;
  effort: string;
  /** Markdown, as typed: an admin reads it with the agent's settings (useAgentSettings); "" for none. */
  instructions: string;
}

const PROGRAMS: Program[] = ["claude", "codex"];
const EFFORTS = ["low", "medium", "high"];
/** The longest instructions the server takes, in characters; the count shows from INSTRUCTIONS_NEAR on. */
const INSTRUCTIONS_MOST = 8000;
const INSTRUCTIONS_NEAR = 7000;
const MODEL_MOST = 100;

/** Instructions are counted in code points, as the server counts them (Go's runes), not in UTF-16 units. */
// oxlint-disable-next-line typescript/no-misused-spread -- code points are what the server counts
const characters = (text: string) => [...text].length;

export const AGENT_FIELDS = [
  "name",
  "handle",
  "description",
  "avatar",
  "role",
  "projects",
  "needs_approval",
  "handoff_limit",
  "program",
  "account_id",
  "model",
  "effort",
  "instructions",
];

/** The draft of an agent as it is, with its instructions as its settings give them (they are in no member row). */
export function draftOf(agent: AgentMember | undefined, instructions = ""): AgentDraft {
  return {
    name: agent?.name ?? "",
    handle: agent?.handle ?? "",
    description: agent?.title ?? "",
    avatar: agent?.avatar ?? "",
    role: agent?.role === "admin" ? "admin" : "member",
    projects: agent?.scope?.projects ?? [],
    readOnly: agent?.scope?.read_only ?? false,
    // A new agent asks before what cannot be taken back or reaches outside, unless its maker unticks it.
    approval: agent ? (agent.scope?.needs_approval ?? []) : ASKS_FIRST,
    handoffLimit: agent?.handoff_limit ? String(agent.handoff_limit) : "",
    program: agent?.program ?? "",
    accountId: agent?.account_id ?? "",
    model: agent?.model ?? "",
    effort: agent?.effort ?? "",
    instructions,
  };
}

/** What Quadit starts an agent as, in agent.create / agent.update's words; a field left out is not changed. */
interface RunArgs {
  program?: Program;
  account_id?: string | null;
  model?: string;
  effort?: string;
  instructions?: string;
}

/**
 * What Quadit starts the agent as, for agent.create (no `before`: every
 * field) or agent.update (only the fields changed since `before`), or the
 * field that is wrong and what to say. A program is needed for a new agent
 * and for any change to how one runs; an agent from before programs keeps
 * none while nothing of how it runs changes. Empty model, effort and
 * instructions are the program's own. Instructions are Markdown, sent as
 * typed.
 */
export function runOf(d: AgentDraft, before?: AgentDraft): RunArgs | { bad: string; message: string } {
  const model = d.model.trim();
  const run: RunArgs = {};
  if (!before || d.program !== before.program) run.program = d.program || undefined;
  if (!before) {
    if (d.accountId) run.account_id = d.accountId;
  } else if (d.accountId !== before.accountId) {
    run.account_id = d.accountId || null;
  }
  if (!before || model !== before.model.trim()) run.model = model;
  if (!before || d.effort !== before.effort) run.effort = d.effort;
  if (!before || d.instructions !== before.instructions) run.instructions = d.instructions;
  if (!d.program && (!before || Object.keys(run).length > 0))
    return { bad: "program", message: t("agent.programNeeded") };
  if (characters(d.instructions) > INSTRUCTIONS_MOST)
    return { bad: "instructions", message: t("agent.instructionsTooLong", { most: INSTRUCTIONS_MOST }) };
  return run;
}

/**
 * The scope and hand-off limit arguments for agent.create / agent.update,
 * or the field that is wrong. For a new agent the scope is always given, so
 * that the list of what it asks before is exactly the one shown (the server
 * fills in its own list when none is sent). A hand-off limit of null is
 * none.
 */
export function limitsOf(
  d: AgentDraft,
  creating = false,
): { scope: object | null; handoffLimit: number | null } | { bad: "handoff_limit" } {
  const handoffs = toLimit(d.handoffLimit);
  if (handoffs === null) return { bad: "handoff_limit" };
  const scoped = creating || d.projects.length > 0 || d.readOnly || d.approval.length > 0;
  return {
    scope: scoped ? { projects: d.projects, read_only: d.readOnly, needs_approval: d.approval } : null,
    handoffLimit: handoffs > 0 ? handoffs : null,
  };
}

interface Props {
  draft: AgentDraft;
  set: (patch: Partial<AgentDraft>) => void;
  errors: FieldErrors;
  /** The handle can be chosen only when the agent is made. */
  creating?: boolean;
  disabled?: boolean;
  /** The agent's user id (its own, or the one it will get): its initials are tinted by it. */
  seed?: string;
  /** Whether the instructions are shown: to admins alone, who read them with the agent's settings. */
  instructions?: boolean;
}

export function AgentProfileFields({ draft, set, errors, creating, disabled, seed }: Props) {
  return (
    <div className="flex flex-col gap-3.5">
      <FormField label={t("agent.avatar")} error={errors.fields.avatar}>
        <AvatarInput
          member={{ user_id: seed ?? draft.handle, name: draft.name.trim() || "?", kind: "agent" }}
          value={draft.avatar}
          onChange={(avatar) => set({ avatar })}
          hint={t("agent.avatarHint")}
          disabled={disabled}
        />
      </FormField>
      <div className="grid gap-3.5 sm:grid-cols-2">
        <FormField label={t("agent.name")} htmlFor="agent-name" error={errors.fields.name}>
          <Input
            id="agent-name"
            value={draft.name}
            onChange={(e) => set({ name: e.target.value })}
            disabled={disabled}
            maxLength={80}
          />
        </FormField>
        <FormField
          label={t("agent.handle")}
          htmlFor="agent-handle"
          hint={creating ? t("agent.handleHint", { handle: draft.handle || "handle" }) : t("agent.handleFixed")}
          error={errors.fields.handle}
        >
          <Input
            id="agent-handle"
            value={draft.handle}
            onChange={(e) => set({ handle: e.target.value.toLowerCase().replace(/^@/, "") })}
            disabled={disabled || !creating}
            autoCapitalize="none"
            spellCheck={false}
          />
        </FormField>
      </div>
      <FormField
        label={t("agent.description")}
        htmlFor="agent-desc"
        hint={t("agent.descriptionHint")}
        error={errors.fields.description}
      >
        <Textarea
          id="agent-desc"
          rows={2}
          value={draft.description}
          onChange={(e) => set({ description: e.target.value })}
          disabled={disabled}
        />
      </FormField>
      <div className="grid gap-3.5 sm:grid-cols-2">
        <FormField label={t("agent.role")} htmlFor="agent-role" hint={t("agent.roleHint")} error={errors.fields.role}>
          <NativeSelect
            id="agent-role"
            value={draft.role}
            onChange={(v) => set({ role: v as AgentDraft["role"] })}
            disabled={disabled}
            options={[
              { value: "member", label: t("role.member") },
              { value: "admin", label: t("role.admin") },
            ]}
          />
        </FormField>
      </div>
    </div>
  );
}

/** The program Quadit starts for the agent, and what it is given. */
export function AgentRunFields({ draft, set, errors, disabled, instructions = true }: Props) {
  const efforts = draft.effort && !EFFORTS.includes(draft.effort) ? [...EFFORTS, draft.effort] : EFFORTS;
  const count = characters(draft.instructions);
  const { data: accounts } = useWorkspaceAccounts();
  const matchingAccounts = (accounts ?? []).filter((a) => a.program === draft.program);
  return (
    <div className="flex flex-col gap-3.5">
      <div className="grid gap-3.5 sm:grid-cols-3">
        <FormField label={t("agent.program")} htmlFor="agent-program" error={errors.fields.program}>
          <NativeSelect
            id="agent-program"
            value={draft.program}
            onChange={(v) => set({ program: v as Program, accountId: "" })}
            disabled={disabled}
            options={[
              ...(draft.program ? [] : [{ value: "", label: t("agent.programChoose") }]),
              ...PROGRAMS.map((p) => ({ value: p, label: t(`program.${p}`) })),
            ]}
          />
        </FormField>
        <FormField label={t("agent.model")} htmlFor="agent-model" error={errors.fields.model}>
          <Input
            id="agent-model"
            value={draft.model}
            onChange={(e) => set({ model: e.target.value })}
            disabled={disabled}
            maxLength={MODEL_MOST}
            placeholder={t("agent.modelDefault")}
            autoCapitalize="none"
            spellCheck={false}
          />
        </FormField>
        <FormField label={t("agent.effort")} htmlFor="agent-effort" error={errors.fields.effort}>
          <NativeSelect
            id="agent-effort"
            value={draft.effort}
            onChange={(v) => set({ effort: v })}
            disabled={disabled}
            options={[
              { value: "", label: t("agent.effortDefault") },
              ...efforts.map((e) => ({ value: e, label: tMaybe(`agent.effort.${e}`, e) })),
            ]}
          />
        </FormField>
      </div>
      {draft.program && (matchingAccounts.length > 0 || draft.accountId) && (
        <FormField
          label={t("agent.account")}
          htmlFor="agent-account"
          hint={t("agent.accountHint")}
          error={errors.fields.account_id}
        >
          <NativeSelect
            id="agent-account"
            value={draft.accountId}
            onChange={(v) => set({ accountId: v })}
            disabled={disabled}
            options={[
              { value: "", label: t("agent.accountDefault") },
              ...matchingAccounts.map((a) => ({
                value: a.id,
                label: `${a.name} (${t(a.scope === "install" ? "agents.accounts.scope.install" : "agents.accounts.scope.workspace")})`,
              })),
            ]}
          />
        </FormField>
      )}
      {instructions && (
        <FormField
          label={t("agent.instructions")}
          htmlFor="agent-instructions"
          hint={
            count >= INSTRUCTIONS_NEAR
              ? t("agent.instructionsCount", { n: count, most: INSTRUCTIONS_MOST })
              : t("agent.instructionsHint")
          }
          error={errors.fields.instructions}
        >
          <Textarea
            id="agent-instructions"
            rows={5}
            value={draft.instructions}
            onChange={(e) => set({ instructions: e.target.value })}
            disabled={disabled}
          />
        </FormField>
      )}
    </div>
  );
}

export function AgentLimitFields({ draft, set, errors, disabled }: Props) {
  const projects = useProjects();
  return (
    <div className="flex flex-col gap-4">
      <FormField label={t("agent.projects")} error={errors.fields.projects}>
        <MultiPick
          items={projects.map((p) => ({
            id: p.id,
            label: p.name,
            icon: <ProjectGlyph project={p} />,
            keywords: p.key,
          }))}
          value={draft.projects}
          onChange={(v) => set({ projects: v })}
          addLabel={t("agent.projectsPick")}
          empty={t("agent.projectsAll")}
          disabled={disabled}
        />
      </FormField>
      <SwitchRow
        title={t("agent.readOnly")}
        hint={t("agent.readOnlyHint")}
        checked={draft.readOnly}
        onChange={(v) => set({ readOnly: v })}
        disabled={disabled}
      />
      <FormField label={t("agent.approval")} hint={t("agent.approvalHint")} error={errors.fields.needs_approval}>
        <AsksBefore value={draft.approval} onChange={(v) => set({ approval: v })} disabled={disabled} />
      </FormField>
      <FormField
        label={t("agent.handoffLimit")}
        hint={t("agent.handoffLimitHint")}
        htmlFor="agent-handoffs"
        error={errors.fields.handoff_limit}
      >
        <Input
          id="agent-handoffs"
          inputMode="numeric"
          className="max-w-32 tnum"
          value={draft.handoffLimit}
          onChange={(e) => set({ handoffLimit: e.target.value })}
          disabled={disabled}
          placeholder={t("agent.handoffLimitNone")}
        />
      </FormField>
    </div>
  );
}
