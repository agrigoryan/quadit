// API-key accounts (Phase 5B, runners design v3.2 §7): install-level and
// workspace-owned API-key credentials for agent programs.

package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/runner/masker"
	"github.com/agrigoryan/quadit/internal/store"
)

// AccountScopeInstall and AccountScopeWorkspace identify who owns an API-key account.
const (
	AccountScopeInstall   = "install"
	AccountScopeWorkspace = "workspace"
)

// AccountView is an API-key account as admins and members see it: never its
// secret value.
type AccountView struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	Program     string  `json:"program"`
	WorkspaceID string  `json:"workspace_id,omitempty"`
	Scope       string  `json:"scope"`
	Name        string  `json:"name"`
	HeldUntil   *int64  `json:"held_until"`
	HeldReason  *string `json:"held_reason"`
	LimitStreak int     `json:"limit_streak"`
	CreatedAt   int64   `json:"created_at"`
	UpdatedAt   int64   `json:"updated_at"`
	Agents      int     `json:"agents"`
}

// AccountCreateArgs creates an install-level or workspace-owned API-key account.
type AccountCreateArgs struct {
	Program string `json:"program"`
	Name    string `json:"name"`
	APIKey  string `json:"api_key"`
}

// AccountUpdateArgs changes an API-key account's name and/or rotates its key.
type AccountUpdateArgs struct {
	Name   *string `json:"name,omitempty"`
	APIKey *string `json:"api_key,omitempty"`
}

const (
	accountNameMost   = 100
	accountAPIKeyMost = 4096
)

func cleanAccountName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", invalid("name", "an account needs a name")
	}
	if len([]rune(name)) > accountNameMost {
		return "", invalid("name", "an account name is at most %d characters", accountNameMost)
	}
	return name, nil
}

func cleanAccountAPIKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if len(key) < masker.MinValue {
		return "", invalid("api_key", "an API key must be at least %d characters", masker.MinValue)
	}
	if len(key) > accountAPIKeyMost {
		return "", invalid("api_key", "an API key is at most %d characters", accountAPIKeyMost)
	}
	if strings.ContainsFunc(key, func(r rune) bool { return unicode.IsControl(r) }) {
		return "", invalid("api_key", "an API key cannot contain control characters or line breaks")
	}
	return key, nil
}

func viewAccount(a core.Account, updatedAt int64, agents int) AccountView {
	scope := AccountScopeInstall
	if a.WorkspaceID != "" {
		scope = AccountScopeWorkspace
	}
	var heldReason *string
	if a.HeldReason != "" {
		r := a.HeldReason
		heldReason = &r
	}
	if updatedAt == 0 {
		updatedAt = a.CreatedAt
	}
	return AccountView{
		ID:          a.ID,
		Kind:        a.Kind,
		Program:     a.Program,
		WorkspaceID: a.WorkspaceID,
		Scope:       scope,
		Name:        a.Name,
		HeldUntil:   msOrNil(a.HeldUntil),
		HeldReason:  heldReason,
		LimitStreak: a.LimitStreak,
		CreatedAt:   a.CreatedAt,
		UpdatedAt:   updatedAt,
		Agents:      agents,
	}
}

// ReadInstallAccounts lists all live install-level API-key accounts.
func (e *Engine) ReadInstallAccounts(ctx context.Context) ([]AccountView, error) {
	db := e.st.In("")
	var accounts []core.Account
	if err := db.List(ctx, &accounts, store.Q{
		Where: []store.Cond{store.Eq("kind", core.AccountAPIKey), store.Null("workspace_id"), store.Null("removed_at")},
		Order: "name, id",
	}); err != nil {
		return nil, err
	}
	return e.viewAccounts(ctx, db, "", accounts)
}

// ReadWorkspaceAccounts lists all live API-key accounts usable by workspaceID:
// workspace-owned accounts first, then install-level accounts.
func (e *Engine) ReadWorkspaceAccounts(ctx context.Context, workspaceID string) ([]AccountView, error) {
	db := e.st.In("")
	var all []core.Account
	if err := db.List(ctx, &all, store.Q{
		Where: []store.Cond{store.Eq("kind", core.AccountAPIKey), store.Null("removed_at")},
		Order: "name, id",
	}); err != nil {
		return nil, err
	}
	var wsOwn, install []core.Account
	for _, a := range all {
		switch a.WorkspaceID {
		case workspaceID:
			wsOwn = append(wsOwn, a)
		case "":
			install = append(install, a)
		}
	}
	return e.viewAccounts(ctx, db, workspaceID, append(wsOwn, install...))
}

func (e *Engine) viewAccounts(ctx context.Context, db store.DB, workspaceID string, accounts []core.Account) ([]AccountView, error) {
	out := make([]AccountView, 0, len(accounts))
	if len(accounts) == 0 {
		return out, nil
	}
	ids := make([]string, len(accounts))
	for i, a := range accounts {
		ids[i] = a.ID
	}
	var keys []core.AccountKey
	if err := db.List(ctx, &keys, store.Where(store.In("account_id", ids))); err != nil {
		return nil, err
	}
	updated := map[string]int64{}
	for _, k := range keys {
		updated[k.AccountID] = k.UpdatedAt
	}
	conds := []store.Cond{store.In("account_id", ids), store.Null("removed_at")}
	if workspaceID != "" {
		conds = append(conds, store.Eq("workspace_id", workspaceID))
	}
	var members []core.Member
	if err := db.List(ctx, &members, store.Where(conds...)); err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, m := range members {
		counts[m.AccountID]++
	}
	for _, a := range accounts {
		out = append(out, viewAccount(a, updated[a.ID], counts[a.ID]))
	}
	return out, nil
}

func (e *Engine) writeAccount(ctx context.Context, workspaceID string, fn func(db store.DB, nextSeq func() int64) error) error {
	if workspaceID != "" {
		return e.st.Write(ctx, workspaceID, func(tx store.Tx) error {
			return fn(tx, tx.NextSeq)
		})
	}
	return e.st.Atomic(ctx, func(db store.DB) error {
		return fn(db, func() int64 { return 0 })
	})
}

// CreateAccount creates an install-level (workspaceID == "") or workspace-owned
// API-key account, storing the sealed key in secrets (workspace) or
// account_api_keys (install).
func (e *Engine) CreateAccount(ctx context.Context, workspaceID, actorID string, a AccountCreateArgs) (AccountView, error) {
	if err := checkProgram(a.Program); err != nil {
		return AccountView{}, err
	}
	name, err := cleanAccountName(a.Name)
	if err != nil {
		return AccountView{}, err
	}
	plain, err := cleanAccountAPIKey(a.APIKey)
	if err != nil {
		return AccountView{}, err
	}
	sealed, err := e.sealSecret(plain)
	if err != nil {
		return AccountView{}, err
	}
	now := e.now().UnixMilli()
	accID := id.New()
	acc := core.Account{
		ID:          accID,
		Kind:        core.AccountAPIKey,
		Program:     a.Program,
		WorkspaceID: workspaceID,
		Name:        name,
		CreatedAt:   now,
	}
	err = e.writeAccount(ctx, workspaceID, func(tx store.DB, nextSeq func() int64) error {
		if n, err := tx.Count(ctx, "programs", store.Eq("program", a.Program)); err != nil {
			return err
		} else if n == 0 {
			if err := tx.Install().EnsureInstallRows(ctx, false, now); err != nil {
				return err
			}
		}
		if err := tx.Insert(ctx, acc); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return conflictErr("an account named %q already exists", name)
			}
			return err
		}
		key := core.AccountKey{
			AccountID:   accID,
			Program:     a.Program,
			WorkspaceID: workspaceID,
			CreatedBy:   actorID,
			UpdatedAt:   now,
		}
		if workspaceID != "" {
			secretID := id.New()
			if err := ClaimID(ctx, tx, workspaceID, "secret", secretID); err != nil {
				return err
			}
			short := strings.ToUpper(strings.ReplaceAll(accID, "-", "")[:12])
			sec := core.Secret{
				ID:          secretID,
				WorkspaceID: workspaceID,
				Name:        "AGENT_ACCOUNT_" + short,
				Description: "API key for agent account " + name,
				Value:       sealed,
				CreatedBy:   actorID,
				CreatedAt:   now,
				UpdatedAt:   now,
				UpdatedSeq:  nextSeq(),
			}
			if err := tx.Insert(ctx, sec); err != nil {
				return err
			}
			key.SecretID = secretID
		} else {
			key.Value = sealed
		}
		return tx.Insert(ctx, key)
	})
	if err != nil {
		return AccountView{}, err
	}
	return viewAccount(acc, now, 0), nil
}

// UpdateAccount renames an API-key account and/or rotates its API key. Only
// accounts owned by workspaceID ("" for install-level) can be updated.
func (e *Engine) UpdateAccount(ctx context.Context, workspaceID, accountID, actorID string, a AccountUpdateArgs) (AccountView, error) {
	if !id.Valid(accountID) {
		return AccountView{}, notFound("account", accountID)
	}
	var newName string
	if a.Name != nil {
		var err error
		if newName, err = cleanAccountName(*a.Name); err != nil {
			return AccountView{}, err
		}
	}
	var sealed string
	if a.APIKey != nil {
		plain, err := cleanAccountAPIKey(*a.APIKey)
		if err != nil {
			return AccountView{}, err
		}
		if sealed, err = e.sealSecret(plain); err != nil {
			return AccountView{}, err
		}
	}
	now := e.now().UnixMilli()
	var updated core.Account
	var keyUpdatedAt int64
	err := e.writeAccount(ctx, workspaceID, func(tx store.DB, nextSeq func() int64) error {
		var acc core.Account
		there, err := store.Find(ctx, tx, &acc, store.Eq("id", accountID), store.Eq("kind", core.AccountAPIKey), store.Null("removed_at"))
		if err != nil {
			return err
		}
		if !there || acc.WorkspaceID != workspaceID {
			return notFound("account", accountID)
		}
		var key core.AccountKey
		if err := tx.Get(ctx, &key, store.Eq("account_id", accountID)); err != nil {
			return err
		}
		keyUpdatedAt = key.UpdatedAt
		accPatch := map[string]any{}
		if a.Name != nil && newName != acc.Name {
			accPatch["name"] = newName
			acc.Name = newName
		}
		if sealed != "" {
			// Rotating the key clears any usage-limit hold on the old key.
			accPatch["held_until"] = nil
			accPatch["held_reason"] = nil
			accPatch["limit_streak"] = 0
			acc.HeldUntil, acc.HeldReason, acc.LimitStreak = 0, "", 0
			if workspaceID != "" {
				if _, err := tx.Update(ctx, "secrets", map[string]any{
					"value":       sealed,
					"description": "API key for agent account " + acc.Name,
					"updated_at":  now,
					"updated_seq": nextSeq(),
				}, store.Eq("id", key.SecretID)); err != nil {
					return err
				}
				if _, err := tx.Update(ctx, "account_api_keys", map[string]any{"updated_at": now}, store.Eq("account_id", accountID)); err != nil {
					return err
				}
			} else {
				if _, err := tx.Update(ctx, "account_api_keys", map[string]any{"value": sealed, "updated_at": now}, store.Eq("account_id", accountID)); err != nil {
					return err
				}
			}
			keyUpdatedAt = now
		} else if a.Name != nil && workspaceID != "" {
			_, _ = tx.Update(ctx, "secrets", map[string]any{"description": "API key for agent account " + acc.Name}, store.Eq("id", key.SecretID))
		}
		if len(accPatch) > 0 {
			if _, err := tx.Update(ctx, "accounts", accPatch, store.Eq("id", accountID)); err != nil {
				if errors.Is(err, store.ErrConflict) {
					return conflictErr("an account named %q already exists", acc.Name)
				}
				return err
			}
		}
		updated = acc
		return nil
	})
	if err != nil {
		return AccountView{}, err
	}
	db := e.st.In("")
	conds := []store.Cond{store.Eq("account_id", accountID), store.Null("removed_at")}
	if workspaceID != "" {
		conds = append(conds, store.Eq("workspace_id", workspaceID))
	}
	n, err := db.Count(ctx, "members", conds...)
	if err != nil {
		return AccountView{}, err
	}
	return viewAccount(updated, keyUpdatedAt, n), nil
}

// DeleteAccount removes an API-key account owned by workspaceID ("" for
// install-level), refusing while any live agent uses it or any run is open on
// it. The accounts row is soft-deleted (removed_at) so historical runs.account_id
// references stay intact while the credential row and secret value are wiped.
func (e *Engine) DeleteAccount(ctx context.Context, workspaceID, accountID string) error {
	if !id.Valid(accountID) {
		return notFound("account", accountID)
	}
	now := e.now().UnixMilli()
	return e.writeAccount(ctx, workspaceID, func(tx store.DB, nextSeq func() int64) error {
		var acc core.Account
		there, err := store.Find(ctx, tx, &acc, store.Eq("id", accountID), store.Eq("kind", core.AccountAPIKey), store.Null("removed_at"))
		if err != nil {
			return err
		}
		if !there || acc.WorkspaceID != workspaceID {
			return notFound("account", accountID)
		}
		agents, err := tx.Count(ctx, "members", store.Eq("account_id", accountID), store.Null("removed_at"))
		if err != nil {
			return err
		}
		if agents > 0 {
			return &Error{
				Code:    CodeConflict,
				Reason:  CodeInUse,
				Message: fmt.Sprintf("this account is used by %d agent(s); switch them to another account first", agents),
			}
		}
		openRuns, err := tx.Count(ctx, "runs", store.Eq("account_id", accountID), store.In("state", []string{core.RunClaimed, core.RunRunning}))
		if err != nil {
			return err
		}
		if openRuns > 0 {
			return &Error{
				Code:    CodeConflict,
				Reason:  CodeInUse,
				Message: "a run is currently using this account; wait for it to finish or stop it first",
			}
		}
		var key core.AccountKey
		hasKey, err := store.Find(ctx, tx, &key, store.Eq("account_id", accountID))
		if err != nil {
			return err
		}
		if _, err := tx.Delete(ctx, "account_api_keys", store.Eq("account_id", accountID)); err != nil {
			return err
		}
		if hasKey && key.SecretID != "" {
			if _, err := tx.Update(ctx, "secrets", map[string]any{
				"value":       "",
				"deleted_at":  now,
				"updated_at":  now,
				"updated_seq": nextSeq(),
			}, store.Eq("id", key.SecretID)); err != nil {
				return err
			}
		}
		_, err = tx.Update(ctx, "accounts", map[string]any{"removed_at": now}, store.Eq("id", accountID))
		return err
	})
}

// resolveAccountKey returns the decrypted API key for an api_key account and
// increments its obs_seq atomically in tx so Run.LoginSeq is monotonic.
func (e *Engine) resolveAccountKey(ctx context.Context, tx store.Tx, acc core.Account) (plain string, loginSeq int64, err error) {
	var key core.AccountKey
	if err := tx.Get(ctx, &key, store.Eq("account_id", acc.ID)); err != nil {
		return "", 0, err
	}
	var sealed string
	if key.SecretID != "" {
		var sec core.Secret
		if err := tx.Get(ctx, &sec, store.Eq("id", key.SecretID), store.Live); err != nil {
			return "", 0, err
		}
		if sec.Value == "" {
			return "", 0, errors.New("account API key secret is empty")
		}
		sealed = sec.Value
	} else {
		sealed = key.Value
	}
	if sealed == "" {
		return "", 0, errors.New("account API key is empty")
	}
	plain, err = e.openSecret(sealed)
	if err != nil {
		return "", 0, err
	}
	nextSeq := key.ObsSeq + 1
	n, err := tx.Update(ctx, "account_api_keys", map[string]any{"obs_seq": nextSeq}, store.Eq("account_id", acc.ID), store.Eq("obs_seq", key.ObsSeq))
	if err != nil || n == 0 {
		return "", 0, cmpErr(err, conflictErr("the account was granted meanwhile: grant again"))
	}
	return plain, nextSeq, nil
}
