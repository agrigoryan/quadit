// Package engine applies changes. Every write to a workspace, from a person
// in the browser or an agent on the API, is a named change with an id made by
// the caller. The engine checks it, writes the rows and the events in one
// transaction, and remembers the id so the same change sent twice is applied
// once. Callers name a change and its arguments (Apply, Batch); the engine
// hides the transaction, the rules each change keeps, the events, inbox,
// watchers and search entries a change brings, and the record of ids
// already applied.
//
// How the package is laid out:
//
//	engine.go       the Engine and its constructor
//	apply.go        Apply and Batch: a change, its result, the transaction,
//	                a resent id, approvals
//	actor.go        who sends a change, and the person an agent works for
//	register.go     the table of change types and register, which adds one
//	args.go         reading a change's arguments, strictly
//	opt.go          Opt, an argument that tells absent from null
//	errors.go       Error, the refusal codes, and saying in a caller's words
//	                what was wrong
//	cx.go           cx, what a handler works with; events and where they go
//	patch.go        an update's changed fields; save and trash
//	ranks.go        a row's place in its list: a new row's rank, a rank
//	                given
//	resolve.go      finding rows by what people call them (SVA-12, @ann)
//	notify.go       the inbox, watchers, mentions and the search index
//	memo.go         a transaction that remembers small rows it read
//	sys.go          writes the engine makes itself (rules, roll-overs)
//	maintain.go     reindexing and purging, run in the background
//	catalog.go      the list of change types and their arguments, for callers
//	task_query.go   a task query made into the store's filter, every name
//	                resolved
//	ch_<what>.go    the changes to one kind of thing (ch_labels.go: label.*),
//	                registered in the file's init, with what only they use
//	ch_task*.go     task.*: create, update, move, take; saving a task, the
//	                checks on it, and its fields
//	ch_doc*.go      doc.*: create and update, edit and write, versions; a
//	                page's blocks, its project, and who may see it and the
//	                pages under it (ch_doc_private.go)
//	ch_bootstrap.go a new workspace and its owner
//
// A handler is a func(c *cx, a Args) error. Its arguments arrive read, with
// unknown fields refused, and the catalog describes the change by the
// fields of Args.
package engine

import (
	"errors"
	"time"

	"github.com/agrigoryan/quadit/internal/store"
)

// Engine applies changes to one store.
type Engine struct {
	st  store.Store
	now func() time.Time
	// secrets seals a secret before it is stored; nil keeps none.
	secrets Secrets
	// OnCommit, when set, is called after a write commits with the
	// workspace and its new position in the feed. It runs on the goroutine
	// that made the write, before Apply, Batch or System returns, so it
	// must not block; it is not called for a dry run or a write that failed.
	OnCommit func(workspaceID string, seq int64)
	// OnTranscript, when set, is called after a write of a run's
	// transcript commits (Runner.Items), with the run, as OnCommit is.
	OnTranscript func(runID string)
	// QuitPaused, when set, says the desktop's quit pause holds: the
	// agents' grants wait paused, as the admin's pause makes them.
	QuitPaused func() bool
}

// Secrets keeps what changes give that is secret (a workspace secret, an
// integration's token, a webhook's signing secret), with the install's key:
// Seal encrypts one to be stored, and Digest gives a keyed digest of one,
// by which an approval knows the change it covers without keeping the
// secret.
type Secrets interface {
	Seal(plain string) (string, error)
	Digest(plain string) string
}

// New returns an engine over st that keeps secrets with secrets. An engine
// made with nil refuses every change that would store one, or an approval
// for one, rather than store it as sent.
func New(st store.Store, secrets Secrets) *Engine {
	return &Engine{st: st, now: time.Now, secrets: secrets}
}

// errNoSealer refuses a secret to an engine made without a way to seal it.
var errNoSealer = errors.New("this engine was made without a way to encrypt secrets, so it keeps none")

// sealSecret encrypts a secret before it is stored.
func (e *Engine) sealSecret(plain string) (string, error) {
	if e.secrets == nil {
		return "", errNoSealer
	}
	return e.secrets.Seal(plain)
}

// secretOpener is implemented by auth.Sealer (and test doubles that support
// decryption) so the engine can decrypt API-key credentials at grant time.
type secretOpener interface {
	Open(sealed string) (string, error)
}

// openSecret decrypts a sealed secret for internal use (e.g. an API-key
// account at grant time).
func (e *Engine) openSecret(sealed string) (string, error) {
	if e.secrets == nil {
		return "", errNoSealer
	}
	opener, ok := e.secrets.(secretOpener)
	if !ok {
		return "", errors.New("this engine cannot open sealed secrets")
	}
	return opener.Open(sealed)
}

// sealIfGiven is sealSecret for a secret that may be left empty: none is
// stored as none.
func (e *Engine) sealIfGiven(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	return e.sealSecret(plain)
}

// Store returns the store, for reads.
func (e *Engine) Store() store.Store { return e.st }

// SetClock makes the engine read the time from now: a test that moves it
// on, or a server whose clock is pinned (server.Config.Clock). Set it
// before the engine is used.
func (e *Engine) SetClock(now func() time.Time) { e.now = now }

// Now returns the engine's clock in Unix milliseconds.
func (e *Engine) Now() int64 { return e.now().UnixMilli() }
