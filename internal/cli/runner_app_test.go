package cli

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

// On every system, Windows among them: serve's stop once standard input
// ends, as the desktop app stops it.
func TestServeStopsOnceItsStandardInputEnds(t *testing.T) {
	r, w := io.Pipe()
	t.Cleanup(func() { r.Close() }) // a write still blocked ends, whatever failed
	ctx, cancel := untilEnd(context.Background(), r)
	defer cancel()
	// The write is read, never left blocked: bounded, as is every wait
	// here.
	wrote := make(chan error, 1)
	go func() {
		_, err := w.Write([]byte("anything written is read and dropped\n"))
		wrote <- err
	}()
	select {
	case err := <-wrote:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("what was written to standard input is not read")
	}
	select {
	case <-ctx.Done():
		t.Fatal("stopped while standard input is open")
	case <-time.After(50 * time.Millisecond):
	}
	w.Close()
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("not stopped once standard input ended")
	}
}

func TestServeTakesItsOptionsInAnyOrderOnce(t *testing.T) {
	for _, c := range []struct {
		args []string
		want serveOpts
		ok   bool
	}{
		{nil, serveOpts{}, true},
		{[]string{"--name", "Desk"}, serveOpts{name: "Desk"}, true},
		{[]string{"--stop-on-stdin-close"}, serveOpts{stopOnStdinClose: true}, true},
		{[]string{"--stop-on-stdin-close", "--name", "Desk"}, serveOpts{name: "Desk", stopOnStdinClose: true}, true},
		{[]string{"--name", "Desk", "--stop-on-stdin-close"}, serveOpts{name: "Desk", stopOnStdinClose: true}, true},
		{[]string{"--name"}, serveOpts{}, false},
		{[]string{"--name", "A", "--name", "B"}, serveOpts{}, false},
		{[]string{"--stop-on-stdin-close", "--stop-on-stdin-close"}, serveOpts{}, false},
		{[]string{"Desk"}, serveOpts{}, false},
		{[]string{"--name", "--stop-on-stdin-close"}, serveOpts{}, false},
		{[]string{"--name", "--name"}, serveOpts{}, false},
	} {
		got, ok := serveOptions(c.args)
		if ok != c.ok || ok && got != c.want {
			t.Errorf("serve %v: %+v %v", c.args, got, ok)
		}
	}
}

func TestJoinTellsOneServerHoweverItIsSpelled(t *testing.T) {
	if !sameServerURL("https://Q.example:443", "https://q.example") || sameServerURL("http://q.example", "https://q.example") || sameServerURL("https://q.example:8443", "https://q.example") {
		t.Fatal("one server, or two")
	}
}

func TestJoinReadsOneComputerAndNothingElse(t *testing.T) {
	const token = "qd_abcdefgh_0123456789abcdefghij0123456789abcdefghij"
	ok := `{"computer":"c1","name":"Desk","token":"` + token + `"}`
	if j, err := readJoining(strings.NewReader(ok + "\n")); err != nil || j != (joining{Computer: "c1", Name: "Desk", Token: token}) {
		t.Fatalf("%+v %v", j, err)
	}
	if j, err := readJoining(strings.NewReader(`{"computer":"c1","name":" Desk ","token":"` + token + `"}`)); err != nil || j.Name != "Desk" {
		t.Fatalf("a name with spaces around: %+v %v", j, err)
	}
	padded := ok + strings.Repeat(" ", maxJoining-len(ok))
	if _, err := readJoining(strings.NewReader(padded)); err != nil {
		t.Fatalf("exactly the most: %v", err)
	}
	for _, in := range []string{"", "{}", ok + ok, padded + "x", padded + "{}", `{"computer":"c1","name":"Desk","token":"` + token + `","extra":1}`,
		`{"computer":"c1","name":"Desk","token":"not-a-token"}`, `["c1","Desk"]`,
		`{"computer":"c1","name":"  ","token":"` + token + `"}`, `{"computer":"c1","name":"` + token + `","token":"` + token + `"}`,
		`{"computer":"c1","name":"Desk ` + token + `","token":"` + token + `"}`, `{"computer":"` + token + `","name":"Desk","token":"` + token + `"}`} {
		if _, err := readJoining(strings.NewReader(in)); err == nil || strings.Contains(err.Error(), token) {
			t.Errorf("given %q: %v", in, err)
		}
	}
	for _, c := range []struct {
		args         []string
		sw           switches
		server, slug string
		ok           bool
	}{
		{[]string{"https://q.example", "--workspace", "acme"}, switches{}, "https://q.example", "acme", true},
		{[]string{"--workspace", "acme", "https://q.example"}, switches{}, "https://q.example", "acme", true},
		{[]string{"https://q.example"}, switches{workspace: "acme"}, "https://q.example", "acme", true},
		{[]string{"https://q.example"}, switches{}, "", "", false},
		{[]string{"--workspace", "acme"}, switches{}, "", "", false},
		{[]string{"https://q.example", "--workspace", "b"}, switches{workspace: "acme"}, "", "", false},
		{[]string{"https://q.example", "https://r.example", "--workspace", "acme"}, switches{}, "", "", false},
		{[]string{"https://q.example", "--workspace", "-"}, switches{}, "", "", false},
		{[]string{"https://q.example"}, switches{workspace: "-"}, "", "", false},
		{[]string{"https://q.example", "--workspace", "--stop"}, switches{}, "", "", false},
	} {
		server, slug, ok := joinArgs(c.args, c.sw)
		if ok != c.ok || ok && (server != c.server || slug != c.slug) {
			t.Errorf("join %v %+v: %q %q %v", c.args, c.sw, server, slug, ok)
		}
	}
	for raw, want := range map[string]string{"https://q.example/": "https://q.example", "http://localhost:4790": "http://localhost:4790",
		"http://q.example": "http://q.example", "https://q.example": "https://q.example", "https://Q.EXAMPLE": "https://q.example",
		"https://q.example:443": "https://q.example", "http://q.example:80/": "http://q.example", "https://q.example:8443": "https://q.example:8443",
		"http://[::1]:4790": "http://[::1]:4790", "HTTPS://q.example": "https://q.example",
		"q.example": "", "ftp://q.example": "", "https://u:p@q.example": "", "https://q.example/?a=1": "", "https://q.example?": "",
		"https://q.example/quadit": "", "https://q.example/#x": "", "https://q.example#": "", "https://:443": "", "https://": "", "https:q.example": ""} {
		if got, err := serverURL(raw); got != want || (err == nil) != (want != "") {
			t.Errorf("server %q: %q %v", raw, got, err)
		}
	}
}
