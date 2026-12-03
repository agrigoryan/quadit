// SQLite's full-text index.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/agrigoryan/quadit/internal/store"
)

// ftsSearch is SQLite's full-text index: an FTS5 virtual table, plus a
// search_map table from entity id to the virtual table's rowid.
type ftsSearch struct{}

// index writes d's entry: the old one goes first, as FTS5 has no upsert.
// An entry of the id that is another workspace's, or of another kind, is
// left as it is, and d is not indexed.
func (ftsSearch) index(ctx context.Context, c conn, d store.SearchDoc) error {
	var ws, kind string
	err := c.row(ctx, `SELECT s.workspace_id, s.kind FROM search_map m JOIN search_index s ON s.rowid = m.rid WHERE m.entity_id = ?`, d.EntityID).Scan(&ws, &kind)
	switch {
	case err == nil && (ws != c.workspaceID || kind != d.Kind):
		return nil
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if err := c.Unindex(ctx, d.EntityID); err != nil {
		return err
	}
	res, err := c.exec(ctx, `INSERT INTO search_index (title, body, workspace_id, kind, entity_id, scope_type, scope_id, project_id, audience_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, d.Title, d.Body, c.workspaceID, d.Kind, d.EntityID, d.ScopeType, d.ScopeID, d.ProjectID, d.AudienceID)
	if err != nil {
		return err
	}
	rowID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	_, err = c.exec(ctx, `INSERT INTO search_map (entity_id, rid) VALUES (?, ?)`, d.EntityID, rowID)
	return err
}

// unindex removes an entity's entry in this workspace and its rowid, if
// it has one.
func (ftsSearch) unindex(ctx context.Context, c conn, entityID string) error {
	var rowID int64
	err := c.row(ctx, `SELECT rid FROM search_map WHERE entity_id = ?`, entityID).Scan(&rowID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // not indexed
	}
	if err != nil {
		return err
	}
	if _, err := c.exec(ctx, `DELETE FROM search_index WHERE rowid = ? AND workspace_id = ?`, rowID, c.workspaceID); err != nil {
		return err
	}
	// The rowid goes with its entry; another workspace's keeps both.
	_, err = c.exec(ctx, `DELETE FROM search_map WHERE entity_id = ? AND NOT EXISTS (SELECT 1 FROM search_index WHERE rowid = ?)`, entityID, rowID)
	return err
}

// unindexWorkspace removes the workspace's entries and their rowids. The
// rowids go first, while the entries still say whose they are.
func (ftsSearch) unindexWorkspace(ctx context.Context, c conn, workspaceID string) error {
	if _, err := c.exec(ctx, `DELETE FROM search_map WHERE rid IN (SELECT rowid FROM search_index WHERE workspace_id = ?)`, workspaceID); err != nil {
		return err
	}
	_, err := c.exec(ctx, `DELETE FROM search_index WHERE workspace_id = ?`, workspaceID)
	return err
}

// match asks for every term as a prefix, in the workspace.
func (ftsSearch) match(w *clause, terms []string, ws string) string {
	for i := range terms {
		terms[i] = `"` + terms[i] + `"*`
	}
	w.add(`search_index MATCH ?`, strings.Join(terms, " "))
	w.add(`workspace_id = ?`, ws)
	return `SELECT kind, entity_id, scope_type, scope_id, COALESCE(project_id, ''), title,
			snippet(search_index, 1, '**', '**', '…', 18) FROM search_index WHERE `
}

// rank orders by how well each entry matches, a word in the title
// counting for ten times one in the body, so that a title match comes
// first, as Postgres's ts_rank puts it (title weighed 1.0, body 0.4). The
// same 1.0 and 0.4 would not do here: bm25 scores each column against its
// length, and a short body that names the word three times would come
// before a title that names it once. The weights are the index's rank,
// set by version 38.
func (ftsSearch) rank(*clause) string { return ` ORDER BY rank` }
