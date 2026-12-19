// Package fakeagent is a stand-in, for tests, for the agent programs the
// runner starts: Claude Code and Codex. A test binary whose TestMain calls
// Main first becomes one when the environment says which (FAKEAGENT), so
// a test gives the runner its own binary as the program's path.
//
// It answers --version and the sign-in checks (`auth status`, `login
// status`) at once. Any other start reads its prompt from standard input,
// records what it was started with (FAKEAGENT_RECORD), and plays a script
// (FAKEAGENT_SCRIPTS): the Nth start plays the Nth script, the last one
// again past the end. Scripts print the programs' output formats, so the
// runner reads the fake as it reads the real programs.
//
// The environment it reads:
//
//	FAKEAGENT          claude or codex: which program to be; or sleep: a
//	                   program that sleeps ten minutes (sleeper), which is
//	                   what a script's child is. Unset, a binary started by
//	                   the name claude or codex (a link to it) is that one
//	FAKEAGENT_SCRIPTS  a JSON file: a list of scripts, each a list of steps
//	FAKEAGENT_RECORD   a file each start appends one JSON line to (Record),
//	                   each grandchild it starts one more ({"child": pid}), and
//	                   each SIGINT it passes over one more ({"signal": …})
//	FAKEAGENT_SIGNIN   when set, the program is signed in only while this
//	                   file exists
//	FAKEAGENT_VERSION_GATE  when set, --version waits while this file exists
//	                   (writing FILE.waiting meanwhile)
package fakeagent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// newThread is the thread id a fresh Codex session says it is ({thread}).
const newThread = "5f0c6a2e-1b7d-4c3e-9a8f-2d4b6e8c0a11"

// Versions are what --version prints.
const (
	claudeVersion = "2.1.331 (Claude Code)"
	codexVersion  = "codex-cli 0.170.0"
)

// Step is one step of a script; one field is set.
type Step struct {
	Out         string   `json:"out,omitempty"`          // a line to standard output; {session}, {thread}, {token}, {token_escaped} (each character a \u escape) and {token_escaped_twice} (each escape's backslash escaped again) and {env} (its environment, a variable a line) filled in
	Err         string   `json:"err,omitempty"`          // a line to standard error
	SleepMS     int      `json:"sleep_ms,omitempty"`     // wait this long
	For         string   `json:"for,omitempty"`          // claude or codex: the step is played only by that program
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
	// ({key} is the task's key, from the prompt), in the program's
	// environment, and records what it printed and its exit status.
	Quadit []string `json:"quadit,omitempty"`
	// Git runs git in the folder the program works in with these
	// arguments, as an agent commits its work, and records it as Quadit's.
	Git []string `json:"git,omitempty"`
	// LeaveStdin, as the first step, leaves the prompt unread: the child a
	// later step starts holds standard input as it is.
	LeaveStdin bool `json:"leave_stdin,omitempty"`
}

// Record is what one start was given.
type Record struct {
	Argv  []string          `json:"argv"`
	Dir   string            `json:"dir"`
	Stdin string            `json:"stdin"`
	Env   map[string]string `json:"env"` // QUADIT_*, CLAUDECODE, CLAUDE_CODE_*, ELECTRON_*, the homes, USER, LOGNAME
	PID   int               `json:"pid"`
	// Started is the kernel's start of the process PID, and ChildStarted
	// of Child's: a test signals a pid only when it is still that process.
	Started      string `json:"started,omitempty"`
	ChildStarted string `json:"child_started,omitempty"`
	Start        int    `json:"start"` // which start this was, from 0
	Child        int    `json:"child,omitempty"`
	Signal       string `json:"signal,omitempty"` // a signal it caught and passed over`
	Ready        bool   `json:"ready,omitempty"`  // its handler of a stop is in place (UntilSignal): a test's barrier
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
	if base := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"); which == "" && (base == "claude" || base == "codex") {
		which = base
	}
	switch which {
	case "claude", "codex":
		os.Exit(run(which, os.Args[1:]))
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
	if path := os.Getenv("FAKEAGENT_PROBED"); path != "" && (len(args) == 1 && args[0] == "--version" || len(args) == 2 && args[1] == "status") {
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
		fmt.Println(map[string]string{"claude": claudeVersion, "codex": codexVersion}[which])
		return 0
	case len(args) == 2 && (args[0] == "auth" || args[0] == "login") && args[1] == "status":
		return signInStatus(which)
	}
	session := sessionOf(which, args)
	if isStreamJSONInput(args) {
		return runStreamJSON(which, args, session)
	}
	start := claimStart(os.Getenv("FAKEAGENT_SCRIPTS"))
	steps := script(start)
	var prompt []byte
	if len(steps) == 0 || !steps[0].LeaveStdin {
		prompt, _ = io.ReadAll(os.Stdin) // a prompt not read is recorded empty
	}
	return playTurn(which, args, session, start, steps, prompt)
}

func isStreamJSONInput(args []string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--input-format" && args[i+1] == "stream-json" {
			return true
		}
	}
	return false
}

func runStreamJSON(which string, args []string, session string) int {
	scan := bufio.NewScanner(os.Stdin)
	scan.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if line == "" {
			continue
		}
		var msg struct {
			Type    string `json:"type"`
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
		}
		prompt := line
		if json.Unmarshal([]byte(line), &msg) == nil && msg.Message.Content != "" {
			prompt = msg.Message.Content
		}
		start := claimStart(os.Getenv("FAKEAGENT_SCRIPTS"))
		steps := script(start)
		code, exited := playTurnStep(which, args, session, start, steps, []byte(prompt))
		if exited {
			return code
		}
	}
	return 0
}

func playTurn(which string, args []string, session string, start int, steps []Step, prompt []byte) int {
	code, _ := playTurnStep(which, args, session, start, steps, prompt)
	return code
}

func playTurnStep(which string, args []string, session string, start int, steps []Step, prompt []byte) (int, bool) {
	dir, _ := os.Getwd()
	env := seenEnv()
	token := env["QUADIT_TOKEN"]
	record(Record{Argv: args, Dir: dir, Stdin: string(prompt), Env: env, PID: os.Getpid(), Started: started(os.Getpid()), Start: start})
	// {token} is the run token the program was given: a test's way to see
	// it is never logged or reported.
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
	fill := strings.NewReplacer("{session}", session, "{thread}", newThread, "{token}", token, "{token_escaped_twice}", twice, "{token_escaped}", escaped.String(), "{folder}", dir)
	fillJSON := strings.NewReplacer("{session}", inJSON(session), "{thread}", inJSON(newThread), "{token}", inJSON(token),
		"{token_escaped_twice}", twice, "{token_escaped}", escaped.String(), "{folder}", inJSON(dir), "{env}", inJSON(strings.Join(os.Environ(), "\n")))
	ignored := false
	for _, step := range steps {
		if step.For != "" && step.For != which {
			continue
		}
		switch {
		case step.Out != "":
			fmt.Println(fillJSON.Replace(step.Out))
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
					fmt.Fprintln(os.Stderr, "fakeagent: the barrier "+step.WaitFor+" was not reached within a minute")
					os.Exit(98)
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
				args[i] = strings.ReplaceAll(a, "{key}", taskKey(string(prompt)))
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
		case step.Exit != nil:
			return *step.Exit, true
		}
	}
	return 0, false
}

// taskKeyIn is the first task key a prompt names.
var taskKeyIn = regexp.MustCompile(`\b[A-Z][A-Z0-9]{1,9}-[0-9]+\b`)

func taskKey(prompt string) string { return taskKeyIn.FindString(prompt) }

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

// sessionOf is the session a start names: Claude Code's --session-id or
// --resume, Codex's resumed id.
func sessionOf(which string, args []string) (session string) {
	for i := range args {
		if (args[i] == "--session-id" || args[i] == "--resume") && i+1 < len(args) {
			session = args[i+1]
		}
	}
	if which == "codex" && len(args) > 2 && args[1] == "resume" && args[len(args)-1] == "-" {
		session = args[len(args)-2]
	}
	return session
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
			name == "ANTHROPIC_API_KEY" || name == "OPENAI_API_KEY" || name == "CODEX_API_KEY" {
			env[name] = value
		}
	}
	if rfPath := env["QUADIT_RUN_FILE"]; rfPath != "" {
		if raw, err := os.ReadFile(rfPath); err == nil {
			var rf struct {
				URL       string `json:"url"`
				Token     string `json:"token"`
				Run       string `json:"run"`
				Workspace string `json:"workspace"`
			}
			if json.Unmarshal(raw, &rf) == nil {
				if rf.Token != "" {
					env["QUADIT_TOKEN"] = rf.Token
				}
				if rf.Run != "" {
					env["QUADIT_RUN"] = rf.Run
				}
				if rf.URL != "" {
					env["QUADIT_URL"] = rf.URL
				}
				if rf.Workspace != "" {
					env["QUADIT_WORKSPACE"] = rf.Workspace
				}
			}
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

// signInStatus answers `claude auth status` and `codex login status` as
// the programs do (Claude Code's JSON, Codex's words), with no account in
// it: signed in to a plan, or with a key in its environment as Claude Code
// says it (ANTHROPIC_API_KEY); signed out while FAKEAGENT_SIGNIN names a
// file that is not there.
func signInStatus(which string) int {
	if path := os.Getenv("FAKEAGENT_SIGNIN"); path != "" {
		if _, err := os.Stat(path); err != nil {
			if which == "claude" {
				fmt.Println(`{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`)
			} else {
				fmt.Println("Not logged in")
			}
			return 1
		}
	}
	switch {
	case which == "codex":
		fmt.Println("Logged in using ChatGPT")
	case os.Getenv("ANTHROPIC_API_KEY") != "":
		fmt.Println(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","apiKeySource":"ANTHROPIC_API_KEY"}`)
	default:
		fmt.Println(`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max"}`)
	}
	return 0
}
