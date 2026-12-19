// Sources: the folder a project's agents work in on the host that runs
// them (design note v3.2, 2.3).

package core

// Kinds of project sources (ProjectSource.Kind).
const (
	SourceKindLocal = "local"
	SourceKindGit   = "git"
)

// SourceKinds are the supported values of ProjectSource.Kind.
var SourceKinds = []string{SourceKindLocal, SourceKindGit}

// Where a source stands, as its last check found it (ProjectSource.State).
const (
	SourceUnchecked      = "unchecked"
	SourceReady          = "ready"
	SourceMissing        = "missing"
	SourceNotAFolder     = "not_a_folder"
	SourceNotARepository = "not_a_repository"
	SourceNotTop         = "not_top"
	SourceBaseMissing    = "base_missing"
	SourceUnreadable     = "unreadable"
	SourceUnknown        = "unknown"
	SourceInsideData     = "inside_data"
	SourceChanged        = "changed"
	SourceConflict       = "conflict"
)

// Why a source was retired (ProjectSource.RetiredWhy).
const (
	SourceMoved    = "moved"
	SourceCleared  = "cleared"
	SourceRepinned = "repinned"
)

// ProjectSource is one incarnation of a project's source: its path, its
// mode (FolderModes) and, in worktree mode, its base and its merge and push
// policies. Rev grows with each change of them; a change of path makes a
// new row, the old one retired. The check's facts (State, Canonical,
// CommonDir, BaseRef, Identity, CommonID) are of the binding that checked
// it (CheckedBinding): another binding's check reads unchecked.
type ProjectSource struct {
	ID                string `json:"id" db:"id"`
	WorkspaceID       string `json:"-" db:"workspace_id"`
	ProjectID         string `json:"project_id" db:"project_id"`
	Kind              string `json:"kind" db:"kind"` // SourceKindLocal, SourceKindGit
	Path              string `json:"path" db:"path"`
	Mode              string `json:"mode" db:"mode"`
	Base              string `json:"base,omitempty" db:"base,null"`
	MergePolicy       string `json:"merge_policy,omitempty" db:"merge_policy,null"` // MergeModes
	PushPolicy        string `json:"push_policy,omitempty" db:"push_policy,null"`   // PushModes
	Rev               int    `json:"rev" db:"rev"`
	State             string `json:"state" db:"state"`
	StateWords        string `json:"state_words,omitempty" db:"state_words"`
	Canonical         string `json:"-" db:"canonical"`
	CommonDir         string `json:"-" db:"common_dir"`
	BaseRef           string `json:"-" db:"base_ref"`
	MergeIdentity     string `json:"merge_identity,omitempty" db:"merge_identity"`
	Identity          string `json:"-" db:"identity"`
	CommonID          string `json:"-" db:"common_id"`
	CheckedBinding    int64  `json:"-" db:"checked_binding"`
	AskedSeq          int64  `json:"-" db:"asked_seq"`
	ObsSeq            int64  `json:"-" db:"obs_seq"`
	SeenSeq           int64  `json:"-" db:"seen_seq"`
	AnsweredSeq       int64  `json:"-" db:"answered_seq"`
	ConflictWith      string `json:"conflict_with,omitempty" db:"conflict_with,null"`
	CheckedAt         int64  `json:"checked_at,omitempty" db:"checked_at,null"`
	SetBy             string `json:"set_by" db:"set_by"`
	SetByInstallAdmin bool   `json:"-" db:"set_by_install_admin"`
	SetAt             int64  `json:"set_at" db:"set_at"`
	RetiredAt         int64  `json:"retired_at,omitempty" db:"retired_at,null"`
	RetiredBy         string `json:"retired_by,omitempty" db:"retired_by,null"`
	RetiredWhy        string `json:"retired_why,omitempty" db:"retired_why,null"`
	UpdatedSeq        int64  `json:"updated_seq" db:"updated_seq"`
}

// SourceGit holds the remote configuration of a server-managed git source
// (ProjectSource.Kind == SourceKindGit), cloned into <data>/agents/clones/<source-id>.
type SourceGit struct {
	SourceID    string `json:"source_id" db:"source_id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	URL         string `json:"url" db:"url"`
	SecretID    string `json:"secret_id,omitempty" db:"secret_id,null"`
	Subfolder   string `json:"subfolder,omitempty" db:"subfolder"`
}
