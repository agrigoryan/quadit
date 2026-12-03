package server_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/testdb"
)

// TestAPasskeyCountsOnlyWhenItsDeviceCheckedWhoHoldsIt: a passkey is added,
// and signs in, only with a device that says it checked who holds it,
// whatever the ceremony was begun with: one begun before every ceremony
// asked for the check (its stored state says "preferred") is held to it
// when it is finished.
func TestAPasskeyCountsOnlyWhenItsDeviceCheckedWhoHoldsIt(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		dev := newPasskeyDevice(t)
		// begunBefore makes a ceremony's stored state what it was before every
		// ceremony asked for the check.
		begunBefore := func(t *testing.T, state string) {
			t.Helper()
			var spent core.OneTimeToken
			if err := st.Get(t.Context(), &spent, store.Eq("token_hash", auth.Hash(state))); err != nil {
				t.Fatal(err)
			}
			session := M{}
			if err := json.Unmarshal(spent.Data, &session); err != nil {
				t.Fatal(err)
			}
			session["userVerification"] = "preferred"
			if _, err := st.Update(t.Context(), "one_time_tokens", M{"data": session}, store.Eq("id", spent.ID)); err != nil {
				t.Fatal(err)
			}
		}

		register := func(t *testing.T, checked bool, want int) {
			t.Helper()
			var start struct {
				Options struct {
					PublicKey struct {
						Challenge string `json:"challenge"`
						User      struct {
							ID string `json:"id"`
						} `json:"user"`
					} `json:"publicKey"`
				} `json:"options"`
				State string `json:"state"`
			}
			s.call(t, s.owner, "", "POST", "/api/v1/auth/passkeys/register/start", M{}, 200, &start)
			begunBefore(t, start.State)
			dev.user = start.Options.PublicKey.User.ID
			s.call(t, s.owner, "", "POST", "/api/v1/auth/passkeys/register/finish?state="+url.QueryEscape(start.State),
				dev.made(t, s.url, start.Options.PublicKey.Challenge, checked), want, nil)
		}
		signIn := func(t *testing.T, checked bool, want int) {
			t.Helper()
			var start struct {
				Options struct {
					PublicKey struct {
						Challenge string `json:"challenge"`
					} `json:"publicKey"`
				} `json:"options"`
				State string `json:"state"`
			}
			s.call(t, nil, "", "POST", "/api/v1/auth/passkeys/login/start", M{}, 200, &start)
			begunBefore(t, start.State)
			s.call(t, browser(), "", "POST", "/api/v1/auth/passkeys/login/finish?state="+url.QueryEscape(start.State),
				dev.signed(t, s.url, start.Options.PublicKey.Challenge, checked), want, nil)
		}

		t.Run("added", func(t *testing.T) {
			register(t, false, 400)
			register(t, true, 201)
		})
		t.Run("signing in", func(t *testing.T) {
			signIn(t, false, 401)
			signIn(t, true, 200)
		})
	})
}

// passkeyDevice is a passkey device as a test plays it: one key, made for
// the person the server named, which says, or not, that it checked who
// holds it.
type passkeyDevice struct {
	key  *ecdsa.PrivateKey
	id   []byte
	user string // the person's handle, as the server gave it (base64url)
}

func newPasskeyDevice(t *testing.T) *passkeyDevice {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &passkeyDevice{key: key, id: []byte("a test passkey")}
}

// The flags of authenticator data: the person was there, the device
// checked who they are, a new key follows.
const (
	present  = 0x01
	verified = 0x04
	attested = 0x40
)

// authData is the authenticator data for origin's host, with flags, and
// the new key when attested is among them.
func (d *passkeyDevice) authData(t *testing.T, origin string, flags byte) []byte {
	u, _ := url.Parse(origin)
	rp := sha256.Sum256([]byte(u.Hostname()))
	out := append(rp[:], flags, 0, 0, 0, 0)
	if flags&attested == 0 {
		return out
	}
	out = append(out, make([]byte, 16)...) // no AAGUID
	out = binary.BigEndian.AppendUint16(out, uint16(len(d.id)))
	out = append(out, d.id...)
	pub, err := d.key.PublicKey.ECDH()
	if err != nil {
		t.Fatal(err)
	}
	point := pub.Bytes() // 0x04, x, y
	cose, err := webauthncbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: point[1:33], -3: point[33:]})
	if err != nil {
		t.Fatal(err)
	}
	return append(out, cose...)
}

// presence is what a device says of the person signing: there, and checked
// when it checked who they are.
func presence(checked bool) byte {
	if checked {
		return present | verified
	}
	return present
}

func clientData(typ, challenge, origin string) []byte {
	raw, _ := json.Marshal(M{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return raw
}

var b64 = base64.RawURLEncoding.EncodeToString

// made is the browser's answer to a request to make a passkey.
func (d *passkeyDevice) made(t *testing.T, origin, challenge string, checked bool) M {
	attestation, err := webauthncbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": d.authData(t, origin, presence(checked)|attested)})
	if err != nil {
		t.Fatal(err)
	}
	return M{"id": b64(d.id), "rawId": b64(d.id), "type": "public-key", "response": M{
		"clientDataJSON": b64(clientData("webauthn.create", challenge, origin)), "attestationObject": b64(attestation)}}
}

// signed is the browser's answer to a request to sign in with the passkey.
func (d *passkeyDevice) signed(t *testing.T, origin, challenge string, checked bool) M {
	data := d.authData(t, origin, presence(checked))
	client := clientData("webauthn.get", challenge, origin)
	hash := sha256.Sum256(client)
	digest := sha256.Sum256(append(append([]byte{}, data...), hash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, d.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return M{"id": b64(d.id), "rawId": b64(d.id), "type": "public-key", "response": M{
		"clientDataJSON": b64(client), "authenticatorData": b64(data), "signature": b64(sig), "userHandle": d.user}}
}

// addPasskey adds dev as a passkey of the person signed in on hc, and gives
// its id.
func addPasskey(t *testing.T, s *site, hc *http.Client, dev *passkeyDevice) string {
	t.Helper()
	var start struct {
		Options struct {
			PublicKey struct {
				Challenge string `json:"challenge"`
				User      struct {
					ID string `json:"id"`
				} `json:"user"`
			} `json:"publicKey"`
		} `json:"options"`
		State string `json:"state"`
	}
	s.call(t, hc, "", "POST", "/api/v1/auth/passkeys/register/start", M{}, 200, &start)
	dev.user = start.Options.PublicKey.User.ID
	var pk struct{ ID string }
	s.call(t, hc, "", "POST", "/api/v1/auth/passkeys/register/finish?state="+url.QueryEscape(start.State),
		dev.made(t, s.url, start.Options.PublicKey.Challenge, true), 201, &pk)
	return pk.ID
}

// TestTheLastSecondStepStaysWhereTheInstallRequiresTwo: where the install
// requires two steps, a person's last passkey cannot be removed when it is
// their only second step; another one, or no such rule, lets it go.
func TestTheLastSecondStepStaysWhereTheInstallRequiresTwo(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		s := newSite(t, st)
		first := addPasskey(t, s, s.owner, newPasskeyDevice(t))
		s.call(t, s.owner, "", "PUT", "/api/v1/admin/settings/auth.require_2fa", true, 200, nil)
		s.call(t, s.owner, "", "DELETE", "/api/v1/auth/passkeys/"+first, nil, 403, nil)
		other := newPasskeyDevice(t)
		other.id = []byte("another test passkey")
		second := addPasskey(t, s, s.owner, other)
		s.call(t, s.owner, "", "DELETE", "/api/v1/auth/passkeys/"+first, nil, 200, nil)
		s.call(t, s.owner, "", "DELETE", "/api/v1/auth/passkeys/"+second, nil, 403, nil)
		s.call(t, s.owner, "", "PUT", "/api/v1/admin/settings/auth.require_2fa", false, 200, nil)
		s.call(t, s.owner, "", "DELETE", "/api/v1/auth/passkeys/"+second, nil, 200, nil)
	})
}

// TestTwoRemovalsAtOnceLeaveASecondStep: where the install requires two
// steps, a person with two passkeys removes both at once, the two requests
// meeting as they count what is left: one goes, and the other stays.
func TestTwoRemovalsAtOnceLeaveASecondStep(t *testing.T) {
	t.Parallel()
	testdb.Each(t, func(t *testing.T, st store.Store) {
		meeting := &countsMeet{Store: st}
		s := newSite(t, meeting)
		device := func(n int) *passkeyDevice {
			d := newPasskeyDevice(t)
			d.id = fmt.Appendf(nil, "test passkey %d", n)
			return d
		}
		kept := addPasskey(t, s, s.owner, device(0))
		s.call(t, s.owner, "", "PUT", "/api/v1/admin/settings/auth.require_2fa", true, 200, nil)
		for round := 1; round <= 3; round++ {
			ids := []string{kept, addPasskey(t, s, s.owner, device(round))}
			meeting.arm()
			codes := make([]int, 2)
			var wg sync.WaitGroup
			for i, pid := range ids {
				wg.Go(func() {
					req, _ := http.NewRequest(http.MethodDelete, s.url+"/api/v1/auth/passkeys/"+pid, nil)
					if resp, err := s.owner.Do(req); err == nil {
						codes[i] = resp.StatusCode
						resp.Body.Close()
					}
				})
			}
			wg.Wait()
			left, err := st.Count(t.Context(), "passkeys")
			if err != nil {
				t.Fatal(err)
			}
			if left != 1 || slices.Contains(codes, 0) {
				t.Fatalf("round %d: the removals answered %v, and left %d passkeys", round, codes, left)
			}
			kept = ids[0]
			if codes[0] == http.StatusOK {
				kept = ids[1]
			}
		}
	})
}

// countsMeet is a store in which, once armed, two counts of passkeys wait
// for each other a moment, in a write or out of one: the moment two
// removals at once race for.
type countsMeet struct {
	store.Store
	meeting atomic.Pointer[chan struct{}]
	arrived atomic.Int32
}

func (s *countsMeet) arm() {
	met := make(chan struct{})
	s.arrived.Store(0)
	s.meeting.Store(&met)
}

func (s *countsMeet) meet(table string) {
	met := s.meeting.Load()
	if table != "passkeys" || met == nil {
		return
	}
	if s.arrived.Add(1) == 2 {
		close(*met)
		s.meeting.Store(nil)
	}
	select {
	case <-*met:
	case <-time.After(200 * time.Millisecond):
	}
}

func (s *countsMeet) Count(ctx context.Context, table string, where ...store.Cond) (int, error) {
	s.meet(table)
	return s.Store.Count(ctx, table, where...)
}

func (s *countsMeet) Atomic(ctx context.Context, fn func(store.DB) error) error {
	return s.Store.Atomic(ctx, func(db store.DB) error { return fn(countsMeetDB{DB: db, s: s}) })
}

type countsMeetDB struct {
	store.DB
	s *countsMeet
}

func (d countsMeetDB) Count(ctx context.Context, table string, where ...store.Cond) (int, error) {
	d.s.meet(table)
	return d.DB.Count(ctx, table, where...)
}

// removeOtherFirst is a store in which a removal of one of a person's
// ways to sign in (from table), once armed, is preceded by the removal of
// another (other): two removals made at once, each of which saw the other
// way still there.
type removeOtherFirst struct {
	store.Store
	table, other string
	armed        atomic.Bool
}

func (r *removeOtherFirst) Delete(ctx context.Context, table string, where ...store.Cond) (int64, error) {
	r.first(ctx, r.Store, table)
	return r.Store.Delete(ctx, table, where...)
}

func (r *removeOtherFirst) Atomic(ctx context.Context, fn func(store.DB) error) error {
	return r.Store.Atomic(ctx, func(db store.DB) error { return fn(removeOtherFirstDB{DB: db, r: r}) })
}

func (r *removeOtherFirst) first(ctx context.Context, db store.DB, table string) {
	if table == r.table && r.armed.CompareAndSwap(true, false) {
		if _, err := db.Delete(ctx, table, store.Eq("id", r.other)); err != nil {
			panic(err)
		}
	}
}

type removeOtherFirstDB struct {
	store.DB
	r *removeOtherFirst
}

func (d removeOtherFirstDB) Delete(ctx context.Context, table string, where ...store.Cond) (int64, error) {
	d.r.first(ctx, d.DB, table)
	return d.DB.Delete(ctx, table, where...)
}

// TestTheLastWayToSignInIsKeptWhenTwoAreRemovedAtOnce: a person without a
// password who removes their two passkeys, or their two connected
// accounts, at once keeps one: the count of the ways left is made after
// the removal, in its write.
func TestTheLastWayToSignInIsKeptWhenTwoAreRemovedAtOnce(t *testing.T) {
	t.Parallel()
	for _, table := range []string{"passkeys", "identities"} {
		t.Run(table, func(t *testing.T) {
			t.Parallel()
			testdb.Each(t, func(t *testing.T, st store.Store) {
				ctx := t.Context()
				r := &removeOtherFirst{Store: st, table: table}
				s := newSite(t, r)
				bea, beaID := s.invitedPerson(t)
				var ids []string
				for i := range 2 {
					var row any = core.Passkey{ID: id.New(), UserID: beaID, Name: "laptop", CredentialID: id.New(), Credential: json.RawMessage(`{}`), CreatedAt: 1}
					if table == "identities" {
						row = core.Identity{ID: id.New(), UserID: beaID, Provider: "github", Subject: fmt.Sprint(i), CreatedAt: 1}
					}
					if err := st.Insert(ctx, row); err != nil {
						t.Fatal(err)
					}
					var rowID struct{ ID string }
					raw, _ := json.Marshal(row)
					if err := json.Unmarshal(raw, &rowID); err != nil {
						t.Fatal(err)
					}
					ids = append(ids, rowID.ID)
				}
				if _, err := st.Update(ctx, "users", M{"password_hash": ""}, store.Eq("id", beaID)); err != nil {
					t.Fatal(err)
				}
				r.other = ids[0]
				r.armed.Store(true)
				path := map[string]string{"passkeys": "/api/v1/auth/passkeys/", "identities": "/api/v1/auth/identities/"}[table]
				s.call(t, bea, "", "DELETE", path+ids[1], nil, 409, nil)
				if n, err := st.Count(ctx, table, store.Eq("user_id", beaID)); err != nil || n == 0 {
					t.Errorf("Bea has %d ways left to sign in (%v)", n, err)
				}
			})
		})
	}
}
