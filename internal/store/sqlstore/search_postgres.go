// Postgres's full-text index.

package sqlstore

import (
	"context"
	"strings"

	"github.com/agrigoryan/quadit/internal/store"
)

// tsvSearch is Postgres's full-text index: one table whose tsv column the
// database generates from title and body, in the configuration quadit_text
// (version 38): words as they are written, in lower case, without accents.
type tsvSearch struct{}

// index writes d's entry, replacing the one d.EntityID had in this
// workspace as the same kind. An entry of the id that is another
// workspace's, or of another kind, is left as it is, and d is not indexed.
func (tsvSearch) index(ctx context.Context, c conn, d store.SearchDoc) error {
	_, err := c.exec(ctx, `INSERT INTO search_index (workspace_id, kind, entity_id, scope_type, scope_id, project_id, audience_id, title, body)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (entity_id) DO UPDATE SET scope_type = excluded.scope_type, scope_id = excluded.scope_id,
			project_id = excluded.project_id, audience_id = excluded.audience_id, title = excluded.title, body = excluded.body
			WHERE search_index.workspace_id = excluded.workspace_id AND search_index.kind = excluded.kind`,
		c.workspaceID, d.Kind, d.EntityID, d.ScopeType, d.ScopeID, nullIfEmpty(d.ProjectID), nullIfEmpty(d.AudienceID), d.Title, d.Body)
	return err
}

// nullIfEmpty is NULL for "", which the index's id columns need, else s.
func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// unindex removes an entity's entry in this workspace, if it has one.
func (tsvSearch) unindex(ctx context.Context, c conn, entityID string) error {
	_, err := c.exec(ctx, `DELETE FROM search_index WHERE entity_id = ? AND workspace_id = ?`, entityID, c.workspaceID)
	return err
}

// unindexWorkspace removes the workspace's entries.
func (tsvSearch) unindexWorkspace(ctx context.Context, c conn, workspaceID string) error {
	_, err := c.exec(ctx, `DELETE FROM search_index WHERE workspace_id = ?`, workspaceID)
	return err
}

// match puts the tsquery first in the arguments: the headline in the select
// list uses it, and rank reuses it for the ORDER BY.
func (tsvSearch) match(w *clause, terms []string, ws string) string {
	// Each term is quoted: a term holds any character beyond ASCII, and
	// one the query syntax reads as an operator or a space (a curly quote,
	// a no-break space) would make the query fail. A term holds no ASCII
	// quote to escape.
	for i := range terms {
		terms[i] = "'" + terms[i] + "':*"
	}
	tsQuery := strings.Join(terms, " & ")
	w.add(`tsv @@ to_tsquery('quadit_text', ?)`, tsQuery)
	w.add(`workspace_id = ?`, ws)
	w.args = append([]any{tsQuery}, w.args...)
	return `SELECT kind, entity_id, scope_type, scope_id, COALESCE(CAST(project_id AS TEXT), ''), title,
			ts_headline('quadit_text', body, to_tsquery('quadit_text', ?), 'MaxWords=18, MinWords=6, StartSel=**, StopSel=**')
			FROM search_index WHERE `
}

// rank orders by how well each entry matches; it passes the tsquery again
// for the ORDER BY.
func (tsvSearch) rank(w *clause) string {
	w.args = append(w.args, w.args[0])
	return ` ORDER BY ts_rank(tsv, to_tsquery('quadit_text', ?)) DESC`
}
