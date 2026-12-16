// The Server over HTTP: a computer's own routes, /api/v1/w/-/runner…,
// called with the computer's token.

package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// NewHTTPServer is the Server at base (https://quadit.example), called
// with the computer's token. The workspace is the token's own ("-").
func NewHTTPServer(base, token string, client *http.Client) Server {
	if client == nil {
		client = &http.Client{}
	}
	return &httpServer{base: strings.TrimRight(base, "/") + "/api/v1/w/-/runner", token: token, client: client, within: callWithin}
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

func (e *RefusedError) Error() string { return "the server refused it: " + e.Message }

// callWithin is how long a call may take; a long poll (a claim, a watch)
// that much longer than its wait.
const callWithin = 30 * time.Second

// call sends body (nil: none) to path, for within at most, and reads the
// answer into out (nil: not read); judge says what an answer that is not
// a success means.
func (s *httpServer) call(ctx context.Context, within time.Duration, method, path string, query url.Values, body, out any) error {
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
		if out != nil && resp.StatusCode != http.StatusNoContent && len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, out); err != nil {
				return fmt.Errorf("the server's answer could not be read: %w", err)
			}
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
	_ = json.Unmarshal(raw, &e) // an answer of another form: its status says enough
	return judge(resp.StatusCode, resp.Status, e.Error.Reason, e.Error.Message)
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
	case reason == "computer_gone":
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
		Runner Computer `json:"runner"`
	}
	err := s.call(ctx, s.within, http.MethodPut, "", nil, r, &out)
	return out.Runner, err
}

func (s *httpServer) SetFolder(ctx context.Context, project, label string) (Folder, error) {
	var out struct {
		Folder Folder `json:"folder"`
	}
	err := s.call(ctx, s.within, http.MethodPut, "/folders/"+url.PathEscape(project), nil, map[string]string{"label": label, "mode": "in_place"}, &out)
	return out.Folder, err
}

func (s *httpServer) RemoveFolder(ctx context.Context, project string) error {
	err := s.call(ctx, s.within, http.MethodDelete, "/folders/"+url.PathEscape(project), nil, nil, nil)
	return err
}

func (s *httpServer) Claim(ctx context.Context, wait time.Duration) (*Claim, error) {
	var out struct {
		Claim *Claim `json:"claim"`
	}
	// No body: the server notices a caller that left only once the body
	// was read, and a claim given up would take a run for no one.
	err := s.call(ctx, wait+s.within, http.MethodPost, "/claim", url.Values{"wait": {seconds(wait)}}, nil, &out)
	if err != nil || out.Claim == nil || out.Claim.Run.ID == "" {
		return nil, err
	}
	return out.Claim, nil
}

func (s *httpServer) Renew(ctx context.Context, run, claim string) (time.Duration, error) {
	var out struct {
		LeaseMS int64 `json:"lease_ms"`
	}
	err := s.call(ctx, s.within, http.MethodPost, "/runs/"+url.PathEscape(run)+"/renew", nil, map[string]string{"claim_id": claim}, &out)
	if err != nil || out.LeaseMS <= 0 {
		return 0, err
	}
	return time.Duration(out.LeaseMS) * time.Millisecond, nil
}

func (s *httpServer) Watch(ctx context.Context, run, claim string, wait time.Duration) (Watched, error) {
	var w Watched
	err := s.call(ctx, wait+s.within, http.MethodGet, "/runs/"+url.PathEscape(run)+"/watch", url.Values{"claim_id": {claim}, "wait": {seconds(wait)}}, nil, &w)
	switch w.State {
	case "", "requested", "claimed", "running":
	default:
		w.Ended = true
	}
	return w, err
}

func (s *httpServer) Accept(ctx context.Context, run, claim string, a Accepted) error {
	return s.report(ctx, run, "accept", claim, a)
}

func (s *httpServer) Steps(ctx context.Context, run, claim string, b StepBatch) error {
	return s.report(ctx, run, "steps", claim, b)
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
	err = s.call(ctx, s.within, http.MethodPost, "/runs/"+url.PathEscape(run)+"/"+what, nil, fields, nil)
	return err
}

// seconds is a wait as the routes take it: whole seconds.
func seconds(d time.Duration) string { return strconv.Itoa(int(d / time.Second)) }

// refused reports whether err says a report will never be taken as it is.
func refused(err error) bool {
	var r *RefusedError
	return errors.As(err, &r)
}
