// Lists of ids in conditions: a statement carries only so many values
// (SQLite 32,766, Postgres 65,535), so a read or a write by a list that
// grows with the data (the open runs, their people, their items) is made in
// chunks of distinct ids.

package store

import (
	"context"
	"slices"
)

// ChunkSize is the most ids one In condition of ListIn or UpdateIn holds.
const ChunkSize = 500

// Distinct is ids without repeats or empty ones, in the order first met.
func Distinct(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, v := range ids {
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// Strings is ids of a named type (core.ThreadID) as strings.
func Strings[ID ~string](ids []ID) []string {
	if s, ok := any(ids).([]string); ok {
		return s
	}
	out := make([]string, len(ids))
	for i, v := range ids {
		out[i] = string(v)
	}
	return out
}

// Chunks is the distinct ids, in lists of at most ChunkSize.
func Chunks(ids []string) [][]string {
	return slices.Collect(slices.Chunk(Distinct(ids), ChunkSize))
}

// lister is what ListIn reads with: a DB, a Tx or a Store.
type lister interface {
	List(ctx context.Context, dst any, q Q) error
}

// updater is what UpdateIn writes with.
type updater interface {
	Update(ctx context.Context, table string, set map[string]any, where ...Cond) (int64, error)
}

// ListIn lists the rows of T whose col is one of ids and that match where,
// a chunk of distinct ids at a time: each row once, in no set order. No
// ids reads nothing.
func ListIn[T any, ID ~string](ctx context.Context, db lister, col string, ids []ID, where ...Cond) ([]T, error) {
	var out []T
	for _, chunk := range Chunks(Strings(ids)) {
		var rows []T
		if err := db.List(ctx, &rows, Where(append(slices.Clip(where), In(col, chunk))...)); err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// UpdateIn writes set to the rows of table whose col is one of ids and that
// match where, a chunk of distinct ids at a time, and says how many it
// wrote. No ids writes nothing.
func UpdateIn(ctx context.Context, db updater, table string, set map[string]any, col string, ids []string, where ...Cond) (int64, error) {
	var n int64
	for _, chunk := range Chunks(ids) {
		m, err := db.Update(ctx, table, set, append(slices.Clip(where), In(col, chunk))...)
		if err != nil {
			return n, err
		}
		n += m
	}
	return n, nil
}
