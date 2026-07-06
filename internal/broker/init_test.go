package broker

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"spryker-lab/internal/deploy"
)

const fixtureDeploy = "../deploy/testdata/deploy.dev.yml"

func fixtureConfig(t *testing.T) *deploy.Config {
	t.Helper()
	cfg, err := deploy.Parse(fixtureDeploy)
	if err != nil {
		t.Fatalf("parse fixture deploy file: %v", err)
	}
	return cfg
}

// TestInitPlan_Golden pins the exact ordered method/path/body list InitPlan
// builds from the fixture deploy file: vhost "eu-docker" (the fixture's EU
// region broker namespace), user "spryker"/"secret" (the fixture's
// services.broker.api creds) tagged "management" (untagged users get 401
// from the mgmt HTTP API — live finding; see InitPlan), and full permissions
// for that user on that vhost. Any change here is a contract change other
// code (cmd/lab's wiring, a future host-published-port Init caller) would
// need to know about.
func TestInitPlan_Golden(t *testing.T) {
	cfg := fixtureConfig(t)
	got := InitPlan(cfg)

	want := []HTTPCall{
		{Method: http.MethodPut, Path: "/api/vhosts/eu-docker", Body: "", Desc: `create vhost "eu-docker"`},
		{Method: http.MethodPut, Path: "/api/users/spryker", Body: `{"password":"secret","tags":"management"}`, Desc: `create user "spryker"`},
		{Method: http.MethodPut, Path: "/api/permissions/eu-docker/spryker", Body: `{"configure":".*","write":".*","read":".*"}`, Desc: `grant permissions for "spryker" on vhost "eu-docker"`},
	}

	if len(got) != len(want) {
		t.Fatalf("InitPlan returned %d calls, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("call[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// fakeMgmtServer returns an httptest.Server that requires HTTP Basic auth
// user/pass, and otherwise responds with statusFor(method, path) for every
// request, recording every request's method+path in *calls.
func fakeMgmtServer(user, pass string, calls *[]string, statusFor func(method, path string) int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls = append(*calls, r.Method+" "+r.URL.Path)
		u, p, ok := r.BasicAuth()
		if !ok || u != user || p != pass {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(statusFor(r.Method, r.URL.Path))
	}))
}

// TestInit_FirstRun_AllCreated proves the happy path: every call
// authenticates as the bootstrap guest account and a 201 (created) response
// is treated as success.
func TestInit_FirstRun_AllCreated(t *testing.T) {
	cfg := fixtureConfig(t)
	plan := InitPlan(cfg)

	var calls []string
	srv := fakeMgmtServer(BootstrapUsername, BootstrapPassword, &calls, func(string, string) int {
		return http.StatusCreated
	})
	defer srv.Close()

	if err := Init(srv.URL, srv.Client(), plan); err != nil {
		t.Fatalf("Init() = %v, want nil", err)
	}
	if len(calls) != len(plan) {
		t.Fatalf("got %d requests, want %d: %v", len(calls), len(plan), calls)
	}
}

// TestInit_SecondRun_AlreadyExistsStillSucceeds proves idempotency: running
// Init again against a broker that already has the vhost/user/permissions
// (modeled here as 409 Conflict, and separately as 204 No Content — real
// mgmt-API PUTs return 204 on update-of-existing) must still return nil, not
// an error — a re-run of `lab up` must never fail because the broker was
// already provisioned by a prior run.
func TestInit_SecondRun_AlreadyExistsStillSucceeds(t *testing.T) {
	for _, status := range []int{http.StatusConflict, http.StatusNoContent} {
		status := status
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			cfg := fixtureConfig(t)
			plan := InitPlan(cfg)

			var calls []string
			srv := fakeMgmtServer(BootstrapUsername, BootstrapPassword, &calls, func(string, string) int {
				return status
			})
			defer srv.Close()

			if err := Init(srv.URL, srv.Client(), plan); err != nil {
				t.Fatalf("Init() = %v, want nil (idempotent re-run)", err)
			}
		})
	}
}

// TestInit_Unauthorized_HardFailsNamingCall proves a 401 (bad bootstrap
// credentials) is a hard error that names the failing call, not a silently
// swallowed idempotent case.
func TestInit_Unauthorized_HardFailsNamingCall(t *testing.T) {
	cfg := fixtureConfig(t)
	plan := InitPlan(cfg)

	var calls []string
	// A wrong expected user/pass on the fake server makes every request come
	// back 401, regardless of the (correct) bootstrap creds Init sends.
	srv := fakeMgmtServer("nobody", "wrong", &calls, func(string, string) int {
		return http.StatusUnauthorized
	})
	defer srv.Close()

	err := Init(srv.URL, srv.Client(), plan)
	if err == nil {
		t.Fatal("Init() = nil, want an error on 401")
	}
	if got := err.Error(); got == "" || !strings.Contains(got, "create vhost") {
		t.Errorf("error = %q, want it to name the failing call (create vhost)", got)
	}
	if len(calls) != 1 {
		t.Fatalf("expected Init to stop after the first failing call, got %d requests: %v", len(calls), calls)
	}
}

// TestInit_ServerError_HardFailsNamingCall proves a 5xx is also a hard
// failure, and that Init stops at the first failing call rather than
// continuing to the rest of the plan.
func TestInit_ServerError_HardFailsNamingCall(t *testing.T) {
	cfg := fixtureConfig(t)
	plan := InitPlan(cfg)

	var calls []string
	callCount := 0
	srv := fakeMgmtServer(BootstrapUsername, BootstrapPassword, &calls, func(string, string) int {
		callCount++
		if callCount == 2 {
			return http.StatusInternalServerError
		}
		return http.StatusCreated
	})
	defer srv.Close()

	err := Init(srv.URL, srv.Client(), plan)
	if err == nil {
		t.Fatal("Init() = nil, want an error on 5xx")
	}
	if got := err.Error(); got == "" || !strings.Contains(got, "create user") {
		t.Errorf("error = %q, want it to name the failing call (create user)", got)
	}
	if len(calls) != 2 {
		t.Fatalf("expected Init to stop after the second (failing) call, got %d requests: %v", len(calls), calls)
	}
}

// TestCurlArgs_RendersEachCall proves CurlArgs renders a runnable curl argv
// for both a bodyless call (vhost creation) and a call carrying a JSON body
// (user creation), always with -fsS (fail loudly, no progress meter) and
// HTTP basic auth baked in.
func TestCurlArgs_RendersEachCall(t *testing.T) {
	cfg := fixtureConfig(t)
	plan := InitPlan(cfg)
	baseURL := "http://broker:15672"

	vhostArgs := CurlArgs(baseURL, BootstrapUsername, BootstrapPassword, plan[0])
	want := []string{"curl", "-fsS", "-u", "guest:guest", "-X", "PUT", "http://broker:15672/api/vhosts/eu-docker"}
	if !equalArgs(vhostArgs, want) {
		t.Errorf("CurlArgs(vhost) = %v, want %v", vhostArgs, want)
	}

	userArgs := CurlArgs(baseURL, BootstrapUsername, BootstrapPassword, plan[1])
	wantUser := []string{
		"curl", "-fsS", "-u", "guest:guest", "-X", "PUT",
		"-H", "Content-Type: application/json", "-d", `{"password":"secret","tags":"management"}`,
		"http://broker:15672/api/users/spryker",
	}
	if !equalArgs(userArgs, wantUser) {
		t.Errorf("CurlArgs(user) = %v, want %v", userArgs, wantUser)
	}
}

func equalArgs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
