// The Server over HTTP: a computer's own routes, /api/v1/w/-/runner…,
// called with the computer's token.

package runner

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// NewHTTPServer is the Server at base (https://quadit.example), called
// with the computer's token. The workspace is the token's own ("-").
func NewHTTPServer(base, token string, client *http.Client) Server {
	return NewHTTPServerIn(base, "-", token, client)
}

// NewHTTPServerIn is NewHTTPServer under the workspace of slug: the
// server refuses there a token of another workspace, before the call does
// anything ("-" is the token's own).
func NewHTTPServerIn(base, slug, token string, client *http.Client) Server {
	if client == nil {
		client = &http.Client{}
	}
	return &httpServer{base: strings.TrimRight(base, "/") + "/api/v1/w/" + url.PathEscape(slug) + "/runner", token: token, client: client, within: callWithin}
}

type httpServer struct {
	base, token string
	client      *http.Client
	within      time.Duration // how long a call that is not a long poll may take
}

// RefusedError is a report the server refused as it is (its form): sent
// again it would be refused again, so it is not. Status and Reason are the
// answer's (400 invalid; 409 stop_requested for a report after a stop;
// 404 and 410, a run not found or gone, which are ErrNotYours too).
type RefusedError struct {
	Status  int
	Reason  string
	Message string
}

// refusedAs reports whether err is a refusal of that status and reason.
func refusedAs(err error, status int, reason string) bool {
	var r *RefusedError
	return errors.As(err, &r) && r.Status == status && r.Reason == reason
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("the server refused it (%d): %s", e.Status, e.Message)
}

// errBadAnswer is a success that is not the answer the route gives (a
// page of a proxy or of a sign-in, an empty body, a field missing): a
// passing failure, tried again, never taken for the server's word.
var errBadAnswer = errors.New("the answer is not the one this route of Quadit gives")

// callWithin is how long a call may take; a long poll (a claim, a watch)
// that much longer than its wait.
const callWithin = 30 * time.Second

// call sends body (nil: none) to path, for within at most. A success must
// be a 200 with a JSON body that take reads as the route's answer; judge
// says what an answer that is not a success means.
func (s *httpServer) call(ctx context.Context, within time.Duration, method, path string, query url.Values, body any, take func(raw []byte) error) error {
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	target := s.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("the server could not be reached: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if resp.StatusCode/100 != 2 && (err != nil || len(raw) > maxAnswer) {
		// Its words cannot be had: its status still says what it is.
		return judge(resp.StatusCode, resp.Status, "", "")
	}
	if err != nil {
		return fmt.Errorf("the server's answer could not be read: %w", err)
	}
	if len(raw) > maxAnswer {
		return fmt.Errorf("the server's answer is larger than %d bytes; it was not taken", maxAnswer)
	}
	if resp.StatusCode/100 == 2 {
		media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		switch {
		case resp.StatusCode != http.StatusOK:
			return fmt.Errorf("%w: %s", errBadAnswer, resp.Status)
		case media != "application/json":
			return fmt.Errorf("%w: %s, not JSON", errBadAnswer, cmp.Or(media, "no type"))
		}
		if err := take(raw); err != nil {
			return fmt.Errorf("%w: %w", errBadAnswer, err)
		}
		return nil
	}
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Reason  string `json:"reason"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) != nil || e.Error.Code == "" || e.Error.Message == "" {
		// An answer of another form: its status says enough, and no reason
		// is believed from it.
		return judge(resp.StatusCode, resp.Status, "", "")
	}
	return judge(resp.StatusCode, resp.Status, e.Error.Reason, e.Error.Message)
}

// decodeAnswer reads raw into out: a JSON object, nothing after it.
func decodeAnswer(raw []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(out); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("more than one value")
	}
	return nil
}

// okAnswer is a report's answer: {"ok":true}.
func okAnswer(raw []byte) error {
	var out struct {
		OK *bool `json:"ok"`
	}
	if err := decodeAnswer(raw, &out); err != nil {
		return err
	}
	if out.OK == nil || !*out.OK {
		return errors.New(`no "ok": true`)
	}
	return nil
}

// maxAnswer is the most bytes of an answer read: a larger one is refused
// whole, never cut.
const maxAnswer = 8 << 20

// judge is what an answer that is not a success means, for every call
// alike. An answer with the reason computer_gone (401 or 403) is the
// server no longer taking the computer (ErrComputerGone); a 401 without
// it is tried again. 409 claim_lost, 404 and
// 410 are the run no longer this computer's (ErrNotYours). 400, 403 (this
// one call not allowed), another 409 (a report id used for another
// report), 413 and 422 are the call refused as it is (RefusedError).
// Anything else is temporary: the call is tried again later.
func judge(code int, status, reason, message string) error {
	if message == "" {
		message = status
	}
	switch {
	case reason == "computer_gone" && (code == http.StatusUnauthorized || code == http.StatusForbidden):
		return fmt.Errorf("%w (%w): %s", ErrComputerGone, ErrNotYours, message)
	case code == http.StatusConflict && reason == "claim_lost":
		return fmt.Errorf("%w: %s", ErrNotYours, message)
	case code == http.StatusNotFound, code == http.StatusGone:
		// No longer this computer's, and a refusal too: an end report so
		// answered is kept, not dropped.
		return fmt.Errorf("%w: %w", ErrNotYours, &RefusedError{Status: code, Reason: reason, Message: message})
	case code == http.StatusUnauthorized:
		return fmt.Errorf("the server did not take this computer's key (%s, without saying the computer is gone): %s", status, message)
	case code == http.StatusBadRequest, code == http.StatusForbidden, code == http.StatusConflict,
		code == http.StatusRequestEntityTooLarge, code == http.StatusUnprocessableEntity:
		return &RefusedError{Status: code, Reason: reason, Message: message}
	}
	return fmt.Errorf("the server answered %s: %s", status, message)
}

func (s *httpServer) Register(ctx context.Context, r Registration) (Computer, error) {
	var out struct {
		Runner    *Computer      `json:"runner"`
		Workspace SetupWorkspace `json:"workspace"`
	}
	err := s.call(ctx, s.within, http.MethodPut, "", nil, r, func(raw []byte) error {
		if err := decodeAnswer(raw, &out); err != nil {
			return err
		}
		if out.Runner == nil || out.Runner.ID == "" || out.Workspace.ID == "" {
			return errors.New(`no "runner" with its id, or no "workspace" with its id`)
		}
		return nil
	})
	if err != nil {
		return Computer{}, err
	}
	out.Runner.Workspace = out.Workspace
	return *out.Runner, nil
}

func (s *httpServer) SetFolder(ctx context.Context, project string, f FolderSpec) (Folder, error) {
	var out struct {
		Folder *Folder `json:"folder"`
	}
	f.Mode = cmp.Or(f.Mode, ModeInPlace)
	err := s.call(ctx, s.within, http.MethodPut, "/folders/"+url.PathEscape(project), nil, f, func(raw []byte) error {
		if err := decodeAnswer(raw, &out); err != nil {
			return err
		}
		if out.Folder == nil || out.Folder.ProjectID == "" {
			return errors.New(`no "folder" with its project`)
		}
		return folderOf(project, *out.Folder)
	})
	if err != nil {
		return Folder{}, err
	}
	return *out.Folder, nil
}

// folderOf checks the project of a folder the server set: a key of a
// project's form, and the project asked, by its id or its key. What it
// says is saved on this computer and shown in its questions.
func folderOf(asked string, f Folder) error {
	if !projectKeyForm.MatchString(f.ProjectKey) {
		return fmt.Errorf("the project key %q is not a project's", f.ProjectKey)
	}
	if f.ProjectID != asked && f.ProjectKey != strings.ToUpper(asked) {
		return fmt.Errorf("the folder is of project %s (%s), not %s", f.ProjectKey, f.ProjectID, asked)
	}
	return nil
}

func (s *httpServer) Worktrees(ctx context.Context, w WorktreesReport) (WorktreesAnswer, error) {
	var out struct {
		Closed  *[]string     `json:"closed"`
		Refused []RefusedHeld `json:"refused"`
	}
	if w.Held == nil {
		w.Held = []HeldWorktree{}
	}
	if w.Removed == nil {
		w.Removed = []string{}
	}
	err := s.call(ctx, s.within, http.MethodPost, "/worktrees", nil, w, func(raw []byte) error {
		if err := decodeAnswer(raw, &out); err != nil {
			return err
		}
		if out.Closed == nil {
			return errors.New(`no "closed"`)
		}
		return nil
	})
	if err != nil {
		return WorktreesAnswer{}, err
	}
	return WorktreesAnswer{Closed: *out.Closed, Refused: out.Refused}, nil
}

func (s *httpServer) Remove(ctx context.Context) error {
	return s.call(ctx, s.within, http.MethodDelete, "", nil, nil, okAnswer)
}

func (s *httpServer) RemoveFolder(ctx context.Context, project string) error {
	return s.call(ctx, s.within, http.MethodDelete, "/folders/"+url.PathEscape(project), nil, nil, okAnswer)
}

func (s *httpServer) Claim(ctx context.Context, wait time.Duration) (*Claim, error) {
	var claim *Claim
	// No body: the server notices a caller that left only once the body
	// was read, and a claim given up would take a run for no one.
	err := s.call(ctx, wait+s.within, http.MethodPost, "/claim", url.Values{"wait": {seconds(wait)}}, nil, func(raw []byte) error {
		var out map[string]json.RawMessage
		if err := decodeAnswer(raw, &out); err != nil {
			return err
		}
		field, ok := out["claim"]
		switch {
		case !ok:
			return errors.New(`no "claim"`)
		case bytes.Equal(bytes.TrimSpace(field), []byte("null")):
			return nil // nothing to claim
		}
		var c Claim
		if err := decodeAnswer(field, &c); err != nil {
			return err
		}
		if c.Run.ID == "" || c.Run.ClaimID == "" || c.Run.LeaseMS <= 0 || c.Run.AcceptMS <= 0 || c.Agent.Program == "" {
			return errors.New("a claim without its run, claim, lease, time to start or program")
		}
		if why := c.checkOwner(); why != "" {
			return errors.New(why)
		}
		claim = &c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claim, nil
}

func (s *httpServer) Renew(ctx context.Context, run, claim string) (time.Duration, error) {
	var out struct {
		ClaimedUntil *int64 `json:"claimed_until"`
		LeaseMS      *int64 `json:"lease_ms"`
	}
	err := s.call(ctx, s.within, http.MethodPost, "/runs/"+url.PathEscape(run)+"/renew", nil, map[string]string{"claim_id": claim}, func(raw []byte) error {
		if err := decodeAnswer(raw, &out); err != nil {
			return err
		}
		if out.ClaimedUntil == nil || out.LeaseMS == nil || *out.LeaseMS <= 0 {
			return errors.New(`no "claimed_until" and "lease_ms"`)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return time.Duration(*out.LeaseMS) * time.Millisecond, nil
}

func (s *httpServer) Watch(ctx context.Context, run, claim string, wait time.Duration) (Watched, error) {
	var out struct {
		State *string `json:"state"`
		Stop  *bool   `json:"stop"`
		Force bool    `json:"force"`
	}
	err := s.call(ctx, wait+s.within, http.MethodGet, "/runs/"+url.PathEscape(run)+"/watch", url.Values{"claim_id": {claim}, "wait": {seconds(wait)}}, nil, func(raw []byte) error {
		if err := decodeAnswer(raw, &out); err != nil {
			return err
		}
		if out.State == nil || *out.State == "" || out.Stop == nil {
			return errors.New(`no "state" and "stop"`)
		}
		return nil
	})
	if err != nil {
		return Watched{}, err
	}
	w := Watched{State: *out.State, Stop: *out.Stop, Force: out.Force}
	switch w.State {
	case "requested", "claimed", "running":
	default:
		w.Ended = true
	}
	return w, nil
}

func (s *httpServer) Accept(ctx context.Context, run, claim string, a Accepted) error {
	return s.report(ctx, run, "accept", claim, a)
}

func (s *httpServer) Items(ctx context.Context, run, claim string, w ItemsWrite) (ItemsTaken, error) {
	body := struct {
		ClaimID string `json:"claim_id"`
		ItemsWrite
	}{claim, w}
	var out struct {
		Rev   *int64 `json:"rev"`
		Stop  *bool  `json:"stop"`
		Force bool   `json:"force"`
	}
	err := s.call(ctx, s.within, http.MethodPost, "/runs/"+url.PathEscape(run)+"/items", nil, body, func(raw []byte) error {
		if err := decodeAnswer(raw, &out); err != nil {
			return err
		}
		if out.Rev == nil || out.Stop == nil {
			return errors.New(`no "rev" and "stop"`)
		}
		return nil
	})
	if err != nil {
		return ItemsTaken{}, err
	}
	return ItemsTaken{Stop: *out.Stop, Force: out.Force}, nil
}

func (s *httpServer) End(ctx context.Context, run, claim string, e Ended) error {
	return s.report(ctx, run, "end", claim, e)
}

// report sends one of a run's reports, its fields beside the claim's id.
func (s *httpServer) report(ctx context.Context, run, what, claim string, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	fields := map[string]any{}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	fields["claim_id"] = claim
	return s.call(ctx, s.within, http.MethodPost, "/runs/"+url.PathEscape(run)+"/"+what, nil, fields, okAnswer)
}

// seconds is a wait as the routes take it: whole seconds.
func seconds(d time.Duration) string { return strconv.Itoa(int(d / time.Second)) }

// refused reports whether err says a report will never be taken as it is.
func refused(err error) bool {
	var r *RefusedError
	return errors.As(err, &r)
}
