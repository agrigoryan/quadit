package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/agrigoryan/quadit/internal/runner/agent"
)

// TestTheAgentsPassListReachesAProgram: --agents-pass-env (or
// QUADIT_AGENTS_PASS_ENV) is the runner's pass list: a cloud's variable it
// names reaches a program's environment, one it does not name never does;
// a name that is none refuses the start.
func TestTheAgentsPassListReachesAProgram(t *testing.T) {
	serverEnv := []string{"AWS_PROFILE=bedrock", "AWS_SECRET_ACCESS_KEY=secret", "VERTEX_REGION_CLAUDE=us-east5", "GOOGLE_CLOUD_PROJECT=p"}
	for _, how := range []string{"flag", "env"} {
		run := &serveRun{}
		if how == "flag" {
			run.parse([]string{"--agents-pass-env", "AWS_PROFILE, VERTEX_REGION_*"})
		} else {
			t.Setenv("QUADIT_AGENTS_PASS_ENV", "AWS_PROFILE,VERTEX_REGION_*")
			run.parse(nil)
		}
		pass, err := passList(run.flags.passEnv)
		if err != nil {
			t.Fatal(err)
		}
		deps, err := runnerDeps(&Options{Data: t.TempDir()}, "http://127.0.0.1:1", "", nil, pass)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, kv := range agent.ProgramEnv(agent.ClaudeCode{}, serverEnv, deps.PassEnv, "", nil) {
			got = append(got, strings.SplitN(kv, "=", 2)[0])
		}
		for _, name := range []string{"AWS_PROFILE", "VERTEX_REGION_CLAUDE"} {
			if !slices.Contains(got, name) {
				t.Errorf("%s: %s named, not passed: %v", how, name, got)
			}
		}
		for _, name := range []string{"AWS_SECRET_ACCESS_KEY", "GOOGLE_CLOUD_PROJECT"} {
			if slices.Contains(got, name) {
				t.Errorf("%s: %s not named, passed: %v", how, name, got)
			}
		}
	}
	for _, bad := range []string{"AWS PROFILE", "*", "AWS_*_KEY", "1AWS"} {
		if _, err := passList(bad); err == nil {
			t.Errorf("%q taken as a pass list", bad)
		}
	}
}
