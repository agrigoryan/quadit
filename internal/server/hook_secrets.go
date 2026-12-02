package server

// The secrets that sign calls between Quadit and another server: a
// webhook's, which signs what Quadit sends, and a GitHub integration's,
// which signs what GitHub sends. Both are kept sealed with the install's
// secret, as the vault's are, so a copy of the database alone does not
// let anyone sign as either side.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/store"
)

// plainMark is put by migration 0037 in front of a secret stored before
// these were sealed, which SQL could not seal; sealPlainHookSecrets seals
// them when the server starts. A sealed secret never starts with it.
const plainMark = "plain:"

// openHookSecret is a stored hook secret in plain text: "" for none.
func (s *Server) openHookSecret(stored string) (string, error) {
	if plain, ok := strings.CutPrefix(stored, plainMark); ok {
		return plain, nil
	}
	return s.sealer.Open(stored)
}

// sealPlainHookSecrets seals the hook secrets the migration, or a restore
// of an older archive, left marked plain. It runs as the server starts,
// before anything else of it writes them; a webhook's is sealed only where
// it is still the value read, so one set meanwhile (by another server on
// the same database) keeps its new value.
func (s *Server) sealPlainHookSecrets(ctx context.Context) error {
	var hooks []core.Webhook
	if err := s.st.List(ctx, &hooks, store.Q{Where: []store.Cond{store.Like("secret", plainMark+"%")}}); err != nil {
		return err
	}
	var errs []error
	for _, h := range hooks {
		if !strings.HasPrefix(h.Secret, plainMark) { // LIKE takes any case
			continue
		}
		sealed, err := s.sealer.Seal(strings.TrimPrefix(h.Secret, plainMark))
		if err == nil {
			_, err = s.st.Update(ctx, "webhooks", map[string]any{"secret": sealed}, store.Eq("id", h.ID), store.Eq("secret", h.Secret))
		}
		errs = append(errs, err)
	}
	var integrations []core.Integration
	if err := s.st.List(ctx, &integrations, store.Q{Where: []store.Cond{store.Eq("kind", "github")}}); err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, in := range integrations {
		errs = append(errs, s.sealPlainGitHubHookSecret(ctx, in))
	}
	return errors.Join(errs...)
}

// sealPlainGitHubHookSecret seals one integration's GitHub hook secret
// when it is marked plain, keeping the rest of its state as it is.
func (s *Server) sealPlainGitHubHookSecret(ctx context.Context, in core.Integration) error {
	// A state that is not an object holds no secret: it reads as none.
	var state map[string]any
	_ = json.Unmarshal(in.State, &state)
	marked, _ := state["hook_secret"].(string)
	plain, ok := strings.CutPrefix(marked, plainMark)
	if !ok {
		return nil
	}
	sealed, err := s.sealer.Seal(plain)
	if err != nil {
		return err
	}
	state["hook_secret"] = sealed
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	_, err = s.st.Update(ctx, "integrations", map[string]any{"state": json.RawMessage(raw)}, store.Eq("id", in.ID))
	return err
}
