// Package fakeagent is a stand-in, for tests, for the agent programs the
// runner starts: Claude Code, Codex and Antigravity. A test binary whose TestMain calls
// Main first becomes one when the environment says which (FAKEAGENT), so
// a test gives the runner its own binary as the program's path.
//
// It answers --version, the sign-in checks (`auth status`, `login
// status`, `login --status`) and the question which models it offers
// (models.go) at once. Any other start is a talk on standard input and output
// in the program's own protocol (talk.go): it waits for its prompt,
// records what it was started with (FAKEAGENT_RECORD), and plays a script
// (FAKEAGENT_SCRIPTS): the Nth start plays the Nth script, the last one
// again past the end. Scripts print the programs' output formats, so the
// runner reads the fake as it reads the real programs; as Codex or
// Antigravity, what its server answers by itself is answered.
//
// The environment it reads:
//
//	FAKEAGENT          claude, codex or agy: which program to be; or sleep: a
//	                   program that sleeps ten minutes (sleeper), which is
//	                   what a script's child is. Unset, a binary started by
//	                   the name of one of them (a link to it) is that one
//	FAKEAGENT_SCRIPTS  a JSON file: a list of scripts, each a list of steps
//	FAKEAGENT_RECORD   a file each start appends one JSON line to (Record),
//	                   each grandchild it starts one more ({"child": pid}), and
//	                   each SIGINT it passes over one more ({"signal": …})
//	FAKEAGENT_SIGNIN   when set, the program is signed in only while this
//	                   file exists
//	                   file exists; its own sign-in makes it
//	FAKEAGENT_BROWSER  when set, its own sign-in waits until this file exists,
//	                   as one waits for a person in their browser (writing
//	                   FILE.waiting, with its environment, meanwhile)
//	FAKEAGENT_MODEL    the model Codex says it works with, gpt-x unset
//	FAKEAGENT_MODELS   a file of its answers to the question which models it
//	                   offers, a line each, in place of the made-up ones
//	FAKEAGENT_PLAN     a file of its answer to the question how much of its
//	                   plan is used, in place of the made-up one
//	FAKEAGENT_VERSION_GATE  when set, --version waits while this file exists
//	                   (writing FILE.waiting meanwhile)
package fakeagent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Versions are what --version prints.
const (
	claudeVersion = "2.1.348 (Claude Code)"
	codexVersion  = "codex-cli 0.177.1"
	agyVersion    = "1.6.5"
)

// Step is one step of a script; one field is set.
type Step struct {
	Out         string   `json:"out,omitempty"`          // a line to standard output; {session}, {token}, {token_escaped} (each character a \u escape) and {token_escaped_twice} (each escape's backslash escaped again) and {env} (its environment, a variable a line) and {prompt} (Antigravity: the id of the last prompt asked for) filled in
	Err         string   `json:"err,omitempty"`          // a line to standard error
	SleepMS     int      `json:"sleep_ms,omitempty"`     // wait this long
	For         string   `json:"for,omitempty"`          // claude, codex or agy: the step is played only by that program
	WaitFor     string   `json:"wait_for,omitempty"`     // wait until this file is there (a minute at most): a test's barrier
	UntilSignal []string `json:"until_signal,omitempty"` // block until SIGINT or SIGTERM, then print these lines
	Ignore      string   `json:"ignore,omitempty"`       // "SIGINT": ignore it from now on
	Child       bool     `json:"child,omitempty"`        // start a child that sleeps ten minutes (sleeper), holding standard input and output
	Stubborn    bool     `json:"stubborn,omitempty"`     // with Child: the child passes SIGINT and SIGTERM over (only SIGKILL ends it)
	// Escape starts a sleeper (ten minutes) that leaves the program's group
	// for a session of its own, as a daemon does (Unix): "keep" holding
	// every descriptor the program inherited past the three (its locks and
	// its group's hold file), "close" holding none (its environment alone
	// is the program's).
	Escape    string `json:"escape,omitempty"`
	Touch     string `json:"touch,omitempty"`      // make or touch this file ({session} filled in)
	LinesFrom string `json:"lines_from,omitempty"` // print every line of this file but its first, as out does
	Paced     bool   `json:"paced,omitempty"`      // with LinesFrom: each line at its time, as the first line's ms (a recording's) says
	Exit      *int   `json:"exit,omitempty"`       // exit now with this status
	// Quadit runs the quadit command found on PATH with these arguments
	// ({key} is the task's or the chat's key, from the prompt), in the program's
	// environment, and records what it printed and its exit status.
	Quadit []string `json:"quadit,omitempty"`
	// Git runs git in the folder the program works in with these
	// arguments, as an agent commits its work, and records it as Quadit's.
	Git []string `json:"git,omitempty"`
	// Hear waits for the next message given while it works (a minute at
	// most), records it (Record.Heard), and says that it was taken.
	Hear bool `json:"hear,omitempty"`
	// Closed waits until its input is closed (a minute at most), as a
	// program whose work is done does before it ends.
	Closed bool `json:"closed,omitempty"`
}

// Record is what one start was given.
type Record struct {
	Argv  []string          `json:"argv"`
	Dir   string            `json:"dir"`
	Stdin string            `json:"stdin"` // the prompt
	Env   map[string]string `json:"env"`   // QUADIT_*, CLAUDECODE, CLAUDE_CODE_*, ELECTRON_*, the homes, USER, LOGNAME
	PID   int               `json:"pid"`
	// Started is the kernel's start of the process PID, and ChildStarted
	// of Child's: a test signals a pid only when it is still that process.
	Started      string `json:"started,omitempty"`
	ChildStarted string `json:"child_started,omitempty"`
	Start        int    `json:"start"` // which start this was, from 0
	Child        int    `json:"child,omitempty"`
	Signal       string `json:"signal,omitempty"` // a signal it caught and passed over`
	Ready        bool   `json:"ready,omitempty"`  // its handler of a stop is in place (UntilSignal): a test's barrier
	Heard        string `json:"heard,omitempty"`  // a message given while it worked, and taken
	// Ran, Said and Exit are a quadit command a step ran, what it printed
	// and its exit status.
	Ran  []string `json:"ran,omitempty"`
	Said string   `json:"said,omitempty"`
	Exit int      `json:"exit,omitempty"`
}

// sleeper is the FAKEAGENT of a program that sleeps ten minutes and
// exits, as a program's child that outlives what it was started for. It
// is the test binary itself, so it is there on every system.
const sleeper = "sleep"

// stubborn is a sleeper that passes SIGINT and SIGTERM over.
const stubborn = "stubborn"

// startOf is the kernel's start of a process, as the runner reads it.
var startOf func(pid int) (string, error)

// Marker is the variable a test's own children are started with (Mark
// sets it in the test binary's environment): without it, Main does
// nothing, so a FAKEAGENT left in the shell that runs the tests never
// makes the test binary a fake program.
const Marker = "FAKEAGENT_TEST"

// Mark sets Marker in this process's environment, for what it starts.
func Mark() error { return os.Setenv(Marker, "1") }

// Main acts as the program FAKEAGENT names, and exits; it returns false,
// doing nothing, when FAKEAGENT names none or Marker is not set. start is
// the kernel's start of a process, as the runner reads it: each process
// it records is recorded with it.
func Main(start func(pid int) (string, error)) bool {
	if os.Getenv(Marker) != "1" {
		return false
	}
	startOf = start
	which := os.Getenv("FAKEAGENT")
	if base := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"); which == "" && isProgram(base) {
		which = base
	}
	if isProgram(which) {
		os.Exit(run(which, os.Args[1:]))
	}
	switch which {
	case sleeper:
		ready()
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	case stubborn:
		signal.Ignore(os.Interrupt, syscall.SIGTERM)
		ready() // only once the signals are passed over
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	}
	return false
}

// isProgram says whether name is a program it can be.
func isProgram(name string) bool { return name == "claude" || name == "codex" || name == "agy" }

// asksSignIn says whether args are a program's sign-in check.
func asksSignIn(args []string) bool {
	return len(args) == 2 && (args[0] == "auth" || args[0] == "login") && strings.TrimPrefix(args[1], "--") == "status"
}

// ready tells the program that started a child (fd 3) that the child is
// set up. On Windows, where no file is passed so, nothing is said.
func ready() {
	if runtime.GOOS == "windows" {
		return
	}
	if f := os.NewFile(3, "ready"); f != nil {
		_, _ = f.Write([]byte{1})
		f.Close()
	}
}

// childReady waits, ten seconds at most, for the child to say it is set up.
func childReady(r *os.File) {
	_ = r.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, _ = r.Read(make([]byte, 1))
	r.Close()
}

func run(which string, args []string) int {
	if path := os.Getenv("FAKEAGENT_PROBED"); path != "" && (len(args) == 1 && args[0] == "--version" || asksSignIn(args)) {
		// A test that must know whether the program was probed.
		if f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600); err == nil {
			_, _ = fmt.Fprintln(f, which, strings.Join(args, " "))
			f.Close()
		}
	}
	switch {
	case len(args) == 1 && args[0] == "--version":
		if gate := os.Getenv("FAKEAGENT_VERSION_GATE"); gate != "" {
			// A test holds the version check here: while the gate is there,
			// it waits, and says so beside the gate.
			for {
				if _, err := os.Stat(gate); err != nil {
					break
				}
				_ = os.WriteFile(gate+".waiting", nil, 0o600) // the test's barrier
				time.Sleep(5 * time.Millisecond)
			}
		}
		fmt.Println(map[string]string{"claude": claudeVersion, "codex": codexVersion, "agy": agyVersion}[which])
		return 0
	case asksSignIn(args):
		return signInStatus(which)
	case slices.Equal(args, []string{"login"}), slices.Equal(args, []string{"auth", "login"}):
		return signIn()
	case asksPlan(which, args):
		return sayPlan(which, os.Stdin)
	case asksModels(which, args):
		return sayModels(which, os.Stdin)
	}
	start := claimStart(os.Getenv("FAKEAGENT_SCRIPTS"))
	steps := script(start)
	talk := listen(which, args, os.Stdin)
	prompt, _ := talk.next() // the input closed before one came: recorded empty
	session := talk.session
	dir, _ := os.Getwd()
	record(Record{Argv: args, Dir: dir, Stdin: prompt.text, Env: seenEnv(), PID: os.Getpid(), Started: started(os.Getpid()), Start: start})
	// {token} is the run token the program was given: a test's way to see
	// it is never logged or reported.
	token := os.Getenv("QUADIT_TOKEN")
	var escaped strings.Builder
	for _, c := range token {
		fmt.Fprintf(&escaped, `\u%04x`, c)
	}
	// What goes into a JSON line goes in as a JSON string's content (a
	// Windows folder's backslashes escaped); what goes on standard error
	// or names a file goes in as it is.
	// Escaped twice: each escape's backslash escaped again, so that one
	// reading of the escapes leaves them escaped once.
	twice := strings.ReplaceAll(escaped.String(), `\`, `\\`)
	fill := strings.NewReplacer("{session}", session, "{token}", token, "{token_escaped_twice}", twice, "{token_escaped}", escaped.String(), "{folder}", dir)
	fillJSON := strings.NewReplacer("{session}", inJSON(session), "{token}", inJSON(token),
		"{token_escaped_twice}", twice, "{token_escaped}", escaped.String(), "{folder}", inJSON(dir), "{env}", inJSON(strings.Join(os.Environ(), "\n")))
	ignored := false
	for _, step := range steps {
		if step.For != "" && step.For != which {
			continue
		}
		switch {
		case step.Out != "":
			fmt.Println(strings.ReplaceAll(fillJSON.Replace(step.Out), "{prompt}", talk.prompt()))
		case step.Err != "":
			fmt.Fprintln(os.Stderr, fill.Replace(step.Err))
		case step.SleepMS > 0:
			time.Sleep(time.Duration(step.SleepMS) * time.Millisecond)
		case step.WaitFor != "":
			// A barrier never reached fails the program loudly: the test
			// it was for tests nothing past it.
			for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(step.WaitFor); err == nil {
					break
				}
				if time.Now().After(deadline) {
					fail("the barrier " + step.WaitFor + " was not reached within a minute")
				}
			}
		case step.UntilSignal != nil:
			signals := []os.Signal{syscall.SIGTERM}
			if !ignored {
				signals = append(signals, os.Interrupt)
			}
			ch := make(chan os.Signal, 1)
			signal.Notify(ch, signals...)
			record(Record{Ready: true, Start: start})
			<-ch
			signal.Stop(ch)
			for _, line := range step.UntilSignal {
				fmt.Println(fillJSON.Replace(line))
			}
		case step.Ignore == "SIGINT":
			// Caught and passed over, not ignored by the system, so each one
			// is recorded: a test's barrier.
			interrupts := make(chan os.Signal, 4)
			signal.Notify(interrupts, os.Interrupt)
			go func() {
				for range interrupts {
					record(Record{Signal: "interrupt", Start: start})
				}
			}()
			ignored = true
		case step.Child:
			self, err := os.Executable()
			if err != nil {
				break
			}
			child := exec.CommandContext(context.Background(), self) // the fake's own main: nothing above it to end it
			child.Env = append(os.Environ(), "FAKEAGENT="+sleeper)
			if step.Stubborn {
				child.Env = append(os.Environ(), "FAKEAGENT="+stubborn)
			}
			child.Stdin, child.Stdout = os.Stdin, os.Stdout
			var readyRead *os.File
			if runtime.GOOS != "windows" { // no file but the three is passed on Windows
				r, w, err := os.Pipe()
				if err != nil {
					break
				}
				readyRead, child.ExtraFiles = r, []*os.File{w}
			}
			err = child.Start()
			for _, w := range child.ExtraFiles {
				w.Close()
			}
			if err == nil {
				if readyRead != nil {
					childReady(readyRead) // the record says a child set up, not one starting
				}
				record(Record{Child: child.Process.Pid, ChildStarted: started(child.Process.Pid), Start: start})
			} else if readyRead != nil {
				readyRead.Close()
			}
		case step.Escape != "":
			self, err := os.Executable()
			if err != nil {
				break
			}
			child := exec.CommandContext(context.Background(), self)
			child.Env = append(os.Environ(), "FAKEAGENT="+sleeper)
			if err := escape(child, step.Escape == "keep"); err == nil {
				record(Record{Child: child.Process.Pid, ChildStarted: started(child.Process.Pid), Start: start})
			}
		case step.Touch != "":
			path := fill.Replace(step.Touch)
			if f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600); err == nil {
				_, _ = f.WriteString("{}\n") // the file's size changes with each touch
				f.Close()
			}
		case step.LinesFrom != "":
			printLines(step.LinesFrom, step.Paced, fillJSON)
		case step.Quadit != nil:
			args := make([]string, len(step.Quadit))
			for i, a := range step.Quadit {
				args[i] = strings.ReplaceAll(a, "{key}", keyOf(prompt.text))
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			cmd := exec.CommandContext(ctx, "quadit", args...)
			cmd.Env = withoutFake(os.Environ())
			said, err := cmd.CombinedOutput()
			cancel()
			exit := 0
			if err != nil {
				exit = -1
				if cmd.ProcessState != nil {
					exit = cmd.ProcessState.ExitCode()
				}
			}
			record(Record{Ran: step.Quadit, Said: string(said), Exit: exit, Start: start})
		case step.Git != nil:
			args := append([]string{"-c", "user.name=Agent", "-c", "user.email=agent@example.invalid", "-c", "commit.gpgsign=false"}, step.Git...)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			cmd := exec.CommandContext(ctx, "git", args...)
			cmd.Env = append(withoutFake(os.Environ()), "GIT_CONFIG_GLOBAL="+os.DevNull) // the system's read, as an agent's git does
			said, err := cmd.CombinedOutput()
			cancel()
			exit := 0
			if err != nil {
				exit = -1
				if cmd.ProcessState != nil {
					exit = cmd.ProcessState.ExitCode()
				}
			}
			record(Record{Ran: append([]string{"git"}, step.Git...), Said: string(said), Exit: exit, Start: start})
		case step.Hear:
			g, ok := talk.next()
			if !ok {
				fail("the input was closed with no message given")
			}
			record(Record{Heard: g.text, Start: start})
			talk.took(g)
		case step.Closed:
			for more := true; more; {
				_, more = talk.next()
			}
		case step.Exit != nil:
			return *step.Exit
		}
	}
	return 0
}

// keyIn is the key of a prompt's own task or chat (C-7), where its first
// sentence says it: a folder's name before it may look like one too.
var keyIn = regexp.MustCompile(`(?:for task|started you again on|agent chat) ((?:C|[A-Z][A-Z0-9]{1,9})-[0-9]+)\b`)

func keyOf(prompt string) string {
	if m := keyIn.FindStringSubmatch(prompt); m != nil {
		return m[1]
	}
	return ""
}

// withoutFake is env without what makes a binary a fake program: the
// quadit a step runs is the test binary as quadit.
func withoutFake(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, "FAKEAGENT=") {
			out = append(out, kv)
		}
	}
	return out
}

// claimStart is this start's number: the first n whose mark file it makes.
func claimStart(scripts string) int {
	if scripts == "" {
		return 0
	}
	for n := 0; ; n++ {
		f, err := os.OpenFile(scripts+".start-"+strconv.Itoa(n), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			f.Close()
			return n
		}
		if !os.IsExist(err) {
			return n
		}
	}
}

// script is the script of start n: the Nth, the last one past the end,
// none without scripts.
func script(n int) []Step {
	raw, err := os.ReadFile(os.Getenv("FAKEAGENT_SCRIPTS"))
	if err != nil {
		return nil
	}
	var scripts [][]Step
	if json.Unmarshal(raw, &scripts) != nil || len(scripts) == 0 {
		return nil
	}
	return scripts[min(n, len(scripts)-1)]
}

// seenEnv are the variables of the environment a test checks.
func seenEnv() map[string]string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		if name == "CLAUDECODE" || strings.HasPrefix(name, "CLAUDE_CODE_") || strings.HasPrefix(name, "QUADIT_") || strings.HasPrefix(name, "ELECTRON_") ||
			name == "CLAUDE_CONFIG_DIR" || name == "CODEX_HOME" || name == "USER" || name == "LOGNAME" || name == "HOME" ||
			name == "ANTHROPIC_API_KEY" || name == "OPENAI_API_KEY" || name == "CODEX_API_KEY" || name == "GEMINI_API_KEY" {
			env[name] = value
		}
	}
	return env
}

// record appends one line to FAKEAGENT_RECORD.
// started is the kernel's start of pid, or nothing.
func started(pid int) string {
	if startOf == nil {
		return ""
	}
	s, _ := startOf(pid) // not read: the test kills nothing of it
	return s
}

func record(r Record) {
	path := os.Getenv("FAKEAGENT_RECORD")
	if path == "" {
		return
	}
	raw, _ := json.Marshal(r) // a Record always encodes
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(raw, '\n')) // a record lost shows in the test that reads it
}

// printLines prints every line of a file but its first (a fixture's
// header), filled in.
func printLines(path string, paced bool, fill *strings.Replacer) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 0, 64<<10), 16<<20)
	var head struct {
		MS []int64 `json:"ms"`
	}
	start := time.Now()
	for n := -1; scan.Scan(); n++ {
		if n < 0 {
			_ = json.Unmarshal(scan.Bytes(), &head)
			continue
		}
		if paced && n < len(head.MS) {
			time.Sleep(time.Until(start.Add(time.Duration(head.MS[n]-head.MS[0]) * time.Millisecond)))
		}
		fmt.Println(fill.Replace(scan.Text()))
	}
}

// Records reads what FAKEAGENT_RECORD holds at path.
func Records(path string) []Record {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []Record
	for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		var r Record
		if json.Unmarshal([]byte(line), &r) == nil {
			out = append(out, r)
		}
	}
	return out
}

// inJSON is s as the content of a JSON string.
func inJSON(s string) string {
	raw, _ := json.Marshal(s) // a string always marshals
	return string(raw[1 : len(raw)-1])
}

// signIn is the program's own sign-in, finished by a person in their
// browser: FAKEAGENT_BROWSER made.
func signIn() int {
	if browser := os.Getenv("FAKEAGENT_BROWSER"); browser != "" {
		_ = os.WriteFile(browser+".waiting", []byte(strings.Join(os.Environ(), "\n")), 0o600) // the test's barrier
		for {
			if _, err := os.Stat(browser); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if err := os.WriteFile(os.Getenv("FAKEAGENT_SIGNIN"), nil, 0o600); err != nil {
		return 1
	}
	return 0
}

// signInStatus answers `claude auth status`, `codex login status` and `agy
// login --status` as the programs do (Claude Code's JSON, the others'
// words), with no real account in it: signed in to a plan, or with a key in its environment as Claude Code
// says it (ANTHROPIC_API_KEY); signed out while FAKEAGENT_SIGNIN names a
// file that is not there.
func signInStatus(which string) int {
	if path := os.Getenv("FAKEAGENT_SIGNIN"); path != "" {
		if _, err := os.Stat(path); err != nil {
			fmt.Println(map[string]string{"claude": `{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`, "codex": "Not logged in",
				"agy": "Error: not signed in; run 'agy login' to sign in"}[which])
			return 1
		}
	}
	switch {
	case which == "codex":
		fmt.Println("Logged in using ChatGPT")
	case which == "agy":
		fmt.Println("Signed in as person@example.invalid (Google OAuth).")
	case os.Getenv("ANTHROPIC_API_KEY") != "":
		fmt.Println(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","apiKeySource":"ANTHROPIC_API_KEY"}`)
	default:
		fmt.Println(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max"}`)
	}
	return 0
}
