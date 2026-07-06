package broker

import (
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
// services.broker.api creds) tagged "administrator" (untagged users get 401
// from the mgmt HTTP API, and a management-tagged user gets 403 on the
// permission-set the Spryker install runs as this user — live findings; see
// InitPlan), and full permissions
// for that user on that vhost. Any change here is a contract change other
// code (cmd/lab's wiring, a future host-published-port Init caller) would
// need to know about.
func TestInitPlan_Golden(t *testing.T) {
	cfg := fixtureConfig(t)
	got := InitPlan(cfg)

	want := []HTTPCall{
		{Method: http.MethodPut, Path: "/api/vhosts/eu-docker", Body: "", Desc: `create vhost "eu-docker"`},
		{Method: http.MethodPut, Path: "/api/users/spryker", Body: `{"password":"secret","tags":"administrator"}`, Desc: `create user "spryker"`},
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
// authenticates as the broker API admin user and a 201 (created) response
// is treated as success.
func TestInit_FirstRun_AllCreated(t *testing.T) {
	cfg := fixtureConfig(t)
	plan := InitPlan(cfg)
	user, pass := cfg.Services.Broker.API.Username, cfg.Services.Broker.API.Password

	var calls []string
	srv := fakeMgmtServer(user, pass, &calls, func(string, string) int {
		return http.StatusCreated
	})
	defer srv.Close()

	if err := Init(srv.URL, user, pass, srv.Client(), plan); err != nil {
		t.Fatalf("Init() = %v, want nil", err)
	}
	if len(calls) != len(plan) {
		t.Fatalf("got %d requests, want %d: %v", len(calls), len(plan), calls)
	}
}

// TestInit_ConflictStatus_TreatedAsSuccess proves the one non-2xx status
// isSuccess deliberately tolerates: a server answering 409 Conflict
// ("already exists"-style duplicate) to every call still yields nil, so
// re-running `lab up` against an already-provisioned broker never fails.
// This is a single pinned-status server, not a stateful create-then-re-run
// sequence; the plain-2xx side of isSuccess (201 on create, 204 on
// update-of-existing, ...) is a range check already covered by
// TestInit_FirstRun_AllCreated.
func TestInit_ConflictStatus_TreatedAsSuccess(t *testing.T) {
	cfg := fixtureConfig(t)
	plan := InitPlan(cfg)
	user, pass := cfg.Services.Broker.API.Username, cfg.Services.Broker.API.Password

	var calls []string
	srv := fakeMgmtServer(user, pass, &calls, func(string, string) int {
		return http.StatusConflict
	})
	defer srv.Close()

	if err := Init(srv.URL, user, pass, srv.Client(), plan); err != nil {
		t.Fatalf("Init() = %v, want nil (409 already-exists must count as success)", err)
	}
	if len(calls) != len(plan) {
		t.Fatalf("got %d requests, want %d (409 must not stop the plan): %v", len(calls), len(plan), calls)
	}
}

// TestInit_Unauthorized_HardFailsNamingCall proves a 401 (bad bootstrap
// credentials) is a hard error that names the failing call, not a silently
// swallowed idempotent case.
func TestInit_Unauthorized_HardFailsNamingCall(t *testing.T) {
	cfg := fixtureConfig(t)
	plan := InitPlan(cfg)
	user, pass := cfg.Services.Broker.API.Username, cfg.Services.Broker.API.Password

	var calls []string
	// A wrong expected user/pass on the fake server makes every request come
	// back 401, regardless of the (correct) admin creds Init sends.
	srv := fakeMgmtServer("nobody", "wrong", &calls, func(string, string) int {
		return http.StatusUnauthorized
	})
	defer srv.Close()

	err := Init(srv.URL, user, pass, srv.Client(), plan)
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
	user, pass := cfg.Services.Broker.API.Username, cfg.Services.Broker.API.Password

	var calls []string
	callCount := 0
	srv := fakeMgmtServer(user, pass, &calls, func(string, string) int {
		callCount++
		if callCount == 2 {
			return http.StatusInternalServerError
		}
		return http.StatusCreated
	})
	defer srv.Close()

	err := Init(srv.URL, user, pass, srv.Client(), plan)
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

// TestCurlArgs_RendersEachCall pins the exact `sh -c` argv CurlArgs renders
// for both a bodyless call (vhost creation) and a call carrying a JSON body
// (user creation). The script must be the STATUS-TOLERANT form — it checks
// $status itself and succeeds on 2xx AND 409 (`case ... 2*|409`), matching
// Init's isSuccess — never `curl -f`, which would hard-fail on the 409
// "already exists" outcome that Init deliberately tolerates and so make the
// two execution paths diverge on idempotent re-`lab up`.
func TestCurlArgs_RendersEachCall(t *testing.T) {
	cfg := fixtureConfig(t)
	plan := InitPlan(cfg)
	baseURL := "http://broker:15672"
	user, pass := cfg.Services.Broker.API.Username, cfg.Services.Broker.API.Password

	const caseTail = `); case "$status" in 2*|409) exit 0;; *) echo "broker mgmt API returned status $status" >&2; exit 1;; esac`

	vhostArgs := CurlArgs(baseURL, user, pass, plan[0])
	want := []string{"sh", "-c",
		`status=$(curl -sS --retry 5 --retry-connrefused --retry-delay 1 -o /dev/null -w '%{http_code}' -u 'spryker:secret' -X 'PUT' 'http://broker:15672/api/vhosts/eu-docker'` + caseTail,
	}
	if !equalArgs(vhostArgs, want) {
		t.Errorf("CurlArgs(vhost) = %v, want %v", vhostArgs, want)
	}

	userArgs := CurlArgs(baseURL, user, pass, plan[1])
	wantUser := []string{"sh", "-c",
		`status=$(curl -sS --retry 5 --retry-connrefused --retry-delay 1 -o /dev/null -w '%{http_code}' -u 'spryker:secret' -X 'PUT' -H 'Content-Type: application/json' -d '{"password":"secret","tags":"administrator"}' 'http://broker:15672/api/users/spryker'` + caseTail,
	}
	if !equalArgs(userArgs, wantUser) {
		t.Errorf("CurlArgs(user) = %v, want %v", userArgs, wantUser)
	}
}

// TestShQuote_EscapesEmbeddedSingleQuote pins the one non-trivial case of
// the quoting defense: an embedded single quote must not terminate the
// shell string (the classic injection vector for `sh -c` assembly).
func TestShQuote_EscapesEmbeddedSingleQuote(t *testing.T) {
	if got, want := shQuote(`pa'ss`), `'pa'\''ss'`; got != want {
		t.Errorf("shQuote = %q, want %q", got, want)
	}
	if got, want := shQuote("plain"), "'plain'"; got != want {
		t.Errorf("shQuote = %q, want %q", got, want)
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
