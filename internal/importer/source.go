// The Source interface, the list of sources, and Read.

package importer

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strings"
)

// Source reads one kind of export or service into a Plan. Each source is
// in its own file; adding one means writing that file and naming it in
// sources below.
type Source interface {
	// Kind is the name the source is asked for by: "linear", "orbit".
	Kind() string
	// Read turns what is at source (a file, a folder, an address) into a
	// plan, until ctx ends. A source read from a service reaches it as
	// via says.
	Read(ctx context.Context, source string, opts Options, via Service) (Plan, error)
}

// Service is how a source read from a service (github, orbit) reaches it.
type Service struct {
	// Client makes the requests: on the server, one that keeps to the
	// addresses it may reach for its users.
	Client *http.Client
	// MaxFile is the most bytes a file fetched may hold; a larger one is
	// not brought over, and the plan says so.
	MaxFile int64
	// MaxItems and MaxBytes bound one read: how many tasks it brings, and
	// how many bytes its files hold all together, so that a service that
	// answers without end does not fill the memory or the disk. A read past
	// either fails, saying so. Zero means defaultMaxItems, defaultMaxBytes.
	MaxItems int
	MaxBytes int64
	// MaxText bounds the bytes of the lists a read holds in memory (task
	// pages, with their descriptions) before it plans. Zero means
	// defaultMaxText.
	MaxText int64
}

// What one read takes at most when its Service does not say: far more than
// a real workspace holds.
const (
	defaultMaxItems = 200_000
	defaultMaxBytes = 50 << 30
	defaultMaxText  = 512 << 20
)

func (s Service) maxItems() int   { return cmp.Or(s.MaxItems, defaultMaxItems) }
func (s Service) maxBytes() int64 { return cmp.Or(s.MaxBytes, defaultMaxBytes) }
func (s Service) maxText() int64  { return cmp.Or(s.MaxText, defaultMaxText) }

// Options carries what a source needs beyond its path or address: a token,
// a workspace.
type Options map[string]string

var sources = []Source{
	linear{},
	trello{},
	asana{},
	jira{},
	github{},
	folder{kind: "markdown"},
	folder{kind: "obsidian"},
	notion{},
	orbit{},
}

// Kinds lists what can be imported.
var Kinds = func() []string {
	var out []string
	for _, s := range sources {
		out = append(out, s.Kind())
	}
	return out
}()

// Read turns a source into a plan, until ctx ends. A read that fails
// leaves nothing behind: what it had copied to this machine is removed, so
// only a plan read without an error needs closing. via is how the sources
// read from a service (github, orbit) reach it.
func Read(ctx context.Context, kind, source string, opts map[string]string, via Service) (Plan, error) {
	for _, s := range sources {
		if s.Kind() == kind {
			plan, err := s.Read(ctx, source, opts, via)
			if err != nil {
				plan.Close()
				return Plan{}, err
			}
			return plan, nil
		}
	}
	return Plan{}, fmt.Errorf("unknown source %q; sources are: %s", kind, strings.Join(Kinds, ", "))
}
