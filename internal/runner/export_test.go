package runner

// AsQuadit, set by the end-to-end tests' quadit (e2e_quadit_test.go, of
// package runner_test, which may import the command-line client), makes
// the test binary the quadit command when it is started by that name:
// what a program a runner started calls. It reports false otherwise.
var AsQuadit func() bool
