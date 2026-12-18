package importold_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/backup"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/importold"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/settings"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

type M = map[string]any

// oldArchive is the backup Quadit 0.12.1 made (testdata/README.md), and
// the install secret that sealed it.
func oldArchive(t *testing.T) ([]byte, *auth.Sealer) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "quadit-0.12.1.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	secret, err := os.ReadFile(filepath.Join("testdata", "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := auth.NewSealer(secret)
	if err != nil {
		t.Fatal(err)
	}
	return raw, sealer
}

// otherSecret is the secret of an install that is not the old one.
func otherSecret(t *testing.T) *auth.Sealer {
	t.Helper()
	sealer, err := auth.NewSealer([]byte("a fresh install's own secret"))
	if err != nil {
		t.Fatal(err)
	}
	return sealer
}

// importInto reads the archive and writes it into st and files, and gives
// the report.
func importInto(t *testing.T, st store.Store, files blob.Store, sealer *auth.Sealer, archive []byte, workspaces ...string) importold.Report {
	t.Helper()
	ctx := context.Background()
	im, err := importold.Read(bytes.NewReader(archive), sealer, workspaces)
	if err != nil {
		t.Fatal(err)
	}
	if written, err := im.Write(ctx, st, files); err != nil || written != importold.Imported {
		t.Fatal(written, err)
	}
	return im.Report()
}

// serve starts a server on the install and gives its address.
func serve(t *testing.T, st store.Store, files blob.Store, sealer *auth.Sealer) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	hs := httptest.NewUnstartedServer(nil)
	base := "http://" + hs.Listener.Addr().String()
	srv := server.New(ctx, server.Config{DataDir: t.TempDir(), BaseURL: base, Version: "test"}, st, files, sealer)
	hs.Config.Handler = srv.Handler()
	hs.Start()
	// Its loops are not run (srv.Run): nothing is purged from the trash
	// however old the fixture's times grow, and no webhook is delivered.
	t.Cleanup(func() {
		cancel()
		hs.Close()
	})
	return base
}

// person is someone signed in to a server, calling it as the web app does.
type person struct {
	t    *testing.T
	base string
	hc   *http.Client
}

// signIn signs in with an email and a password, and gives the person and
// what the server answered.
func signIn(t *testing.T, base, email, password string) (*person, string) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	p := &person{t: t, base: base, hc: &http.Client{Jar: jar}}
	return p, p.call("POST", "/api/v1/auth/login", M{"email": email, "password": password}, http.StatusOK)
}

// call sends a request and checks the answer's status; it gives the body.
func (p *person) call(method, path string, body any, want int) string {
	p.t.Helper()
	var in io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		in = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, p.base+path, in)
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.hc.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		p.t.Fatalf("%s %s: %d, want %d: %s", method, path, resp.StatusCode, want, out)
	}
	return string(out)
}

// change applies one change in a workspace and gives the answer.
func (p *person) change(ws, typ string, args M) string {
	p.t.Helper()
	return p.call("POST", "/api/v1/w/"+ws+"/changes", M{"id": id.New(), "type": typ, "args": args}, http.StatusOK)
}

// get loads the row of a table matching where, through the store.
func get[T any](t *testing.T, db store.DB, where ...store.Cond) T {
	t.Helper()
	var row T
	if err := db.Get(context.Background(), &row, where...); err != nil {
		t.Fatal(err)
	}
	return row
}

// TestTheOldBackupComesOverWhole imports the backup of 0.12.1 into each
// kind of database with the secret that sealed it, and reads the result
// through a server: the owner signs in with her old password; the tasks,
// their threads, results and questions, the pages with their comment
// marks, the database and its view, the stored files are there as they
// were; the agents are suspended with no program and can be given one,
// helpers are removed, nothing is queued to run; the feed goes on from
// the old sequence; and what is not carried is not there.
func TestTheOldBackupComesOverWhole(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		archive, sealer := oldArchive(t)
		files, _ := blob.NewDisk(t.TempDir())
		report := importInto(t, st, files, sealer, archive)
		if report.Sealed == 0 || len(report.LeftOut) != 0 {
			t.Errorf("sealed values: %d came, left out %v", report.Sealed, report.LeftOut)
		}

		t.Run("what is not carried is not there", func(t *testing.T) {
			for _, table := range []string{"api_tokens", "sessions", "invites", "cursors", "webhook_deliveries"} {
				if n, _ := st.Count(ctx, table); n != 0 {
					t.Errorf("%d rows of %s", n, table)
				}
			}
			if report.NotCarried["events"] == 0 || report.NotCarried["listeners"] != 1 || report.NotCarried["api_tokens"] != 1 {
				t.Errorf("the report of what is not carried: %v", report.NotCarried)
			}
		})

		games := get[core.Workspace](t, st, store.Eq("slug", "games"))
		db := st.In(games.ID)
		if games.DispatchedSeq != games.Seq || games.Seq == 0 {
			t.Errorf("games: sequence %d, sent up to %d", games.Seq, games.DispatchedSeq)
		}
		// Every workspace that came may run the install's agents, and has
		// them on, as the upgrade to 53 left every workspace there was.
		var spaces []core.Workspace
		if err := st.List(ctx, &spaces, store.Q{}); err != nil {
			t.Fatal(err)
		}
		for _, ws := range spaces {
			if a := get[core.WorkspaceAgents](t, st.In(ws.ID), store.Eq("workspace_id", ws.ID)); !a.Allowed || !a.Enabled {
				t.Errorf("%s's agents: %+v", ws.Slug, a)
			}
		}
		base := serve(t, st, files, sealer)
		ada, _ := signIn(t, base, "ada@example.com", "ada long password")

		t.Run("tasks, threads, results and questions", func(t *testing.T) {
			out := ada.call("GET", "/api/v1/w/games/tasks/SVA-1", nil, http.StatusOK)
			for _, want := range []string{"Boss explosion effect", "First pass of the explosion is up.", "Looks right at 1x; trying 2x next.",
				"plays at 1x and 2x", "Ring or burst?", "boss.png"} {
				if !strings.Contains(out, want) {
					t.Errorf("SVA-1 does not show %q: %s", want, out)
				}
			}
			sub := get[core.Task](t, db, store.Eq("key", "SVA-3"))
			parent := get[core.Task](t, db, store.Eq("key", "SVA-2"))
			if sub.ParentID != parent.ID {
				t.Errorf("SVA-3 is under %q, want SVA-2", sub.ParentID)
			}
			if n, _ := db.Count(ctx, "task_relations"); n != 1 {
				t.Errorf("%d relations", n)
			}
			taken := get[core.Task](t, db, store.Eq("key", "SVA-1"))
			if taken.LeaseHolderID != "" || taken.LeaseUntil != 0 {
				t.Errorf("SVA-1 is still held: %q until %d", taken.LeaseHolderID, taken.LeaseUntil)
			}
		})

		t.Run("an open approval is closed, its wait with it, and other questions stay", func(t *testing.T) {
			approval := get[core.Decision](t, db, store.Eq("question", "Delete the old notes?"))
			if approval.State != core.StateNotNeeded || approval.OutcomeNote != "asked before the import; ask again" || approval.DecidedAt == 0 {
				t.Errorf("the approval: %s, %q", approval.State, approval.OutcomeNote)
			}
			if ops1 := get[core.Task](t, db, store.Eq("key", "OPS-1")); ops1.WaitingOnID != "" {
				t.Errorf("OPS-1 still waits on %s: %s", ops1.WaitingOnID, ops1.WaitingOnNote)
			}
			if open := get[core.Decision](t, db, store.Eq("question", "Three phases or two?")); open.State != core.StateOpen {
				t.Errorf("the open choice is %s", open.State)
			}
			if sva2 := get[core.Task](t, db, store.Eq("key", "SVA-2")); sva2.WaitingOnNote != "answer: Three phases or two?" {
				t.Errorf("SVA-2 no longer waits on its open question: %q", sva2.WaitingOnNote)
			}
			if answered := get[core.Decision](t, db, store.Eq("question", "Ring or burst?")); answered.State != core.StatePicked {
				t.Errorf("the answered choice is %s", answered.State)
			}
		})

		t.Run("pages, comment marks, the database and its view", func(t *testing.T) {
			page := get[core.Doc](t, db, store.Eq("title", "Boss design"))
			// The page comes with a thread of a fresh id, its comment in it.
			if page.ThreadID == "" || string(page.ThreadID) == page.ID {
				t.Errorf("the page's thread: %q", page.ThreadID)
			}
			mark := get[core.Message](t, db, store.Eq("thread_id", page.ThreadID), store.NotNull("block_id"))
			out := ada.call("GET", "/api/v1/w/games/docs/"+page.ID, nil, http.StatusOK)
			if !strings.Contains(out, `"comment":"`+mark.ID+`"`) || !strings.Contains(out, "three phases") {
				t.Errorf("the page lost its comment mark: %s", out)
			}
			sprites := get[core.Doc](t, db, store.Eq("title", "Sprites"))
			if view := get[core.DBView](t, db, store.Eq("database_id", sprites.ID)); view.Name != "Board" {
				t.Errorf("the database's view is %q", view.Name)
			}
			ada.call("GET", "/api/v1/w/games/docs/"+sprites.ID, nil, http.StatusOK)
			private := get[core.Doc](t, db, store.Eq("title", "Ada private notes"))
			if private.OwnerID == "" {
				t.Error("Ada's private page is no longer private")
			}
			if memory := get[core.Doc](t, db, store.Eq("title", "Explosions")); memory.MemoryOf == "" {
				t.Error("the agent's memory is no longer its memory")
			}
			if gone := get[core.Doc](t, db, store.Eq("title", "Scratch")); gone.DeletedAt == 0 {
				t.Error("the page in the trash came out of it")
			}
			if gone := get[core.Task](t, db, store.Eq("key", "OPS-3")); gone.DeletedAt == 0 {
				t.Error("the task in the trash came out of it")
			}
		})

		t.Run("stored files and emoji", func(t *testing.T) {
			pic := get[core.File](t, db, store.Eq("name", "boss.png"))
			if got := ada.call("GET", "/f/"+pic.ID+"/boss.png", nil, http.StatusOK); !strings.HasPrefix(got, "\x89PNG") || int64(len(got)) != pic.Size {
				t.Errorf("the picture's bytes: %d of %d", len(got), pic.Size)
			}
			if emoji := get[core.CustomEmoji](t, db, store.Eq("name", "party")); emoji.FileID == "" {
				t.Error("the custom emoji has no picture")
			}
		})

		t.Run("agents come suspended with no program, and helpers removed", func(t *testing.T) {
			artist := get[core.Member](t, db, store.Eq("handle", "artist"))
			if artist.SuspendedAt == 0 || artist.Program != "" || artist.RemovedAt != 0 {
				t.Errorf("the agent: suspended %d, program %q, removed %d", artist.SuspendedAt, artist.Program, artist.RemovedAt)
			}
			var listed struct{ Members []core.Member }
			if err := json.Unmarshal([]byte(ada.call("GET", "/api/v1/w/games/list/members", nil, http.StatusOK)), &listed); err != nil {
				t.Fatal(err)
			}
			if i := slices.IndexFunc(listed.Members, func(m core.Member) bool { return m.Handle == "artist" }); i < 0 || listed.Members[i].SuspendedAt == 0 || listed.Members[i].Program != "" {
				t.Errorf("the members listed: %+v", listed.Members)
			}
			if helper := get[core.Member](t, db, store.Eq("handle", "artist-helper")); helper.RemovedAt == 0 {
				t.Error("the helper is not removed")
			}
			ada.change("games", "agent.update", M{"id": artist.UserID, "program": core.ProgramClaude})
			if given := get[core.Member](t, db, store.Eq("user_id", artist.UserID)); given.Program != core.ProgramClaude {
				t.Errorf("the agent's program is %q", given.Program)
			}
			if !strings.Contains(strings.Join(report.Agents, " "), "@artist in games") || !strings.Contains(strings.Join(report.Helpers, " "), "@artist-helper in games") {
				t.Errorf("the report: agents %v, helpers %v", report.Agents, report.Helpers)
			}
		})

		t.Run("the feed goes on from the old sequence, and nothing is queued", func(t *testing.T) {
			was := get[core.Workspace](t, st, store.Eq("id", games.ID)).Seq
			ada.change("games", "message.create", M{"task": "SVA-1", "body": "Welcome back, @artist."})
			now := get[core.Workspace](t, st, store.Eq("id", games.ID))
			if now.Seq <= was {
				t.Fatalf("the sequence went from %d to %d", was, now.Seq)
			}
			out := ada.call("GET", "/api/v1/w/games/events?after="+itoa(was), nil, http.StatusOK)
			if !strings.Contains(out, "Welcome back") {
				t.Errorf("the feed after %d does not carry the new comment: %s", was, out)
			}
			for _, table := range []string{"runs", "conversations"} {
				if n, _ := st.Count(ctx, table); n != 0 {
					t.Errorf("%d %s", n, table)
				}
			}
			if n, _ := st.Count(ctx, "notifications", store.NotNull("asked_by")); n != 0 {
				t.Errorf("%d items wait for an agent to work", n)
			}
		})

		t.Run("sealed values open and two steps are asked", func(t *testing.T) {
			sec := get[core.Secret](t, db, store.Eq("name", "DEPLOY_TOKEN"))
			if plain, err := sealer.Open(sec.Value); err != nil || plain != "s3cr3t" {
				t.Errorf("the vault secret opens as %q, %v", plain, err)
			}
			if hook := get[core.Webhook](t, db, store.Eq("name", "Chat")); !hook.Active || hook.Secret == "" {
				t.Errorf("the webhook: active %v, secret %q", hook.Active, hook.Secret)
			}
			if _, said := signIn(t, base, "bea@example.com", "bea long password"); !strings.Contains(said, "second_step") {
				t.Errorf("Bea signs in without her second step: %s", said)
			}
			if n, _ := st.Count(ctx, "recovery_codes"); n != 10 {
				t.Errorf("%d recovery codes", n)
			}
		})

		t.Run("search is rebuilt", func(t *testing.T) {
			ada := get[core.User](t, st, store.Eq("email", "ada@example.com"))
			if hits, err := db.Search(ctx, store.SearchQuery{Text: "explosion", Viewer: ada.ID}); err != nil || len(hits) == 0 {
				t.Errorf("searching: %d hits, %v", len(hits), err)
			}
		})
	})
}

func itoa(n int64) string { raw, _ := json.Marshal(n); return string(raw) }

// TestWithAnotherSecretTheSealedValuesAreLeftOutAndListed: an install whose
// secret did not seal the archive gets everything but the sealed values,
// and the report names each: Bea signs in with her password alone, the
// vault secret is not there, the webhook comes turned off without its
// secret, the mail setting without its password.
func TestWithAnotherSecretTheSealedValuesAreLeftOutAndListed(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		archive, _ := oldArchive(t)
		sealer := otherSecret(t)
		files, _ := blob.NewDisk(t.TempDir())
		report := importInto(t, st, files, sealer, archive)
		if report.Sealed != 0 {
			t.Fatalf("it says %d sealed values came", report.Sealed)
		}
		left := strings.Join(report.LeftOut, "\n")
		for _, want := range []string{"two-step sign-in of Bea (bea@example.com)", "vault secret DEPLOY_TOKEN in games", `webhook "Chat" in games`, "password of the setting mail"} {
			if !strings.Contains(left, want) {
				t.Errorf("the report does not name %q:\n%s", want, left)
			}
		}
		games := get[core.Workspace](t, st, store.Eq("slug", "games"))
		db := st.In(games.ID)
		if n, _ := db.Count(ctx, "secrets"); n != 0 {
			t.Errorf("%d vault secrets came", n)
		}
		if hook := get[core.Webhook](t, db, store.Eq("name", "Chat")); hook.Active || hook.Secret != "" {
			t.Errorf("the webhook: active %v, secret %q", hook.Active, hook.Secret)
		}
		var mail core.Setting
		if err := st.Get(ctx, &mail, store.Eq("name", "mail")); err != nil || strings.Contains(string(mail.Value), "password") || !strings.Contains(string(mail.Value), "smtp.example.com") {
			t.Errorf("the mail setting: %s, %v", mail.Value, err)
		}
		if n, _ := st.Count(ctx, "recovery_codes"); n != 0 {
			t.Errorf("%d recovery codes came without their second step", n)
		}
		base := serve(t, st, files, sealer)
		if _, said := signIn(t, base, "bea@example.com", "bea long password"); strings.Contains(said, "second_step") {
			t.Errorf("Bea is asked a second step she no longer has: %s", said)
		}
	})
}

// TestOneWorkspaceComesWithItsPeople: with --workspace, only the workspaces
// named come, with their members and the people who run the install.
func TestOneWorkspaceComesWithItsPeople(t *testing.T) {
	ctx := context.Background()
	st := testdb.SQLite(t)
	archive, sealer := oldArchive(t)
	files, _ := blob.NewDisk(t.TempDir())
	report := importInto(t, st, files, sealer, archive, "games")
	var wss []core.Workspace
	if err := st.List(ctx, &wss, store.Q{}); err != nil || len(wss) != 1 || wss[0].Slug != "games" {
		t.Fatalf("workspaces: %+v, %v", wss, err)
	}
	for email, comes := range map[string]bool{"ada@example.com": true, "bea@example.com": true, "cy@example.com": false} {
		if n, _ := st.Count(ctx, "users", store.Eq("email", email)); (n == 1) != comes {
			t.Errorf("%s: %d rows, want them to come: %v", email, n, comes)
		}
	}
	if n, _ := st.Count(ctx, "tasks", store.Eq("key", "MUS-1")); n != 0 {
		t.Error("a task of music came")
	}
	if _, ok := report.Rows["music"]; ok {
		t.Errorf("the report counts music: %v", report.Rows)
	}

	t.Run("a workspace the backup does not have is refused", func(t *testing.T) {
		_, err := importold.Read(bytes.NewReader(archive), sealer, []string{"films"})
		if !errors.Is(err, importold.ErrNoWorkspace) || !strings.Contains(err.Error(), "games, music") {
			t.Fatalf("got %v", err)
		}
	})
}

// TestReadingWritesNothing: what --dry-run does, reading and reporting,
// leaves the install empty, and says what Write would bring.
func TestReadingWritesNothing(t *testing.T) {
	ctx := context.Background()
	st := testdb.SQLite(t)
	archive, sealer := oldArchive(t)
	im, err := importold.Read(bytes.NewReader(archive), sealer, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := backup.Empty(ctx, st); err != nil {
		t.Fatalf("reading wrote: %v", err)
	}
	read := im.Report()
	if read.Rows["games"]["tasks"] == 0 || read.Password != 5 {
		t.Errorf("the report: %+v", read)
	}
	files, _ := blob.NewDisk(t.TempDir())
	if _, err := im.Write(ctx, st, files); err != nil {
		t.Fatal(err)
	}
	written := im.Report()
	if read.String() != written.String() {
		t.Errorf("the report before writing:\n%s\nafter:\n%s", read, written)
	}
	for table, n := range written.Rows["games"] {
		if got, _ := st.In(get[core.Workspace](t, st, store.Eq("slug", "games")).ID).Count(ctx, table); got != n {
			t.Errorf("%s: the report says %d, the database holds %d", table, n, got)
		}
	}
}

// TestWhatIsNotAnOldBackupIsRefused: a backup of this version, a damaged
// file, and an install that is not empty are each refused with what to do
// instead, and nothing is written.
func TestWhatIsNotAnOldBackupIsRefused(t *testing.T) {
	ctx := context.Background()
	archive, sealer := oldArchive(t)

	t.Run("a backup of this version", func(t *testing.T) {
		src := testdb.SQLite(t)
		files, _ := blob.NewDisk(t.TempDir())
		importInto(t, src, files, sealer, archive)
		var ours bytes.Buffer
		if _, err := backup.Write(ctx, src, files, sealer, "1.0.0", &ours); err != nil {
			t.Fatal(err)
		}
		_, err := importold.Read(bytes.NewReader(ours.Bytes()), sealer, nil)
		if !errors.Is(err, importold.ErrNotOld) || !strings.Contains(err.Error(), "use quadit restore") {
			t.Fatalf("got %v", err)
		}
	})
	// What the archive says made it: its schema version decides, not the
	// version's name.
	made := func(t *testing.T, schema int, version string) []byte {
		ms, m := unpack(t, archive)
		for i, mb := range ms {
			if mb.name == "schema.json" {
				var v M
				if err := json.Unmarshal(mb.body, &v); err != nil {
					t.Fatal(err)
				}
				v["schema"], v["version"] = schema, version
				ms[i].body, _ = json.Marshal(v)
			}
		}
		return pack(t, ms, m)
	}
	t.Run("a backup of an older version", func(t *testing.T) {
		_, err := importold.Read(bytes.NewReader(made(t, 37, "0.12.0")), sealer, nil)
		if !errors.Is(err, importold.ErrNotOld) || !strings.Contains(err.Error(), "Restore it into Quadit 0.12.1, make a backup there and import that") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("a backup of schema 38 whatever its version says", func(t *testing.T) {
		if _, err := importold.Read(bytes.NewReader(made(t, 38, "0.12.1-custom")), sealer, nil); err != nil {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("a damaged file", func(t *testing.T) {
		bad := append([]byte(nil), archive...)
		bad[len(bad)/2] ^= 0xff
		_, err := importold.Read(bytes.NewReader(bad), sealer, nil)
		if !errors.Is(err, backup.ErrDamaged) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("an install that is not empty", func(t *testing.T) {
		st := testdb.SQLite(t)
		files, _ := blob.NewDisk(t.TempDir())
		importInto(t, st, files, sealer, archive)
		im, err := importold.Read(bytes.NewReader(archive), sealer, nil)
		if err != nil {
			t.Fatal(err)
		}
		other, _ := blob.NewDisk(t.TempDir())
		if _, err := im.Write(ctx, st, other); !errors.Is(err, backup.ErrNotEmpty) {
			t.Fatalf("got %v", err)
		}
	})
}

// TestASettingTurnedOffComesTurnedOff: password and passkey sign-in turned
// off, and workspaces only admins make, come as they were on either
// database: false is a value, not the absence of one.
func TestASettingTurnedOffComesTurnedOff(t *testing.T) {
	off := map[string]string{"auth.password": "false", "auth.passkeys": "false", "workspaces.anyone_can_create": "false"}
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		archive, sealer := oldArchive(t)
		// The fixture turned passkeys off; the others are turned off here.
		if v := rowOf(t, archive, "settings", "name", "auth.passkeys")["value"]; v != false {
			t.Fatalf("auth.passkeys in the fixture: %v", v)
		}
		archive = edited(t, archive, map[string]func([]M) []M{"settings": func(rows []M) []M {
			for name, value := range off {
				if name == "auth.passkeys" {
					continue
				}
				var v any
				json.Unmarshal([]byte(value), &v)
				rows = append(rows, M{"name": name, "value": v, "updated_at": float64(1)})
			}
			return rows
		}})
		files, _ := blob.NewDisk(t.TempDir())
		importInto(t, st, files, sealer, archive)
		for name, value := range off {
			var s core.Setting
			if err := st.Get(ctx, &s, store.Eq("name", name)); err != nil || string(s.Value) != value {
				t.Errorf("%s: %q, %v; want %s", name, s.Value, err, value)
			}
		}
	})
}

// TestTheTablesCarriedAsTheyAreAreEqualAfterward: every row of a table
// whose rows come as they are reads back from either database as the
// archive holds it, JSON values of every kind included.
func TestTheTablesCarriedAsTheyAreAreEqualAfterward(t *testing.T) {
	testdb.Each(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		archive, sealer := oldArchive(t)
		files, _ := blob.NewDisk(t.TempDir())
		importInto(t, st, files, sealer, archive)
		canonical := func(row M) string {
			raw, _ := json.Marshal(row)
			var v any
			json.Unmarshal(raw, &v)
			raw, _ = json.Marshal(v)
			return string(raw)
		}
		ms, _ := unpack(t, archive)
		for _, table := range importold.AsTheyAre() {
			var want []string
			for _, mb := range ms {
				if mb.name == "db/"+table+".jsonl" {
					for _, row := range rowsIn(t, mb) {
						want = append(want, canonical(row))
					}
				}
			}
			var got []string
			err := st.Snapshot(ctx, func(s store.Snapshot) error {
				return s.Dump(ctx, table, func(row map[string]any) error { got = append(got, canonical(row)); return nil })
			})
			if err != nil {
				t.Fatal(err)
			}
			slices.Sort(want)
			slices.Sort(got)
			if !slices.Equal(want, got) {
				t.Errorf("%s:\narchive  %v\ndatabase %v", table, want, got)
			}
		}
	})
}

// TestAMalformedArchiveIsRefused: a member held twice, a second manifest,
// a first member that comes later, a table of 0.12.1 missing, or a row
// that is not an object is refused as damaged before anything is read into
// the install.
func TestAMalformedArchiveIsRefused(t *testing.T) {
	archive, sealer := oldArchive(t)
	ms, m := unpack(t, archive)
	without := func(name string) []member {
		var out []member
		for _, mb := range ms {
			if mb.name != name {
				out = append(out, mb)
			}
		}
		return out
	}
	manifest, _ := json.Marshal(m)
	withNull := slices.Clone(ms)
	for i, mb := range withNull {
		if mb.name == "db/files.jsonl" {
			withNull[i] = member{mb.name, append(slices.Clone(mb.body), "null\n"...)}
		}
	}
	for name, bad := range map[string][]byte{
		"a member twice":              pack(t, append(slices.Clone(ms), ms[5]), m),
		"two manifests":               pack(t, append(slices.Clone(ms), member{"manifest.json", manifest}), m),
		"schema.json not first":       pack(t, append(without("schema.json"), ms[0]), m),
		"a table of 0.12.1 missing":   pack(t, without("db/rules.jsonl"), m),
		"a row that is not an object": pack(t, withNull, m),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := importold.Read(bytes.NewReader(bad), sealer, nil)
			if !errors.Is(err, backup.ErrDamaged) {
				t.Fatalf("got %v", err)
			}
			t.Log(err)
		})
	}
}

// TestWhatTheServerQueuedOnItsOwnGivesWay: jobs a server queued in the
// install while it was still empty are not left to act on what comes.
func TestWhatTheServerQueuedOnItsOwnGivesWay(t *testing.T) {
	ctx := context.Background()
	st := testdb.SQLite(t)
	if err := st.Insert(ctx, core.Job{ID: id.New(), Kind: "trash.purge", RunAt: 1, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	archive, sealer := oldArchive(t)
	files, _ := blob.NewDisk(t.TempDir())
	importInto(t, st, files, sealer, archive)
	if n, _ := st.Count(ctx, "jobs"); n != 0 {
		t.Errorf("%d jobs are left", n)
	}
}

// faultyFiles is file storage whose write of one key fails.
type faultyFiles struct {
	blob.Store
	failOn string
}

func (f faultyFiles) Put(ctx context.Context, key string, r io.Reader, contentType string) error {
	if key == f.failOn {
		return errors.New("the disk is full")
	}
	return f.Store.Put(ctx, key, r, contentType)
}

// keepFails is a store whose transaction, once everything is loaded,
// answers that keeping it failed: kept says whether it was kept all the
// same, and unreadable makes counting rows fail afterward.
type keepFails struct {
	store.Store
	kept, unreadable bool
	listFails        bool
}

var errKeep = errors.New("commit: the connection was lost")

func (k *keepFails) Restore(ctx context.Context, fn func(store.Loader) error) error {
	err := k.Store.Restore(ctx, func(l store.Loader) error {
		if err := fn(l); err != nil {
			return err
		}
		if !k.kept {
			return errKeep // rolled back, though fn went through
		}
		return nil
	})
	if err == nil {
		err = errKeep
	}
	return err
}

func (k *keepFails) Count(ctx context.Context, table string, where ...store.Cond) (int, error) {
	if k.unreadable {
		return 0, errors.New("the database is not there")
	}
	return k.Store.Count(ctx, table, where...)
}

func (k *keepFails) List(ctx context.Context, dst any, q store.Q) error {
	if k.listFails {
		return errors.New("the database went away")
	}
	return k.Store.List(ctx, dst, q)
}

// TestAFailedImportTakesOutOnlyWhatItWrote: file storage that already
// holds a file the import would write is refused before anything is
// written, and the file stays; a write that fails halfway leaves the
// install empty and takes out the files it wrote, not the one it failed
// to write; when keeping the transaction answers an error, the install
// itself says whether it was kept, and when it cannot, the files stay.
func TestAFailedImportTakesOutOnlyWhatItWrote(t *testing.T) {
	ctx := context.Background()
	archive, sealer := oldArchive(t)
	read := func(t *testing.T) *importold.Import {
		im, err := importold.Read(bytes.NewReader(archive), sealer, nil)
		if err != nil {
			t.Fatal(err)
		}
		return im
	}
	var keys []string
	ms, _ := unpack(t, archive)
	for _, mb := range ms {
		if key, ok := strings.CutPrefix(mb.name, "files/"); ok {
			keys = append(keys, key)
		}
	}
	if len(keys) < 2 {
		t.Fatalf("the fixture holds %d stored files", len(keys))
	}
	stored := func(t *testing.T, files blob.Store) []string {
		var there []string
		files.List(ctx, "", func(key string, _ int64) error { there = append(there, key); return nil })
		return there
	}

	t.Run("storage holding a file of the import", func(t *testing.T) {
		st := testdb.SQLite(t)
		files, _ := blob.NewDisk(t.TempDir())
		files.Put(ctx, keys[1], strings.NewReader("someone else's"), "")
		written, err := read(t).Write(ctx, st, files)
		if written != importold.NotWritten || !errors.Is(err, importold.ErrStorageNotEmpty) {
			t.Fatalf("%v, %v", written, err)
		}
		if there := stored(t, files); !slices.Equal(there, []string{keys[1]}) {
			t.Errorf("storage holds %v", there)
		}
		if err := backup.Empty(ctx, st); err != nil {
			t.Error(err)
		}
	})
	t.Run("a file that cannot be written", func(t *testing.T) {
		st := testdb.SQLite(t)
		disk, _ := blob.NewDisk(t.TempDir())
		written, err := read(t).Write(ctx, st, faultyFiles{disk, keys[1]})
		if written != importold.NotWritten || !strings.Contains(fmt.Sprint(err), "the disk is full") {
			t.Fatalf("%v, %v", written, err)
		}
		if there := stored(t, disk); len(there) != 0 {
			t.Errorf("files left behind: %v", there)
		}
		if err := backup.Empty(ctx, st); err != nil {
			t.Error(err)
		}
	})
	t.Run("kept although keeping answered an error", func(t *testing.T) {
		st := &keepFails{Store: testdb.SQLite(t), kept: true}
		files, _ := blob.NewDisk(t.TempDir())
		written, err := read(t).Write(ctx, st, files)
		if written != importold.Imported || err != nil {
			t.Fatalf("%v, %v", written, err)
		}
		if there := stored(t, files); len(there) != len(keys) {
			t.Errorf("storage holds %v", there)
		}
	})
	t.Run("not kept, and keeping answered an error", func(t *testing.T) {
		st := &keepFails{Store: testdb.SQLite(t)}
		files, _ := blob.NewDisk(t.TempDir())
		written, err := read(t).Write(ctx, st, files)
		if written != importold.NotWritten || !errors.Is(err, errKeep) {
			t.Fatalf("%v, %v", written, err)
		}
		if there := stored(t, files); len(there) != 0 {
			t.Errorf("files left behind: %v", there)
		}
	})
	t.Run("whether it was kept cannot be read", func(t *testing.T) {
		st := &keepFails{Store: testdb.SQLite(t), kept: true}
		files, _ := blob.NewDisk(t.TempDir())
		// Counting fails only once the transaction is over.
		written, err := read(t).Write(ctx, &unreadableAfter{st}, files)
		if written != importold.Unsure || !strings.Contains(fmt.Sprint(err), "look at the install before running it again") {
			t.Fatalf("%v, %v", written, err)
		}
		if there := stored(t, files); len(there) != len(keys) {
			t.Errorf("the files were taken out: %v", there)
		}
	})
	t.Run("search not rebuilt", func(t *testing.T) {
		st := &keepFails{Store: testdb.SQLite(t), kept: true, listFails: true}
		files, _ := blob.NewDisk(t.TempDir())
		written, err := read(t).Write(ctx, st, files)
		if written != importold.Imported || !strings.Contains(fmt.Sprint(err), "rebuilding search failed") {
			t.Fatalf("%v, %v", written, err)
		}
	})
}

// unreadableAfter is keepFails whose rows cannot be counted once its
// transaction is over.
type unreadableAfter struct{ *keepFails }

func (u *unreadableAfter) Restore(ctx context.Context, fn func(store.Loader) error) error {
	err := u.keepFails.Restore(ctx, fn)
	u.unreadable = true
	return err
}

// TestAWorkspaceInTheTrashWhoseSlugWasTakenComesToo: a workspace deleted
// and its slug used again by a new one (Arcade, in the fixture): both
// come, chosen by id, and the report names the one in the trash;
// --workspace names the one in use.
func TestAWorkspaceInTheTrashWhoseSlugWasTakenComesToo(t *testing.T) {
	ctx := context.Background()
	archive, sealer := oldArchive(t)
	var live, trashed M
	for _, mb := range func() []member { ms, _ := unpack(t, archive); return ms }() {
		if mb.name != "db/workspaces.jsonl" {
			continue
		}
		for _, row := range rowsIn(t, mb) {
			switch {
			case row["slug"] == "arcade" && row["deleted_at"] == nil:
				live = row
			case row["slug"] == "arcade":
				trashed = row
			}
		}
	}
	if live == nil || trashed == nil {
		t.Fatal("the fixture has no Arcade in the trash and in use")
	}
	files, _ := blob.NewDisk(t.TempDir())
	st := testdb.SQLite(t)
	report := importInto(t, st, files, sealer, archive)
	if n, _ := st.Count(ctx, "workspaces", store.Eq("slug", "arcade")); n != 2 {
		t.Fatalf("%d workspaces named arcade", n)
	}
	var got core.Workspace
	if err := st.Get(ctx, &got, store.Eq("id", trashed["id"])); err != nil || got.DeletedAt == 0 {
		t.Fatalf("the one in the trash: %+v, %v", got, err)
	}
	if !slices.Equal(report.SlugTaken, []string{"arcade (in the trash)"}) || report.Rows["arcade (in the trash)"]["projects"] != 1 {
		t.Errorf("the report: %v, %v", report.SlugTaken, report.Rows)
	}
	if !strings.Contains(report.String(), "come too, still in the trash: arcade (in the trash)") {
		t.Errorf("the report does not name it:\n%s", report)
	}

	one := testdb.SQLite(t)
	other, _ := blob.NewDisk(t.TempDir())
	importInto(t, one, other, sealer, archive, "arcade")
	var wss []core.Workspace
	if err := one.List(ctx, &wss, store.Q{}); err != nil || len(wss) != 1 || wss[0].ID != live["id"] {
		t.Fatalf("--workspace arcade brought %+v, %v", wss, err)
	}
}

// TestEveryoneComesWhenAllWorkspacesDo: a person in no workspace comes,
// with their password, when the whole backup is imported; with
// --workspace, only the people of the workspaces named and the install's
// admins come.
func TestEveryoneComesWhenAllWorkspacesDo(t *testing.T) {
	ctx := context.Background()
	archive, sealer := oldArchive(t)
	eve := rowOf(t, archive, "users", "email", "eve@example.com")["id"]
	if n := len(rowsWhere(t, archive, "members", "user_id", eve)); n != 0 {
		t.Fatalf("Eve is a member of %d workspaces in the fixture", n)
	}
	st := testdb.SQLite(t)
	files, _ := blob.NewDisk(t.TempDir())
	importInto(t, st, files, sealer, archive)
	if eve := get[core.User](t, st, store.Eq("id", eve)); eve.PasswordHash == "" || eve.DisabledAt != 0 {
		t.Errorf("Eve came without her password or turned off: %+v", eve)
	}

	one := testdb.SQLite(t)
	other, _ := blob.NewDisk(t.TempDir())
	importInto(t, one, other, sealer, archive, "games")
	if n, _ := one.Count(ctx, "users", store.Eq("id", eve)); n != 0 {
		t.Error("with --workspace games, a person in no workspace came")
	}
}

// TestSomeoneNoLongerAMemberComesUnableToSignIn: with --workspace, a
// person whose membership of the workspace named was ended comes for what
// they did there, with no password, passkey, connected account or second
// step, and turned off; the report names them.
func TestSomeoneNoLongerAMemberComesUnableToSignIn(t *testing.T) {
	ctx := context.Background()
	archive, sealer := oldArchive(t)
	games := rowOf(t, archive, "workspaces", "slug", "games")
	// Dee was removed from Games in the fixture; she is given here what
	// the old API cannot make offline: a connected account and a passkey.
	dee := rowOf(t, archive, "users", "email", "dee@example.com")
	if m := rowOf(t, archive, "members", "user_id", dee["id"].(string)); m["removed_at"] == nil {
		t.Fatalf("Dee is still a member in the fixture: %v", m)
	}
	archive = edited(t, archive, map[string]func([]M) []M{
		"identities": func(rows []M) []M {
			return append(rows, M{"id": id.New(), "user_id": dee["id"], "provider": "github", "subject": "42", "created_at": games["created_at"]})
		},
		"passkeys": func(rows []M) []M {
			return append(rows, M{"id": id.New(), "user_id": dee["id"], "name": "laptop", "credential_id": "k1", "credential": M{"id": "k1"}, "created_at": games["created_at"]})
		},
	})
	st := testdb.SQLite(t)
	files, _ := blob.NewDisk(t.TempDir())
	report := importInto(t, st, files, sealer, archive, "games")
	got := get[core.User](t, st, store.Eq("id", dee["id"]))
	if got.PasswordHash != "" || got.TOTPSecret != "" || got.DisabledAt == 0 {
		t.Errorf("Dee can sign in: %+v", got)
	}
	for _, table := range []string{"identities", "passkeys", "recovery_codes"} {
		if n, _ := st.Count(ctx, table, store.Eq("user_id", dee["id"])); n != 0 {
			t.Errorf("%d %s of Dee came", n, table)
		}
	}
	if m := get[core.Member](t, st.In(games["id"].(string)), store.Eq("user_id", dee["id"])); m.RemovedAt == 0 {
		t.Error("Dee's membership is no longer ended")
	}
	if !slices.Equal(report.HistoryOnly, []string{"Dee (dee@example.com)"}) || !strings.Contains(report.String(), "unable to sign in") {
		t.Errorf("the report: %v\n%s", report.HistoryOnly, report)
	}
	if report.Password != 2 {
		t.Errorf("%d have a password", report.Password)
	}

	// The whole backup brings her as she was, a person in no workspace.
	whole := testdb.SQLite(t)
	other, _ := blob.NewDisk(t.TempDir())
	importInto(t, whole, other, sealer, archive)
	if got := get[core.User](t, whole, store.Eq("id", dee["id"])); got.PasswordHash == "" || got.DisabledAt != 0 {
		t.Errorf("with everything, Dee: %+v", got)
	}
}

// TestAHelpersOpenWorkIsLeftAsARemovalLeavesIt: a helper comes removed;
// an open task assigned to it comes assigned to no one, a task waiting on
// it waits on no one, and a question asked of it comes closed; the report
// names each.
func TestAHelpersOpenWorkIsLeftAsARemovalLeavesIt(t *testing.T) {
	archive, sealer := oldArchive(t)
	helper := rowOf(t, archive, "members", "handle", "artist-helper")["user_id"]
	gs3 := rowOf(t, archive, "tasks", "key", "GS-3")
	question := id.New()
	archive = edited(t, archive, map[string]func([]M) []M{
		"tasks": func(rows []M) []M {
			for _, row := range rows {
				switch row["key"] {
				case "GS-1":
					row["assignee_id"] = helper
				case "GS-2":
					row["waiting_on_id"], row["waiting_on_note"] = helper, "reply"
				}
			}
			return rows
		},
		"decisions": func(rows []M) []M {
			return append(rows, M{"id": question, "workspace_id": gs3["workspace_id"], "task_id": gs3["id"], "kind": "choice", "state": "open",
				"question": "Which color?", "asked_id": helper, "created_by": gs3["created_by"], "created_at": gs3["created_at"], "rank": "a",
				"updated_at": gs3["created_at"], "created_seq": float64(1), "updated_seq": float64(1)})
		},
	})
	st := testdb.SQLite(t)
	files, _ := blob.NewDisk(t.TempDir())
	report := importInto(t, st, files, sealer, archive)
	db := st.In(gs3["workspace_id"].(string))
	if gs1 := get[core.Task](t, db, store.Eq("key", "GS-1")); gs1.AssigneeID != "" {
		t.Errorf("GS-1 is still the helper's")
	}
	if gs2 := get[core.Task](t, db, store.Eq("key", "GS-2")); gs2.WaitingOnID != "" || gs2.WaitingOnNote != "" {
		t.Errorf("GS-2 still waits on the helper: %q", gs2.WaitingOnNote)
	}
	if d := get[core.Decision](t, db, store.Eq("id", question)); d.State != core.StateNotNeeded || !strings.Contains(d.OutcomeNote, "helper") {
		t.Errorf("the question asked of the helper: %s, %q", d.State, d.OutcomeNote)
	}
	if !slices.Equal(report.HelperTasks, []string{"GS-1 (assigned to @artist-helper)", "GS-2 (waiting on @artist-helper)", "SVA-6 (assigned to @artist-helper)"}) {
		t.Errorf("the report: %v", report.HelperTasks)
	}
	if !slices.ContainsFunc(report.Approvals, func(s string) bool {
		return strings.Contains(s, `"Which color?"`) && strings.Contains(s, "@artist-helper")
	}) {
		t.Errorf("the report: %v", report.Approvals)
	}
}

// TestAWaitOnAQuestionNoLongerOpenGoes: an approval whose question was
// edited after its task began to wait on it is closed, and the wait goes
// with it all the same; a wait on a question still open stays; the report
// names the waits that went.
func TestAWaitOnAQuestionNoLongerOpenGoes(t *testing.T) {
	archive, sealer := oldArchive(t)
	archive = edited(t, archive, map[string]func([]M) []M{"decisions": func(rows []M) []M {
		for _, row := range rows {
			if row["question"] == "Delete the old notes?" {
				row["question"] = "Delete the old notes, all of them?"
			}
		}
		return rows
	}})
	st := testdb.SQLite(t)
	files, _ := blob.NewDisk(t.TempDir())
	report := importInto(t, st, files, sealer, archive)
	ops1 := get[core.Task](t, st, store.Eq("key", "OPS-1"))
	if ops1.WaitingOnID != "" {
		t.Errorf("OPS-1 still waits: %q", ops1.WaitingOnNote)
	}
	if sva2 := get[core.Task](t, st, store.Eq("key", "SVA-2")); sva2.WaitingOnNote != "answer: Three phases or two?" {
		t.Errorf("SVA-2's wait on its open question went: %q", sva2.WaitingOnNote)
	}
	if !slices.Equal(report.WaitsCleared, []string{`OPS-1 (waited on @ada: "answer: Delete the old notes?")`}) {
		t.Errorf("the report: %v", report.WaitsCleared)
	}
}

// TestSplitOffTheInstallsRecordStaysBehind: with --workspace, the install's
// audit log does not come, and settings name no one who does not come
// (the app's local owner, who changed a setting last).
func TestSplitOffTheInstallsRecordStaysBehind(t *testing.T) {
	ctx := context.Background()
	archive, sealer := oldArchive(t)
	cy := rowOf(t, archive, "users", "email", "cy@example.com")["id"]
	archive = edited(t, archive, map[string]func([]M) []M{"settings": func(rows []M) []M {
		return append(rows, M{"name": "install.local_owner", "value": cy, "updated_at": float64(1), "updated_by": cy},
			M{"name": "install.name", "value": "Studio", "updated_at": float64(1), "updated_by": cy})
	}})
	st := testdb.SQLite(t)
	files, _ := blob.NewDisk(t.TempDir())
	report := importInto(t, st, files, sealer, archive, "games")
	if n, _ := st.Count(ctx, "audit_log"); n != 0 {
		t.Errorf("%d rows of the audit log came", n)
	}
	if report.NotCarried["audit_log"] == 0 || !strings.Contains(report.String(), "audit log stays behind") {
		t.Errorf("the report does not say the audit log stays behind:\n%s", report)
	}
	if n, _ := st.Count(ctx, "settings", store.Eq("name", "install.local_owner")); n != 0 {
		t.Error("the local owner, who does not come, is still named")
	}
	if name := get[core.Setting](t, st, store.Eq("name", "install.name")); name.UpdatedBy != "" || string(name.Value) != `"Studio"` {
		t.Errorf("install.name: %+v", name)
	}

	whole := testdb.SQLite(t)
	other, _ := blob.NewDisk(t.TempDir())
	importInto(t, whole, other, sealer, archive)
	if n, _ := whole.Count(ctx, "audit_log"); n == 0 {
		t.Error("the whole import left the audit log behind")
	}
}

// TestClaimsOnResourcesComeAsTheirHistory: a claim let go of comes as it
// was; one holding the resource at the backup comes let go of then.
func TestClaimsOnResourcesComeAsTheirHistory(t *testing.T) {
	archive, sealer := oldArchive(t)
	games := rowOf(t, archive, "workspaces", "slug", "games")["id"].(string)
	artist := rowOf(t, archive, "members", "handle", "artist")["user_id"].(string)
	bea := rowOf(t, archive, "users", "email", "bea@example.com")["id"].(string)
	done, held := rowOf(t, archive, "resource_claims", "user_id", artist), rowOf(t, archive, "resource_claims", "user_id", bea)
	if done["state"] != "released" || held["state"] != "holding" {
		t.Fatalf("the fixture's claims: %v, %v", done, held)
	}
	_, m := unpack(t, archive)
	st := testdb.SQLite(t)
	files, _ := blob.NewDisk(t.TempDir())
	report := importInto(t, st, files, sealer, archive)
	db := st.In(games)
	if c := get[core.ResourceClaim](t, db, store.Eq("id", done["id"])); c.State != core.ClaimReleased || c.Note != "deploy" || c.ReleasedAt != int64(done["released_at"].(float64)) {
		t.Errorf("the claim let go of: %+v", c)
	}
	if c := get[core.ResourceClaim](t, db, store.Eq("id", held["id"])); c.State != core.ClaimReleased || c.ReleasedAt != m.CreatedAt || c.LeaseUntil != 0 || c.Note != "smoke test" {
		t.Errorf("the claim held: %+v", c)
	}
	if report.ClaimsLetGo != 1 || report.Rows["games"]["resources"] != 1 {
		t.Errorf("the report: %d let go of, %d resources", report.ClaimsLetGo, report.Rows["games"]["resources"])
	}
}

// TestARowAheadOfItsWorkspacesSequenceIsRefused: a row numbered past its
// workspace's sequence, or with a sequence that is not a whole number, is
// refused as damaged: the next change would be numbered older than it.
func TestARowAheadOfItsWorkspacesSequenceIsRefused(t *testing.T) {
	archive, sealer := oldArchive(t)
	for name, value := range map[string]any{"ahead": float64(100000), "negative": float64(-1), "not whole": 2.5, "not a number": "7"} {
		t.Run(name, func(t *testing.T) {
			bad := edited(t, archive, map[string]func([]M) []M{"tasks": func(rows []M) []M {
				rows[0]["updated_seq"] = value
				return rows
			}})
			_, err := importold.Read(bytes.NewReader(bad), sealer, nil)
			if !errors.Is(err, backup.ErrDamaged) || !strings.Contains(err.Error(), "updated_seq") {
				t.Fatalf("got %v", err)
			}
		})
	}
}

// TestAChangeSentAgainIsAnsweredAsItWasThen: what answers a change sent
// again comes. A browser that sent a change just before the backup, and
// sends it again after the import, is told what it did then and nothing is
// done twice; with another install secret, which keyed what it remembers,
// it is refused as a change id already used, and still nothing is done
// twice.
func TestAChangeSentAgainIsAnsweredAsItWasThen(t *testing.T) {
	ctx := context.Background()
	archive, sealer := oldArchive(t)
	games := rowOf(t, archive, "workspaces", "slug", "games")
	ada := rowOf(t, archive, "users", "email", "ada@example.com")["id"].(string)
	change := engine.Change{ID: id.New(), Type: "project.create", Args: json.RawMessage(`{"key":"NEW","name":"Sent twice"}`)}

	// What the old install remembered of it, as its secret keyed it.
	scratch := testdb.SQLite(t)
	e := engine.New(scratch, sealer)
	ws, owner, err := e.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: "Ada", OwnerEmail: "a@example.com", WorkspaceSlug: "scratch", WorkspaceName: "Scratch"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(ctx, ws.ID, engine.Actor{UserID: owner.ID}, change); err != nil {
		t.Fatal(err)
	}
	var remembered core.AppliedChange
	if err := scratch.In(ws.ID).Get(ctx, &remembered, store.Eq("id", change.ID)); err != nil {
		t.Fatal(err)
	}
	seq := games["seq"]
	archive = edited(t, archive, map[string]func([]M) []M{"changes": func(rows []M) []M {
		return append(rows, M{"workspace_id": games["id"], "id": change.ID, "actor_id": ada, "type": change.Type, "args_hash": remembered.ArgsHash,
			"first_seq": seq, "last_seq": seq, "created_at": games["created_at"], "ref": "NEW"})
	}})

	for name, secret := range map[string]*auth.Sealer{"the same secret": sealer, "another secret": otherSecret(t)} {
		t.Run(name, func(t *testing.T) {
			st := testdb.SQLite(t)
			files, _ := blob.NewDisk(t.TempDir())
			importInto(t, st, files, secret, archive)
			res, err := engine.New(st, secret).Apply(ctx, games["id"].(string), engine.Actor{UserID: ada}, change)
			if secret == sealer && (err != nil || !res.Duplicate || res.Ref != "NEW") {
				t.Fatalf("sent again: %+v, %v", res, err)
			}
			if secret != sealer && (err == nil || !strings.Contains(err.Error(), "already used")) {
				t.Fatalf("sent again: %+v, %v", res, err)
			}
			if n, _ := st.In(games["id"].(string)).Count(ctx, "projects", store.Eq("key", "NEW")); n != 0 {
				t.Errorf("the change was done again: %d projects", n)
			}
		})
	}
}

// TestOnlyTheFilesOfFinishedUploadsAreWritten: a stored file that no ready
// file row names (an upload still arriving, or none at all) is not
// written; the report names it.
func TestOnlyTheFilesOfFinishedUploadsAreWritten(t *testing.T) {
	ctx := context.Background()
	archive, sealer := oldArchive(t)
	games := rowOf(t, archive, "workspaces", "slug", "games")["id"].(string)
	members, m := unpack(t, archive)
	stray := games + "/" + id.New()
	preview := games + "/" + id.New() + ".preview"
	members = append(members, member{"files/" + stray, []byte("not named")}, member{"files/" + preview, []byte("a preview")})
	for i, mb := range members {
		if mb.name == "db/files.jsonl" {
			rows := rowsIn(t, mb)
			rows[0]["preview_key"] = preview
			members[i] = tableMember(t, "files", rows)
		}
	}
	archive = pack(t, members, m)
	st := testdb.SQLite(t)
	files, _ := blob.NewDisk(t.TempDir())
	report := importInto(t, st, files, sealer, archive)
	if _, _, err := files.Open(ctx, stray); !errors.Is(err, blob.ErrNotFound) {
		t.Errorf("the stray file was written: %v", err)
	}
	if !slices.Equal(report.Strays, []string{stray}) || !strings.Contains(report.String(), stray) {
		t.Errorf("the report: %v", report.Strays)
	}
	if r, _, err := files.Open(ctx, preview); err != nil {
		t.Errorf("the preview of a ready file was not written: %v", err)
	} else {
		r.Close()
	}
}

// TestAMetricsTokenThatDoesNotOpenIsReplaced: a metrics token sealed with
// another secret does not leave /metrics open: a new one, sealed with this
// install's secret, takes its place, and the report says so.
func TestAMetricsTokenThatDoesNotOpenIsReplaced(t *testing.T) {
	ctx := context.Background()
	archive, old := oldArchive(t)
	token, err := old.Seal("old token")
	if err != nil {
		t.Fatal(err)
	}
	archive = edited(t, archive, map[string]func([]M) []M{"settings": func(rows []M) []M {
		return append(rows, M{"name": "metrics.token", "value": token, "updated_at": float64(1)})
	}})
	sealer := otherSecret(t)
	im, err := importold.Read(bytes.NewReader(archive), sealer, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := im.Report(); !r.MetricsTokenNew || slices.ContainsFunc(r.LeftOut, func(s string) bool { return strings.Contains(s, "metrics") }) ||
		!strings.Contains(r.String(), "a new one takes its place") {
		t.Errorf("the report: %v\n%s", r.MetricsTokenNew, r)
	}
	st := testdb.SQLite(t)
	files, _ := blob.NewDisk(t.TempDir())
	if written, err := im.Write(ctx, st, files); written != importold.Imported || err != nil {
		t.Fatal(written, err)
	}
	var tok string
	if err := settings.New(st, sealer, slog.New(slog.DiscardHandler), settings.Table{"metrics.token": {Shape: func() any { return new(string) }, Secret: true}}).Checked(ctx, "metrics.token", &tok); err != nil || len(tok) < 20 || tok == "old token" {
		t.Errorf("the token: %q, %v", tok, err)
	}

	// With the old install's secret, it comes as it was.
	same := testdb.SQLite(t)
	other, _ := blob.NewDisk(t.TempDir())
	if r := importInto(t, same, other, old, archive); r.MetricsTokenNew {
		t.Error("the token that opens was replaced")
	}
}

// TestWhereFilesAndBackupsWentIsSetAgain: the old install's file storage
// setting never comes: the files go into this install's own storage, and
// the report says a bucket is to be set up again. Where backups were
// copied comes only when all its keys open.
func TestWhereFilesAndBackupsWentIsSetAgain(t *testing.T) {
	ctx := context.Background()
	archive, old := oldArchive(t)
	key, _ := old.Seal("bucket key")
	archive = edited(t, archive, map[string]func([]M) []M{"settings": func(rows []M) []M {
		return append(rows,
			M{"name": "files", "value": M{"kind": "s3", "bucket": "old-files", "access_key": "AK", "secret_key": key}, "updated_at": float64(1)},
			M{"name": "backup", "value": M{"enabled": true, "hour": float64(3), "copy_to": M{"kind": "bucket", "bucket": M{"kind": "s3", "bucket": "old-backups", "access_key": "AK", "secret_key": key}}}, "updated_at": float64(1)})
	}})
	for name, sealer := range map[string]*auth.Sealer{"the old secret": old, "another secret": otherSecret(t)} {
		t.Run(name, func(t *testing.T) {
			st := testdb.SQLite(t)
			files, _ := blob.NewDisk(t.TempDir())
			report := importInto(t, st, files, sealer, archive)
			if n, _ := st.Count(ctx, "settings", store.Eq("name", "files")); n != 0 {
				t.Error("the file storage setting came")
			}
			if report.OldFileStorage != "s3 bucket old-files" || !strings.Contains(report.String(), "set a bucket up again") {
				t.Errorf("the report: %q", report.OldFileStorage)
			}
			n := 0
			if err := files.List(ctx, "", func(string, int64) error { n++; return nil }); err != nil || n != 2 {
				t.Errorf("%d files in this install's storage, %v", n, err)
			}
			b := get[core.Setting](t, st, store.Eq("name", "backup"))
			copied := strings.Contains(string(b.Value), "old-backups")
			if copied != (sealer == old) || !strings.Contains(string(b.Value), `"enabled":true`) {
				t.Errorf("the backup setting: %s", b.Value)
			}
			named := slices.ContainsFunc(report.LeftOut, func(s string) bool { return strings.Contains(s, "copies backups to (bucket old-backups)") })
			if named == copied {
				t.Errorf("left out: %v", report.LeftOut)
			}
		})
	}
}

// TestThePeopleAreCountedByWhatEachHas: the report counts what each person
// has to sign in with, and warns when no administrator who comes, and is
// not turned off, has a password or a passkey.
func TestThePeopleAreCountedByWhatEachHas(t *testing.T) {
	archive, sealer := oldArchive(t)
	im, err := importold.Read(bytes.NewReader(archive), sealer, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := im.Report()
	if r.Password != 5 || r.Passkey != 0 || r.Neither != 0 || r.TwoStep != 1 || r.TurnedOff != 0 || r.NoAdminSignsIn {
		t.Errorf("the counts: %+v", r)
	}
	if !strings.Contains(r.String(), "two-step sign-in 1") || strings.Contains(r.String(), "Warning: no administrator") {
		t.Errorf("the report:\n%s", r)
	}

	ada := rowOf(t, archive, "users", "email", "ada@example.com")
	shut := edited(t, archive, map[string]func([]M) []M{"users": func(rows []M) []M {
		for _, row := range rows {
			if row["id"] == ada["id"] {
				row["disabled_at"] = ada["created_at"]
			}
		}
		return rows
	}})
	if im, err = importold.Read(bytes.NewReader(shut), sealer, nil); err != nil {
		t.Fatal(err)
	}
	if r := im.Report(); !r.NoAdminSignsIn || r.TurnedOff != 1 || !strings.Contains(r.String(), "quadit admin reset-password EMAIL") {
		t.Errorf("Ada turned off, the report:\n%s", r)
	}
	st := testdb.SQLite(t)
	files, _ := blob.NewDisk(t.TempDir())
	if written, err := im.Write(context.Background(), st, files); written != importold.Imported || err != nil {
		t.Fatal(written, err)
	}
	if got := get[core.User](t, st, store.Eq("id", ada["id"])); got.DisabledAt == 0 {
		t.Error("Ada, turned off, came turned on")
	}
}

// TestTheReportAccountsForWhatChanged: the report names the people who do
// not come, counts the recovery codes and vault secrets left out and the
// sessions only of those who come, and names the leases let go of and
// counts the uploads set back to their start.
func TestTheReportAccountsForWhatChanged(t *testing.T) {
	archive, _ := oldArchive(t)
	ada := rowOf(t, archive, "users", "email", "ada@example.com")["id"]
	archive = edited(t, archive, map[string]func([]M) []M{
		"tasks": func(rows []M) []M {
			for _, row := range rows {
				if row["key"] == "GS-1" {
					row["lease_holder_id"], row["lease_until"] = ada, float64(9e12)
				}
			}
			return rows
		},
		"files": func(rows []M) []M {
			rows[0]["state"], rows[0]["received"] = "uploading", float64(10)
			return rows
		},
	})
	im, err := importold.Read(bytes.NewReader(archive), otherSecret(t), []string{"games"})
	if err != nil {
		t.Fatal(err)
	}
	r := im.Report()
	if !slices.Equal(r.PeopleLeft, []string{"Cy (cy@example.com)", "Eve (eve@example.com)"}) || r.NotCarried["users"] != 2 {
		t.Errorf("people left: %v, %d", r.PeopleLeft, r.NotCarried["users"])
	}
	if r.NotCarried["recovery_codes"] != 10 || r.NotCarried["secrets"] != 1 || r.NotCarried["sessions"] != 4 {
		t.Errorf("not carried: %v", r.NotCarried)
	}
	if !slices.Equal(r.LeasesLetGo, []string{"GS-1", "SVA-1"}) || r.UploadsRestart != 1 {
		t.Errorf("leases %v, uploads %d", r.LeasesLetGo, r.UploadsRestart)
	}
	for _, want := range []string{"do not come: Cy (cy@example.com), Eve (eve@example.com)", "lease come let go of: GS-1, SVA-1", "set back to their start: 1", "recovery_codes 10"} {
		if !strings.Contains(r.String(), want) {
			t.Errorf("the report does not say %q:\n%s", want, r)
		}
	}
}

// TestEachTableTheFixtureHoldsComes: the fixture holds a row of each table
// the old API made for it, and each comes: a milestone, a cycle, a page's
// version, a saved view, a task's link, a reference, a template, a
// preference, a rule, a resource and its claims, and the old key of a
// moved task, which still finds it.
func TestEachTableTheFixtureHoldsComes(t *testing.T) {
	ctx := context.Background()
	archive, sealer := oldArchive(t)
	games := rowOf(t, archive, "workspaces", "slug", "games")["id"].(string)
	st := testdb.SQLite(t)
	files, _ := blob.NewDisk(t.TempDir())
	importInto(t, st, files, sealer, archive)
	for _, table := range []string{"milestones", "cycles", "doc_versions", "views", "task_links", "refs", "templates", "preferences", "rules",
		"resources", "resource_claims", "task_keys"} {
		held := len(rowsWhere(t, archive, table, "workspace_id", games))
		if n, _ := st.In(games).Count(ctx, table); held == 0 || n != held {
			t.Errorf("%s: the fixture holds %d, %d came", table, held, n)
		}
	}
	base := serve(t, st, files, sealer)
	ada, _ := signIn(t, base, "ada@example.com", "ada long password")
	if out := ada.call("GET", "/api/v1/w/games/tasks/OPS-4", nil, http.StatusOK); !strings.Contains(out, `"title":"Laser sound"`) || !strings.Contains(out, `"key":"SVA-`) {
		t.Errorf("the moved task's old key: %s", out)
	}
}

// TestWhatTheOldAPICouldNotMakeOfflineComes: a page synced from a
// repository, an integration, a passkey and a connected account, which
// the fixture cannot make without the services they stand for, are given
// to it here, and come as they were with the old install's secret.
func TestWhatTheOldAPICouldNotMakeOfflineComes(t *testing.T) {
	ctx := context.Background()
	archive, sealer := oldArchive(t)
	games := rowOf(t, archive, "workspaces", "slug", "games")
	ada := rowOf(t, archive, "users", "email", "ada@example.com")["id"]
	page := rowOf(t, archive, "docs", "title", "Boss design")["id"]
	token, _ := sealer.Seal("ghp_token")
	hook, _ := sealer.Seal("hook secret")
	at, seq := games["created_at"], games["seq"]
	source, integration := id.New(), id.New()
	archive = edited(t, archive, map[string]func([]M) []M{
		"doc_sources": func(rows []M) []M {
			return append(rows, M{"id": source, "workspace_id": games["id"], "root_doc_id": page, "repo": "https://github.com/example/design", "branch": "main",
				"authority": "repo", "write_mode": "pr", "created_by": ada, "set_by": ada, "created_at": at, "updated_seq": seq})
		},
		"integrations": func(rows []M) []M {
			return append(rows, M{"id": integration, "workspace_id": games["id"], "kind": "github", "name": "repo", "config": M{"repo": "example/game"},
				"secret": token, "hook_secret": hook, "active": true, "created_by": ada, "created_at": at, "updated_seq": seq})
		},
		"passkeys": func(rows []M) []M {
			return append(rows, M{"id": id.New(), "user_id": ada, "name": "laptop", "credential_id": "k1", "credential": M{"id": "k1"}, "created_at": at})
		},
		"identities": func(rows []M) []M {
			return append(rows, M{"id": id.New(), "user_id": ada, "provider": "github", "subject": "42", "email": "ada@example.com", "created_at": at})
		},
	})
	st := testdb.SQLite(t)
	files, _ := blob.NewDisk(t.TempDir())
	report := importInto(t, st, files, sealer, archive)
	db := st.In(games["id"].(string))
	if s := get[core.DocSource](t, db, store.Eq("id", source)); s.Repo != "https://github.com/example/design" || s.RootDocID != page {
		t.Errorf("the page's source: %+v", s)
	}
	in := get[core.Integration](t, db, store.Eq("id", integration))
	if got, err := sealer.Open(in.Secret); err != nil || got != "ghp_token" || !in.Active {
		t.Errorf("the integration: %+v, %q, %v", in, got, err)
	}
	for _, table := range []string{"passkeys", "identities"} {
		if n, _ := st.Count(ctx, table, store.Eq("user_id", ada)); n != 1 {
			t.Errorf("%d %s of Ada came", n, table)
		}
	}
	if report.Passkey != 1 || report.Connected != 1 || len(report.LeftOut) != 0 {
		t.Errorf("the report: passkeys %d, connected %d, left out %v", report.Passkey, report.Connected, report.LeftOut)
	}
}

// TestAReplyAheadOfItsParentComes: the old archive gives its comments in
// batches as they lie; a reply may be in a batch before its parent's. The
// key of a reply to its parent is checked at the commit, so it comes.
func TestAReplyAheadOfItsParentComes(t *testing.T) {
	archive, sealer := oldArchive(t)
	const reply = "01a280c1-7f1f-7606-af90-57e7e197bea9"
	archive = edited(t, archive, map[string]func([]M) []M{"comments": func(rows []M) []M {
		var first M
		var rest []M
		for _, row := range rows {
			if row["id"] == reply {
				first = row
			} else {
				rest = append(rest, row)
			}
		}
		if first == nil || first["parent_id"] == nil {
			t.Fatal("the old archive has no reply")
		}
		// More comments between than one batch holds.
		out := []M{first}
		for range 600 {
			filler := maps.Clone(rest[0])
			filler["id"] = id.New()
			out = append(out, filler)
		}
		return append(out, rest...)
	}})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		files, _ := blob.NewDisk(t.TempDir())
		importInto(t, st, files, sealer, archive)
		if got := get[core.Message](t, st, store.Eq("id", reply)); got.ParentID == "" {
			t.Errorf("the reply came without its parent: %+v", got)
		}
	})
}

// TestAnOldReplyComesOnItsRootsWords: an old reply that kept another block
// than its root's (the root's words moved since), or words of its own, or
// that answered a reply, comes answering its root, on the root's block,
// with no words of its own, as a reply made now is; even when it lies in
// the archive before its root.
func TestAnOldReplyComesOnItsRootsWords(t *testing.T) {
	archive, sealer := oldArchive(t)
	const root = "01a280c1-7fc3-72a7-974b-e4c6a18eaafc" // on "three phases" of a page
	was := rowOf(t, archive, "comments", "id", root)
	// Another block than the root's, as a reply kept when its root's words
	// moved.
	var elsewhere string
	for _, b := range rowsWhere(t, archive, "doc_blocks", "deleted_at", nil) {
		if b["id"] != was["subject_id"] && b["doc_id"] != nil {
			elsewhere = b["id"].(string)
			break
		}
	}
	if elsewhere == "" {
		t.Fatal("the archive has one block")
	}
	reply, deeper := id.New(), id.New()
	archive = edited(t, archive, map[string]func([]M) []M{"comments": func(rows []M) []M {
		r := maps.Clone(was)
		r["id"], r["parent_id"], r["subject_id"], r["quote"], r["body"] = reply, root, elsewhere, "it runs", "Two, then."
		d := maps.Clone(r)
		d["id"], d["parent_id"], d["body"] = deeper, reply, "Agreed."
		return append([]M{d, r}, rows...)
	}})
	testdb.Each(t, func(t *testing.T, st store.Store) {
		files, _ := blob.NewDisk(t.TempDir())
		importInto(t, st, files, sealer, archive)
		head := get[core.Message](t, st, store.Eq("id", root))
		for _, msg := range []string{reply, deeper} {
			if cm := get[core.Message](t, st, store.Eq("id", msg)); cm.ParentID != root || cm.BlockID != head.BlockID || cm.Quote != "" || cm.BlockID == "" {
				t.Errorf("reply %s came as %+v; its root is on %s", msg, cm, head.BlockID)
			}
		}
	})
}
