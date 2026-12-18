package place

import (
	"context"
	"slices"
)

// Whose name a merge commit Quadit makes carries (C19an): the
// repository's own identity, when git has one for it; else Quadit's.
const (
	IdentityRepository = "repository"
	IdentityQuadit     = "quadit"
)

// quaditIdentity is the author and committer of a merge commit in a
// repository git has no identity for, given for that one command.
var quaditIdentity = []string{
	"GIT_AUTHOR_NAME=Quadit", "GIT_AUTHOR_EMAIL=quadit@localhost",
	"GIT_COMMITTER_NAME=Quadit", "GIT_COMMITTER_EMAIL=quadit@localhost",
}

// MergeIdentity is whose identity a commit git makes in g's folder would
// carry: the repository's when git has both an author and a committer
// for it from its configuration or the environment (asked with
// user.useConfigOnly, so a name and an address git would make up from the
// user and the host name are not taken for one), else Quadit's. An error
// is a git that could not be asked.
func MergeIdentity(ctx context.Context, g GitCall) (string, error) {
	for _, ident := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		_, code, err := g.RunCode(ctx, "-c", "user.useConfigOnly=true", "var", ident)
		switch {
		case err == nil:
			continue
		case code > 0: // git's refusal: no identity of its own
			return IdentityQuadit, nil
		}
		return "", err
	}
	return IdentityRepository, nil
}

// WithIdentity is g with identity's author and committer in its
// environment: Quadit's for IdentityQuadit; g as it is for the
// repository's.
func WithIdentity(g GitCall, identity string) GitCall {
	if identity == IdentityQuadit {
		g.Env = append(slices.Clone(g.Env), quaditIdentity...)
	}
	return g
}
