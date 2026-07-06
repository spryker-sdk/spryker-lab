package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"spryker-lab/internal/exec"
)

// execPlanRunnerWithCode returns an execPlanRunner recorder that appends
// every plan's full argv and always reports the given exit code, so tests
// can pin `lab up`'s handling of a failing (non-code-regenerating) exec
// plan such as `console queue:setup`.
func execPlanRunnerWithCode(calls *[][]string, code int) execPlanRunner {
	return func(stdin io.Reader, stdout, stderr io.Writer, p exec.ExecPlan, interactive bool) int {
		*calls = append(*calls, append([]string{}, p.Argv...))
		return code
	}
}

// TestRun_Up_BrokerInit_RunsCurlCallsThenQueueSetup proves the Phase 1f Task
// 1 wiring: after network/front-proxy/stack-up succeed, `lab up` provisions
// the broker (three `docker compose exec -T cli curl` calls, one per
// broker.InitPlan HTTPCall, in order) and then runs `console queue:setup`
// through the 1e exec plumbing (runExecPlan), non-interactively.
func TestRun_Up_BrokerInit_RunsCurlCallsThenQueueSetup(t *testing.T) {
	prevRunCmd, prevExecPlan := runCmd, runExecPlan
	t.Cleanup(func() { runCmd, runExecPlan = prevRunCmd, prevExecPlan })
	var cmdCalls [][]string
	runCmd = fakeRunCmd(&cmdCalls, "")
	var planCalls [][]string
	runExecPlan = execPlanRunnerWithCode(&planCalls, 0)

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	// --no-assets: this test is scoped to the broker-init/queue:setup
	// wiring; the assets first-boot trigger (Task 4) is covered by its own
	// tests elsewhere.
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--no-assets"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}

	// calls[0..2] are network create / front-proxy up / stack up (covered by
	// other tests); calls[3..5] are the three broker-init curl invocations.
	if len(cmdCalls) != 6 {
		t.Fatalf("expected 6 docker invocations (3 stack + 3 broker-init curls), got %d: %v", len(cmdCalls), cmdCalls)
	}
	brokerCalls := cmdCalls[3:]
	wantPathFragments := []string{"/api/vhosts/eu-docker", "/api/users/spryker", "/api/permissions/eu-docker/spryker"}
	for i, frag := range wantPathFragments {
		got := strings.Join(brokerCalls[i], " ")
		if !strings.Contains(got, "compose") || !strings.Contains(got, "exec") || !strings.Contains(got, "-T") || !strings.Contains(got, "cli") || !strings.Contains(got, "curl") {
			t.Errorf("brokerCalls[%d] = %q, want a `docker compose ... exec -T cli curl ...` invocation", i, got)
		}
		if !strings.Contains(got, frag) {
			t.Errorf("brokerCalls[%d] = %q, want it to target %q", i, got, frag)
		}
		if !strings.Contains(got, "spryker:secret") {
			t.Errorf("brokerCalls[%d] = %q, want broker API admin (spryker:secret) basic auth", i, got)
		}
	}

	if len(planCalls) != 1 {
		t.Fatalf("expected exactly 1 exec plan (queue:setup), got %d: %v", len(planCalls), planCalls)
	}
	gotPlan := strings.Join(planCalls[0], " ")
	if !strings.Contains(gotPlan, "console") || !strings.Contains(gotPlan, "queue:setup") {
		t.Errorf("plan = %q, want a `console queue:setup` invocation", gotPlan)
	}
	if !strings.Contains(gotPlan, "-T") {
		t.Errorf("plan = %q, want non-interactive (-T)", gotPlan)
	}
}

// TestRun_Up_NoBrokerInit_SkipsBrokerInitAndQueueSetup proves --no-broker-init
// disables both the mgmt-API provisioning and the queue:setup follow-up,
// leaving only the pre-existing network/front-proxy/stack-up sequence.
func TestRun_Up_NoBrokerInit_SkipsBrokerInitAndQueueSetup(t *testing.T) {
	prevRunCmd, prevExecPlan := runCmd, runExecPlan
	t.Cleanup(func() { runCmd, runExecPlan = prevRunCmd, prevExecPlan })
	var cmdCalls [][]string
	runCmd = fakeRunCmd(&cmdCalls, "")
	var planCalls [][]string
	runExecPlan = execPlanRunnerWithCode(&planCalls, 0)

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--no-broker-init", "--no-assets"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(cmdCalls) != 3 {
		t.Fatalf("expected exactly 3 docker invocations (no broker-init), got %d: %v", len(cmdCalls), cmdCalls)
	}
	if len(planCalls) != 0 {
		t.Fatalf("expected no exec plans (no queue:setup), got %d: %v", len(planCalls), planCalls)
	}
}

// TestRun_Up_BrokerInitCallFails_HardErrorsBeforeQueueSetup proves a failing
// mgmt-API call (e.g. the vhost creation) is a hard error for `up` — it must
// name the failing call and must never fall through to queue:setup, since
// declaring queues against a broker with no vhost/user would only produce a
// second, more confusing failure.
func TestRun_Up_BrokerInitCallFails_HardErrorsBeforeQueueSetup(t *testing.T) {
	prevRunCmd, prevExecPlan := runCmd, runExecPlan
	t.Cleanup(func() { runCmd, runExecPlan = prevRunCmd, prevExecPlan })
	var cmdCalls [][]string
	runCmd = fakeRunCmd(&cmdCalls, "/api/vhosts/")
	var planCalls [][]string
	runExecPlan = execPlanRunnerWithCode(&planCalls, 0)

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp}, &out, &errBuf)
	if code == 0 {
		t.Fatal("expected non-zero exit when a broker-init call fails")
	}
	if !strings.Contains(errBuf.String(), "broker init") || !strings.Contains(errBuf.String(), "create vhost") {
		t.Errorf("expected an error naming broker init + the failing call, got %q", errBuf.String())
	}
	if len(planCalls) != 0 {
		t.Errorf("expected queue:setup to never run after a broker-init failure, got %v", planCalls)
	}
}

// TestRun_Up_QueueSetupFails_HardErrors proves a non-zero exit from
// `console queue:setup` also fails `up` — queues/exchanges never being
// declared makes for a stack that is not usable either.
func TestRun_Up_QueueSetupFails_HardErrors(t *testing.T) {
	prevRunCmd, prevExecPlan := runCmd, runExecPlan
	t.Cleanup(func() { runCmd, runExecPlan = prevRunCmd, prevExecPlan })
	var cmdCalls [][]string
	runCmd = fakeRunCmd(&cmdCalls, "")
	var planCalls [][]string
	runExecPlan = execPlanRunnerWithCode(&planCalls, 1)

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp}, &out, &errBuf)
	if code == 0 {
		t.Fatal("expected non-zero exit when queue:setup fails")
	}
	if !strings.Contains(errBuf.String(), "queue:setup") {
		t.Errorf("expected an error naming queue:setup, got %q", errBuf.String())
	}
	if len(planCalls) != 1 {
		t.Errorf("expected exactly 1 queue:setup attempt, got %v", planCalls)
	}
}
