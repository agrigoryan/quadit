// A workspace's own emoji.

package core

// CustomEmojiIcon prefixes an icon that is a custom emoji: "emoji:" and its id.
const CustomEmojiIcon = "emoji:"

// CustomEmoji is an image a workspace uploaded once, under a name, to use
// as an icon anywhere (a project's, an epic's, a page's): such an icon is
// CustomEmojiIcon and its id. Its file is shown to every member.
type CustomEmoji struct {
	ID          string `json:"id" db:"id"`
	WorkspaceID string `json:"-" db:"workspace_id"`
	// Name is written :name: by people and agents: letters, digits, _ and -,
	// in lower case, one emoji's while it is out of the trash.
	Name       string `json:"name" db:"name"`
	FileID     string `json:"file_id" db:"file_id"`
	CreatedBy  string `json:"created_by" db:"created_by"`
	CreatedAt  int64  `json:"created_at" db:"created_at"`
	UpdatedSeq int64  `json:"updated_seq" db:"updated_seq"`
	DeletedAt  int64  `json:"deleted_at,omitempty" db:"deleted_at,null"`
}
