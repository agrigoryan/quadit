//go:build unix

package place

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
)

// noIdentity is env with no identity of git's in it, nor any global or
// system configuration: as a machine where git was never told who is who.
func noIdentity(env []string) []string {
	return append(slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		return strings.HasPrefix(kv, "GIT_AUTHOR_") || strings.HasPrefix(kv, "GIT_COMMITTER_") || strings.HasPrefix(kv, "EMAIL=")
	}), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
}

// C19an: a merge commit is the repository's own identity's when git has
// one for it, from its configuration or the environment; else Quadit's,
// never one git would make up from the user and the host.
func TestAMergeIsByTheRepositorysIdentityElseQuadits(t *testing.T) {
	t.Parallel()
	s := newScratch(t)
	ctx := context.Background()
	call := func(env []string) GitCall { return Ungrouped(GitRun{Exe: s.exe}).In(s.main, env) }
	bare := noIdentity(s.env)
	if got, err := MergeIdentity(ctx, call(bare)); err != nil || got != IdentityQuadit {
		t.Fatalf("no identity: %q, %v", got, err)
	}
	// Quadit's, given for the one command: git takes it.
	if out, err := WithIdentity(call(bare), IdentityQuadit).Line(ctx, "var", "GIT_COMMITTER_IDENT"); err != nil || !strings.HasPrefix(out, "Quadit <quadit@localhost> ") {
		t.Fatalf("Quadit's: %q, %v", out, err)
	}
	if got, err := MergeIdentity(ctx, call(s.env)); err != nil || got != IdentityRepository {
		t.Fatalf("the environment's: %q, %v", got, err)
	}
	s.git(s.main, "config", "user.name", "Pat")
	s.git(s.main, "config", "user.email", "pat@example.com")
	if got, err := MergeIdentity(ctx, call(bare)); err != nil || got != IdentityRepository {
		t.Fatalf("the repository's: %q, %v", got, err)
	}
	if g := WithIdentity(call(bare), IdentityRepository); !slices.Equal(g.Env, bare) {
		t.Fatalf("the repository's identity was given another: %q", g.Env)
	}
}
