// Package app wires the server together and holds the commands that run
// on the server's machine, next to its data.
//
// How the package is laid out:
//
//	app.go       Options (where the data lives), serve, and the admin commands
//	backup.go    backup and restore
//	upgrade.go   upgrade, and undoing one
//	lock.go      one server per data directory
//	web.go       the built-in web app (built with -tags web)
package app

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/agrigoryan/quadit/internal/auth"
	"github.com/agrigoryan/quadit/internal/blob"
	"github.com/agrigoryan/quadit/internal/core"
	"github.com/agrigoryan/quadit/internal/engine"
	"github.com/agrigoryan/quadit/internal/id"
	"github.com/agrigoryan/quadit/internal/plainjson"
	"github.com/agrigoryan/quadit/internal/server"
	"github.com/agrigoryan/quadit/internal/store"
	"github.com/agrigoryan/quadit/internal/store/postgres"
	"github.com/agrigoryan/quadit/internal/store/sqlite"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

// Commands are the commands run on the server's machine besides serve and
// admin, by name.
var Commands = map[string]func(args []string, version string) int{
	"backup":     Backup,    // backup.go
	"restore":    Restore,   // backup.go
	"import-old": ImportOld, // importold.go
	"upgrade":    Upgrade,   // upgrade.go
}

// Options say where the data lives. Each can come from a flag or from the
// environment, so scripted installs need no flags.
type Options struct {
	Data    string // the data directory: database, files, the install secret
	DB      string // a SQLite file path or a postgres:// URL; empty: SQLite in Data
	Listen  string // the address the server listens on
	BaseURL string // the address people reach the server at
}

// refusedInRun refuses an install's command inside a run (core.InsideRun),
// before anything is read: it says so, and reports it.
func refusedInRun(cmd string) bool {
	if !core.InsideRun() {
		return false
	}
	fmt.Fprintln(os.Stderr, core.NotInRun(cmd))
	return true
}

// envOr is the environment variable name, or def when it is empty.
func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// registerFlags adds --data and --db, which every command here takes.
func (o *Options) registerFlags(fs *flag.FlagSet) {
	fs.StringVar(&o.Data, "data", envOr("QUADIT_DATA", "./data"), "directory for the database, files and the install secret (QUADIT_DATA)")
	fs.StringVar(&o.DB, "db", envOr("QUADIT_DB", ""), "database: a SQLite file path or a postgres:// URL; default is quadit.sqlite in the data directory (QUADIT_DB)")
}

// parseFlags reads args into the flags registered. The data directory is
// from here on an absolute path, wherever it was given from: what is handed
// it (the agents, whose programs work in folders of their own) must not
// depend on the folder a process is in.
func (o *Options) parseFlags(fs *flag.FlagSet, args []string) {
	fs.Parse(args) // ExitOnError
	abs, err := filepath.Abs(o.Data)
	if err != nil {
		fmt.Fprintf(os.Stderr, "--data %s: %v\n", o.Data, err)
		os.Exit(1)
	}
	o.Data = abs
}

// comingFromOld is what to do with the data of Quadit 0.12 or earlier,
// which this version neither upgrades nor restores (store.OldestSchema).
const comingFromOld = `upgrade it to 0.12.1 if it is older and make a backup with 0.12.1, then start with a fresh data folder and run "quadit import-old" with that backup; the steps, also for when 0.12.1 is already replaced: https://github.com/agrigoryan/quadit/blob/main/docs/install.md#coming-from-012-or-earlier`

// exitOldData is how quadit serve ends when it refuses the data of Quadit
// 0.12 or earlier. Starting again changes nothing, so the systemd service
// does not (packaging/quadit.service), and the desktop app says what to do
// (desktop/src/main/local-server.ts).
const exitOldData = 3

// comingFromUnreleased is what to do with the data of a build that was
// never released (schema versions 39 to 51): it is not carried.
const comingFromUnreleased = `start with a fresh data folder and import-old your 0.12.1 backup`

// Open opens the database and everything beside it. A database of Quadit
// 0.12 or earlier is refused, saying what to do instead.
func (o *Options) Open(ctx context.Context) (store.Store, *auth.Sealer, error) {
	if err := os.MkdirAll(o.Data, 0o750); err != nil {
		return nil, nil, err
	}
	var st store.Store
	var err error
	if strings.HasPrefix(o.DB, "postgres://") || strings.HasPrefix(o.DB, "postgresql://") {
		st, err = postgres.Open(ctx, o.DB)
	} else {
		path := o.DB
		if path == "" {
			path = filepath.Join(o.Data, "quadit.sqlite")
		}
		st, err = sqlite.Open(ctx, path)
	}
	if errors.Is(err, store.ErrOldDatabase) {
		return nil, nil, fmt.Errorf("%w: the data is safe, nothing in it was changed; to bring it over, %s", err, comingFromOld)
	}
	if errors.Is(err, store.ErrUnreleasedDatabase) {
		return nil, nil, fmt.Errorf("%w: %s", err, comingFromUnreleased)
	}
	if err != nil {
		return nil, nil, err
	}
	secret, err := o.secret()
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	sealer, err := auth.NewSealer(secret)
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	return st, sealer, nil
}

// secret returns the install's secret: from QUADIT_SECRET, or from a file
// in the data directory that is made on first run. It encrypts the tokens
// and passwords of outside services kept in the database.
func (o *Options) secret() ([]byte, error) {
	raw, err := o.existingSecret()
	if raw != nil || err != nil {
		return raw, err
	}
	path := filepath.Join(o.Data, "secret.key")
	if raw, err = createWhole(path, []byte(auth.Random(32))); err != nil {
		return nil, fmt.Errorf("write %s: %w", path, err)
	}
	return raw, nil
}

// existingSecret is the install's secret if it has one, nil if not; it
// makes none.
func (o *Options) existingSecret() ([]byte, error) {
	if v := os.Getenv("QUADIT_SECRET"); v != "" {
		if len(v) < minSecret {
			return nil, errors.New("QUADIT_SECRET must be at least 16 characters")
		}
		return []byte(v), nil
	}
	path := filepath.Join(o.Data, "secret.key")
	raw, err := readWritten(path, minSecret) // another start may be writing it
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(raw) < minSecret {
		// A secret that is there is never replaced, whatever it holds:
		// what it sealed would be lost.
		return nil, fmt.Errorf("%s holds %d bytes, fewer than a secret has (%d); put back the file from a backup of this folder, "+
			"or, on an install that never stored a password or token of an outside service, remove it to make a new one", path, len(raw), minSecret)
	}
	return raw, nil
}

// minSecret is the fewest bytes a secret may have.
const minSecret = 16

// linkFile is os.Link; a test stands in a file system without links.
var linkFile = os.Link

// createWhole writes a file, readable by this user alone, unless one is
// there, and returns what the file holds: data, or what another process
// starting on the same folder wrote first. The file is written beside its
// place and linked there whole, so it is never seen half written, and the
// link fails when a file is there. A file system that has no links (FAT,
// some network mounts) gets the file made in place, only if none is there:
// the first start still wins, and the others wait for it to be written.
func createWhole(path string, data []byte) ([]byte, error) {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name()) // gone once linked, or not wanted
	_, err = f.Write(data)    // CreateTemp makes it readable by this user alone
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	err = linkFile(f.Name(), path)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		err = writeNew(path, data)
	}
	if errors.Is(err, fs.ErrExist) {
		return readWritten(path, len(data))
	}
	if err != nil {
		return nil, err
	}
	return data, blob.SyncDir(filepath.Dir(path))
}

// writeNew writes data to a file made at path, unless one is there.
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// readWritten reads a file another process made, of want bytes: while it
// is shorter it may still be being written (writeNew), and is read again
// a moment later, ten times at most. One that stays short is returned as
// it is, for the caller to refuse.
func readWritten(path string, want int) ([]byte, error) {
	for try := 0; ; try++ {
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) >= want || try == 10 {
			return raw, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// ownTempFolder gives the server a temporary folder of its own, in the
// data directory, where the system would give it none it can write to:
// Windows finds the temporary folder in the environment alone (TMP, TEMP,
// then USERPROFILE), and without them falls back to the Windows folder,
// which a person may not write in. Backups, imports and pictures need one.
// Elsewhere the system's own (/tmp) is always there.
func (o *Options) ownTempFolder() error {
	if runtime.GOOS != "windows" || os.Getenv("TMP") != "" || os.Getenv("TEMP") != "" || os.Getenv("USERPROFILE") != "" {
		return nil
	}
	dir := filepath.Join(o.Data, "tmp")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	return os.Setenv("TMP", dir)
}

// Serve runs the server until it is told to stop.
func Serve(args []string, version string) int {
	if refusedInRun("serve") {
		return 2
	}
	run := &serveRun{}
	run.parse(args)
	o := &run.o
	if (run.flags.tlsCert == "") != (run.flags.tlsKey == "") {
		fmt.Fprintln(os.Stderr, "--tls-cert and --tls-key go together")
		return 1
	}
	if run.https() && o.Listen == ":4780" {
		o.Listen = ":443" // the usual place for HTTPS, unless told otherwise
	}

	var handler slog.Handler = slog.NewTextHandler(os.Stderr, nil)
	if run.flags.jsonLog {
		handler = slog.NewJSONHandler(os.Stderr, nil)
	}
	log := slog.New(handler)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Standard input has one reader: the app key is its first line, and
	// what comes after it is only waited through for its end.
	input := bufio.NewReader(os.Stdin)
	var appKey string
	if run.flags.appKeyStdin {
		// The key sets the install up and signs its owner in: nothing off
		// this computer may reach a server that takes it.
		if !onThisComputer(o.Listen) {
			log.Error("cannot start", "err", fmt.Errorf("--app-key-stdin: --listen %s is not an address on this computer only (127.0.0.1, ::1 or localhost)", o.Listen))
			return 1
		}
		key, err := readAppKey(input)
		if err != nil {
			log.Error("cannot start", "err", err)
			return 1
		}
		appKey = key
	}
	if run.flags.stopOnStdinClose {
		// Detached: a read of standard input cannot be called off, so this
		// ends when the input closes or the process does.
		go func() {
			_, _ = io.Copy(io.Discard, input) // what is sent is not read; only its end counts
			stop()
		}()
	}
	// One server per data directory: a second one, or an upgrade being
	// undone, must not run beside it. Several servers may share a Postgres
	// database; each has its own directory or none to guard.
	// The agents are held by a server on SQLite, or one on Postgres told
	// to (--run-agents): their folder, <data>/agents, is this machine's,
	// so the data folder is locked for them on Postgres too.
	canHold := (!strings.HasPrefix(o.DB, "postgres") || run.flags.runAgents) && !agentsOff
	if canHold || !strings.HasPrefix(o.DB, "postgres") {
		release, err := lockData(o.Data)
		if err != nil {
			log.Error("cannot start", "err", err)
			return 1
		}
		defer release()
	}
	if err := o.ownTempFolder(); err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	st, sealer, err := o.Open(ctx)
	if err != nil {
		log.Error("cannot start", "err", err)
		if errors.Is(err, store.ErrOldDatabase) {
			return exitOldData
		}
		return 1
	}
	defer st.Close()

	o.BaseURL = strings.TrimRight(run.baseURL(), "/")
	privateNets, err := networks(run.flags.privateNets)
	if err != nil {
		log.Error("cannot start", "err", fmt.Errorf("--allow-private-networks: %w", err))
		return 1
	}
	proxies, err := networks(run.flags.trustedProxies)
	if err != nil {
		log.Error("cannot start", "err", fmt.Errorf("--trusted-proxies: %w", err))
		return 1
	}
	pass, err := passList(run.flags.passEnv)
	if err != nil {
		log.Error("cannot start", "err", fmt.Errorf("--agents-pass-env: %w", err))
		return 1
	}
	files, err := blob.NewDisk(filepath.Join(o.Data, "files"))
	if err != nil {
		log.Error("file storage", "err", err)
		return 1
	}
	var ag *agents
	cfg := server.Config{DataDir: o.Data, BaseURL: o.BaseURL, LocalURL: "http://" + run.localAddress(), Version: version, Log: log,
		PrivateNetworks: privateNets, TrustedProxies: proxies, AppKey: appKey, AgentsPassEnv: pass}
	if canHold {
		if ag, err = run.newAgents(log, appKey, pass); err != nil {
			log.Error("cannot start", "err", err)
			return 1
		}
		cfg.Agents = ag
	} else {
		cfg.Agents = server.NoAgents()
	}
	srv := server.New(ctx, cfg, st, files, sealer)
	if web := WebHandler(); web != nil {
		srv.SetWeb(web)
	}
	// The background work ends with ctx; ran says it has, so the store is
	// not closed under it.
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		srv.Run(ctx)
	}()

	hs := httpServer(o.Listen, srv.Handler())
	errc := make(chan error, 3)
	if err := run.listen(hs, errc); err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	if run.https() {
		// A plain door for the server itself (pictures of pages, health
		// checks on the machine); nothing outside can reach it.
		ls := httpServer(run.flags.localListen, srv.Handler())
		go func() { errc <- ls.ListenAndServe() }()
		defer func() {
			if err := ls.Close(); err != nil {
				log.Warn("the local listener did not close", "err", err)
			}
		}()
	}
	if ag != nil {
		ag.e = srv.Engine()
		go ag.run(ctx)
	}
	log.Info("quadit is running", "version", version, "listen", o.Listen, "https", run.https(), "url", o.BaseURL, "database", st.Dialect(), "files", files.Kind())
	code := 0
	select {
	case err := <-errc:
		log.Error("server stopped", "err", err)
		code = 1
	case <-ctx.Done():
	}
	log.Info("shutting down")
	stop() // ends the background work, if a listener failure brought us here
	srv.Stop()
	// The agents first: admission closed and every claim stopped with
	// ctx, their last writes within the one deadline (3.1).
	if ag != nil && !ag.wait() {
		log.Warn("the agents did not stop in time; what they did not record is ended by the next start's pass")
	}
	// ctx is done by now: the time to finish is counted on one that is not.
	shut, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := hs.Shutdown(shut); err != nil {
		log.Warn("requests were cut off", "err", err)
	}
	select {
	case <-ran:
	case <-shut.Done():
		log.Warn("background work (deliveries, jobs, syncs) did not end in time; the database closes under it, and what it did not record is done again on the next start")
	}
	return code
}

// serveFlags are what quadit serve is told beside the Options: logging,
// and how it serves HTTPS.
type serveFlags struct {
	jsonLog         bool
	tlsCert, tlsKey string
	tlsDomain       string // with Let's Encrypt (or another ACME authority)
	acmeDir, acmeCA string
	acmeHTTP        string // where the plain-HTTP side of ACME listens
	localListen     string // with HTTPS on: the server's own plain address
	privateNets     string // the private networks users' addresses may reach, as written
	trustedProxies  string // the proxies whose X-Forwarded-For is believed, as written
	passEnv         string // the variables the agents' programs are passed beyond their own, as written
	// Shut down when standard input closes: the program that started the
	// server (the desktop app) holds it open while it wants the server, so
	// the server ends with that program however it ends.
	stopOnStdinClose bool
	// Read the key of the app that runs the server from the first line of
	// standard input (readAppKey): a request that carries it is that app,
	// which sets the install up and signs its owner in (server.Config.AppKey).
	appKeyStdin bool
	// runAgents: a server on Postgres may hold the install's agents (one
	// on SQLite always may).
	runAgents bool
}

// serveRun is what one quadit serve was told: the Options and its own flags.
type serveRun struct {
	o     Options
	flags serveFlags
}

// https reports whether the server serves HTTPS: with a certificate given,
// or with one from an ACME authority.
func (run *serveRun) https() bool {
	return run.flags.tlsDomain != "" || run.flags.tlsCert != ""
}

// The servers' limits: how long a request's headers may take to arrive,
// how long a connection may wait for its next request, how long the server
// has to finish what it is doing when told to stop, and how long a request
// to an ACME authority may take.
const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 5 * time.Second
	acmeTimeout       = 30 * time.Second
)

// httpServer serves h at addr, letting go of a connection that is slow to
// send its headers or idle between requests, so that open connections
// alone cannot use up the server's. A request's body and answer have no
// limit: uploads, downloads and the feed's stream take as long as they do.
func httpServer(addr string, h http.Handler) *http.Server {
	return &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: readHeaderTimeout, IdleTimeout: idleTimeout}
}

// parse reads quadit serve's flags, each of which but --stop-on-stdin-close
// and --app-key-stdin can also come from the environment. Those are for the
// program that starts the server, never inherited.
func (run *serveRun) parse(args []string) {
	o, f := &run.o, &run.flags
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	o.registerFlags(fs)
	fs.StringVar(&o.Listen, "listen", envOr("QUADIT_LISTEN", ":4780"), "address to listen on (QUADIT_LISTEN)")
	fs.StringVar(&o.BaseURL, "url", envOr("QUADIT_BASE_URL", ""), "the address people use to reach the server, e.g. https://quadit.example.com (QUADIT_BASE_URL)")
	fs.BoolVar(&f.jsonLog, "log-json", envOr("QUADIT_LOG", "") == "json", "write logs as JSON (QUADIT_LOG=json)")
	fs.StringVar(&f.tlsCert, "tls-cert", envOr("QUADIT_TLS_CERT", ""), "serve HTTPS with this certificate file (QUADIT_TLS_CERT), with --tls-key")
	fs.StringVar(&f.tlsKey, "tls-key", envOr("QUADIT_TLS_KEY", ""), "the certificate's private key file (QUADIT_TLS_KEY)")
	fs.StringVar(&f.tlsDomain, "tls-domain", envOr("QUADIT_TLS_DOMAIN", ""), "serve HTTPS for this name with a free certificate from Let's Encrypt, got and renewed by itself; needs ports 443 and 80 reachable (QUADIT_TLS_DOMAIN)")
	fs.StringVar(&f.acmeDir, "acme-directory", envOr("QUADIT_ACME_DIRECTORY", ""), "with --tls-domain: another certificate authority that speaks ACME (a company's own, or a test one); default Let's Encrypt (QUADIT_ACME_DIRECTORY)")
	fs.StringVar(&f.acmeCA, "acme-ca", envOr("QUADIT_ACME_CA", ""), "a PEM file to trust when talking to that authority, when its own certificate is not publicly trusted (QUADIT_ACME_CA)")
	fs.StringVar(&f.acmeHTTP, "acme-http-listen", envOr("QUADIT_ACME_HTTP_LISTEN", ":80"), "with --tls-domain: where the plain-HTTP side listens, which answers the authority's checks and sends everyone else to HTTPS (QUADIT_ACME_HTTP_LISTEN)")
	fs.StringVar(&f.localListen, "local-listen", envOr("QUADIT_LOCAL_LISTEN", "127.0.0.1:4781"), "with HTTPS on: a plain address on this machine only, for the server's own use (QUADIT_LOCAL_LISTEN)")
	fs.StringVar(&f.privateNets, "allow-private-networks", envOr("QUADIT_ALLOW_PRIVATE_NETWORKS", ""), "networks off the public internet that webhooks, push, the vault, imports and GitHub integrations may reach, e.g. 192.168.1.0/24,10.0.0.5; default none (QUADIT_ALLOW_PRIVATE_NETWORKS)")
	fs.StringVar(&f.trustedProxies, "trusted-proxies", envOr("QUADIT_TRUSTED_PROXIES", "127.0.0.1,::1"), "the reverse proxies in front of the server, whose X-Forwarded-For says who the caller is: addresses or networks; empty trusts none (QUADIT_TRUSTED_PROXIES)")
	fs.BoolVar(&f.stopOnStdinClose, "stop-on-stdin-close", false, "shut down when standard input closes: for a program that starts the server and holds its input open while it wants it running")
	fs.BoolVar(&f.appKeyStdin, "app-key-stdin", false, "read a key from the first line of standard input before listening: a request that carries it in X-Quadit-App-Key is the desktop app that runs this server, which sets the install up and signs its owner in; --listen must then be on this computer only (127.0.0.1, ::1 or localhost)")
	fs.StringVar(&f.passEnv, "agents-pass-env", envOr("QUADIT_AGENTS_PASS_ENV", ""), "variables of this server's environment the agents' programs are given beyond their own, such as a cloud's sign-in for Bedrock or Vertex: names between commas, NAME* for those starting so (QUADIT_AGENTS_PASS_ENV)")
	fs.BoolVar(&f.runAgents, "run-agents", envOr("QUADIT_RUN_AGENTS", "") == "true", "on Postgres: this server may run the install's agents, on this machine, with its data folder (QUADIT_RUN_AGENTS=true); one on SQLite always may")
	o.parseFlags(fs, args)
}

// newAgents is the agents' part of this server: the runner's needs, with
// runs reaching the server at its loopback address.
func (run *serveRun) newAgents(log *slog.Logger, appKey string, pass []string) (*agents, error) {
	secret, err := run.o.existingSecret()
	if err != nil {
		return nil, err
	}
	deps, err := runnerDeps(&run.o, "http://"+run.localAddress(), appKey, secret, pass)
	if err != nil {
		return nil, err
	}
	return newAgents(log, run.o.Data, deps)
}

// appKeyBytes is the least randomness an app key carries, in bytes.
const appKeyBytes = 32

// readAppKey reads the app key, the first line of standard input: base64url
// of at least appKeyBytes bytes. A key that is missing or shorter is an
// error, which never shows the key.
func readAppKey(input *bufio.Reader) (string, error) {
	line, err := input.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("--app-key-stdin: reading standard input: %w", err)
	}
	key := strings.TrimRight(line, "\r\n")
	if key == "" {
		return "", errors.New("--app-key-stdin: standard input gave no key")
	}
	if raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(key, "=")); err != nil || len(raw) < appKeyBytes {
		return "", fmt.Errorf("--app-key-stdin: the key on standard input is not base64url of at least %d bytes", appKeyBytes)
	}
	return key, nil
}

// onThisComputer reports whether a listen address is reachable from this
// computer only: a loopback address (127.0.0.0/8, ::1) or localhost. An
// empty host (":4780") is every address the computer has.
func onThisComputer(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

// networks reads a list of networks (10.0.0.0/8) and single addresses
// (192.168.1.20, ::1), split by commas or spaces, as a flag gives it. Any
// item that does not read is an error: a network left out quietly would be
// a setting that does not do what it says.
func networks(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		if p, err := netip.ParsePrefix(item); err == nil {
			out = append(out, p.Masked())
			continue
		}
		addr, err := netip.ParseAddr(item)
		if err != nil {
			return nil, fmt.Errorf("%q is neither a network (10.0.0.0/8) nor an address (10.0.0.5)", item)
		}
		out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return out, nil
}

// baseURL is the address people reach the server at: the one it was
// given, or one made from where it listens.
func (run *serveRun) baseURL() string {
	if run.o.BaseURL != "" {
		return run.o.BaseURL
	}
	host := run.o.Listen
	if strings.HasPrefix(host, ":") {
		host = "localhost" + host
	}
	switch {
	case run.flags.tlsDomain != "":
		return "https://" + run.flags.tlsDomain
	case run.https():
		return "https://" + host
	}
	return "http://" + host
}

// localAddress is where the server reaches itself without TLS, on this
// machine only.
func (run *serveRun) localAddress() string {
	if run.https() {
		return run.flags.localListen
	}
	if strings.HasPrefix(run.o.Listen, ":") {
		return "127.0.0.1" + run.o.Listen
	}
	return run.o.Listen
}

// listen starts the listeners for how the server serves: plain HTTP, HTTPS
// with a certificate given, or HTTPS with certificates from an ACME
// authority. Each sends its end to errc.
func (run *serveRun) listen(hs *http.Server, errc chan<- error) error {
	switch {
	case run.flags.tlsDomain != "":
		m, err := run.certManager()
		if err != nil {
			return err
		}
		hs.TLSConfig = m.TLSConfig()
		go func() { errc <- hs.ListenAndServeTLS("", "") }()
		go func() {
			errc <- httpServer(run.flags.acmeHTTP, m.HTTPHandler(nil)).ListenAndServe()
		}()
	case run.https():
		hs.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		go func() { errc <- hs.ListenAndServeTLS(run.flags.tlsCert, run.flags.tlsKey) }()
	default:
		go func() { errc <- hs.ListenAndServe() }()
	}
	return nil
}

// certManager gets certificates from Let's Encrypt, or the authority named
// with --acme-directory, keeps them in the data directory and renews them as
// they age. Port 80 answers its checks and sends everyone else to HTTPS.
func (run *serveRun) certManager() (*autocert.Manager, error) {
	f := run.flags
	m := &autocert.Manager{Prompt: autocert.AcceptTOS, HostPolicy: autocert.HostWhitelist(strings.Split(f.tlsDomain, ",")...),
		Cache: autocert.DirCache(filepath.Join(run.o.Data, "certs"))}
	if f.acmeDir == "" {
		return m, nil
	}
	client := &acme.Client{DirectoryURL: f.acmeDir}
	if f.acmeCA != "" {
		pem, err := os.ReadFile(f.acmeCA)
		if err != nil {
			return nil, fmt.Errorf("--acme-ca: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("--acme-ca: %s holds no certificate", f.acmeCA)
		}
		client.HTTPClient = &http.Client{Timeout: acmeTimeout, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	}
	m.Client = client
	return m, nil
}

// OpenFiles returns the file store the install is set to use: what the
// "files" setting says, read from the environment or the database, with the
// local disk as the place old files may still be.
func OpenFiles(ctx context.Context, st store.Store, sealer *auth.Sealer, dataDir string) (blob.Store, error) {
	disk, err := blob.NewDisk(filepath.Join(dataDir, "files"))
	if err != nil {
		return nil, err
	}
	cfg, err := server.FilesConfig(ctx, st, sealer, slog.Default())
	if err != nil {
		return nil, err
	}
	if cfg.Kind == "" || cfg.Kind == "disk" {
		return disk, nil
	}
	cloud, err := blob.Open(ctx, cfg, dataDir)
	if err != nil {
		return nil, err
	}
	return blob.Layered{Primary: cloud, Old: disk}, nil
}

// adminHelp is the help of quadit admin.
const adminHelp = `quadit admin: commands run on the server's machine

  quadit admin setup --name N --email E --password P --workspace W
        make the first person and workspace without the web page
  quadit admin reset-password EMAIL
        set a new random password and print it (for installs with no mail)
  quadit admin token [--secrets] WORKSPACE @HANDLE [NAME]
        issue an API token for a member and print it once
  quadit admin make-admin EMAIL
        let a person run the install

all take --data and --db like "quadit serve".
`

// Admin runs a command against the database directly.
func Admin(args []string, _ string) int {
	if refusedInRun("admin") {
		return 2
	}
	if len(args) == 0 {
		fmt.Print(adminHelp)
		return 0
	}
	run := &adminRun{}
	fs := flag.NewFlagSet("admin "+args[0], flag.ExitOnError)
	run.o.registerFlags(fs)
	fs.StringVar(&run.name, "name", "", "the person's name")
	fs.StringVar(&run.email, "email", "", "the person's email")
	fs.StringVar(&run.password, "password", "", "the person's password")
	fs.StringVar(&run.workspace, "workspace", "", "the workspace's name")
	fs.BoolVar(&run.forSecrets, "secrets", false, "token: for a companion, which may receive secrets marked for an environment")
	var flags []string
	run.pos, flags = splitAdminArgs(args[1:])
	run.o.parseFlags(fs, flags)
	run.ctx = context.Background()
	st, _, err := run.o.Open(run.ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer st.Close()
	run.st = st
	command, ok := adminCommands[args[0]]
	if !ok {
		fmt.Print(adminHelp)
		return 2
	}
	if err := command(run); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// adminRun is one run of quadit admin: the database, and what the command
// was given. Being one run, it holds the run's context.
type adminRun struct {
	ctx context.Context
	o   Options
	st  store.Store
	pos []string // the arguments that are not flags

	name, email, password, workspace string
	forSecrets                       bool
}

// adminCommands are the subcommands of quadit admin, by name.
var adminCommands = map[string]func(run *adminRun) error{
	"setup":          (*adminRun).setup,
	"reset-password": (*adminRun).resetPassword,
	"make-admin":     (*adminRun).makeAdmin,
	"token":          (*adminRun).token,
}

// splitAdminArgs parts the flags from the positional arguments: flags may
// come before or after them.
func splitAdminArgs(args []string) (pos, flags []string) {
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			pos = append(pos, args[i])
			continue
		}
		flags = append(flags, args[i])
		if strings.TrimLeft(args[i], "-") == "secrets" {
			continue // a switch: it takes no value
		}
		if !strings.Contains(args[i], "=") && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return pos, flags
}

// person finds the person with an email address.
func (run *adminRun) person(addr string) (core.User, error) {
	var u core.User
	there, err := store.Find(run.ctx, run.st, &u, store.Eq("email", strings.ToLower(addr)), store.Live)
	if err != nil {
		return u, err
	}
	if !there {
		return u, fmt.Errorf("no person with the email %s", addr)
	}
	return u, nil
}

// setup makes the first person and workspace, with the sample tasks, as
// the set-up page does: the person, their password and the workspace are
// written together.
func (run *adminRun) setup() error {
	ctx, st := run.ctx, run.st
	if strings.TrimSpace(run.email) == "" {
		return errors.New("--email is required: the person signs in with it")
	}
	if err := auth.CheckPasswordRules(run.password); err != nil {
		return err
	}
	hash, err := auth.HashPassword(run.password)
	if err != nil {
		return err
	}
	eng := engine.New(st, nil) // a new workspace and its owner hold no secret to seal
	slug := strings.ToLower(strings.Join(strings.Fields(run.workspace), "-"))
	ws, owner, err := eng.Bootstrap(ctx, engine.BootstrapArgs{OwnerName: run.name, OwnerEmail: run.email, WorkspaceSlug: slug, WorkspaceName: run.workspace,
		Install: true, Also: func(ctx context.Context, db store.DB, owner core.User) error {
			_, err := db.Update(ctx, "users", map[string]any{"password_hash": hash}, store.Eq("id", owner.ID))
			return err
		}})
	if err != nil {
		return err
	}
	fmt.Printf("workspace %s is ready; sign in as %s\n", ws.Slug, owner.Email)
	return nil
}

// resetPassword sets a new random password, turns two-step verification
// off and signs every session out.
func (run *adminRun) resetPassword() error {
	ctx, st := run.ctx, run.st
	if len(run.pos) != 1 {
		return errors.New("usage: quadit admin reset-password EMAIL")
	}
	u, err := run.person(run.pos[0])
	if err != nil {
		return err
	}
	pw := auth.Random(12)
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return err
	}
	if _, err := st.Update(ctx, "users", map[string]any{"password_hash": hash, "totp_secret": "", "totp_at": 0}, store.Eq("id", u.ID)); err != nil {
		return err
	}
	if _, err := st.Update(ctx, "sessions", map[string]any{"revoked_at": time.Now().UnixMilli()}, store.Eq("user_id", u.ID), store.Null("revoked_at")); err != nil {
		return err
	}
	shellAudit(ctx, st, shellAction{action: "password.reset_from_shell", targetType: "user", targetID: u.ID, data: map[string]string{"email": u.Email}})
	fmt.Printf("new password for %s: %s\nTwo-step verification was turned off and every session signed out.\n", u.Email, pw)
	return nil
}

// makeAdmin lets a person run the install.
func (run *adminRun) makeAdmin() error {
	if len(run.pos) != 1 {
		return errors.New("usage: quadit admin make-admin EMAIL")
	}
	u, err := run.person(run.pos[0])
	if err != nil {
		return err
	}
	if _, err := run.st.Update(run.ctx, "users", map[string]any{"is_admin": true}, store.Eq("id", u.ID)); err != nil {
		return err
	}
	shellAudit(run.ctx, run.st, shellAction{action: "user.made_install_admin", targetType: "user", targetID: u.ID, data: map[string]string{"email": u.Email}})
	fmt.Printf("%s can now run the install\n", u.Email)
	return nil
}

// token issues an API token for a member and prints it, once.
func (run *adminRun) token() error {
	ctx, st, pos := run.ctx, run.st, run.pos
	if len(pos) < 2 {
		return errors.New("usage: quadit admin token [--secrets] WORKSPACE @HANDLE [NAME]")
	}
	var ws core.Workspace
	there, err := store.Find(ctx, st, &ws, store.Eq("slug", pos[0]), store.Live)
	if err != nil {
		return err
	}
	if !there {
		return fmt.Errorf("no workspace %s", pos[0])
	}
	var m core.Member
	if there, err = store.Find(ctx, st.In(ws.ID), &m, store.Eq("handle", strings.TrimPrefix(pos[1], "@")), store.Null("removed_at")); err != nil {
		return err
	}
	if !there {
		return fmt.Errorf("no member %s in %s", pos[1], ws.Slug)
	}
	token, prefix := auth.NewAPIToken()
	label, scopes := "issued from the shell", ""
	if run.forSecrets {
		scopes = "secrets"
	}
	if len(pos) > 2 {
		label = strings.Join(pos[2:], " ")
	}
	t := core.APIToken{ID: id.New(), WorkspaceID: ws.ID, UserID: m.UserID, Name: label, TokenHash: auth.Hash(token), Prefix: prefix,
		Scopes: scopes, Kind: core.TokenAPI, CreatedBy: m.UserID, CreatedAt: time.Now().UnixMilli()}
	if err := st.Insert(ctx, t); err != nil {
		return err
	}
	shellAudit(ctx, st, shellAction{workspaceID: ws.ID, action: "token.created", targetType: "token", targetID: t.ID, data: map[string]string{"for": m.Handle, "scopes": scopes, "name": label}})
	fmt.Println(token)
	return nil
}

// shellAction is one thing done from the server's own shell, as the audit
// log records it.
type shellAction struct {
	workspaceID          string // empty: the install as a whole
	action               string
	targetType, targetID string
	data                 any
}

// shellAudit writes what was done from the server's own shell to the audit
// log. Nobody is signed in there, so the entry says where it came from.
func shellAudit(ctx context.Context, st store.Store, a shellAction) {
	e := core.AuditEntry{ID: id.New(), At: time.Now().UnixMilli(), WorkspaceID: a.workspaceID, ActorName: "server shell",
		Action: a.action, TargetType: a.targetType, TargetID: a.targetID}
	if u, err := user.Current(); err == nil && u.Username != "" {
		e.ActorName = "server shell (" + u.Username + ")"
	}
	if a.data != nil {
		e.Data = plainjson.Marshal(a.data)
	}
	if err := st.Insert(ctx, e); err != nil {
		fmt.Fprintln(os.Stderr, "audit log:", err)
	}
}
