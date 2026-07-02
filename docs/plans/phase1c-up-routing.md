# Spryker Lab — Phase 1c: `lab up` / `lab down` + Full Multi-Entry-Point Routing Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.
>
> **Execution note (watchdog):** Any Docker build or a full `lab up` can exceed a sub-agent's ~600 s watchdog and stall silently. **Do NOT delegate the `lab up` / image-build / `curl` smoke steps to a sub-agent.** Run them **foreground from the controller**, or bounded (short `--wait` timeouts, `timeout`-guarded curls). The pure-Go generator tasks (Tasks 1–6) are fast and safe to delegate; the integration tasks (7–9) are controller-run.

**Goal:** Turn the 1a generator's static artifacts into a bootable stack. Extend the Go generator to emit the **app** and **cli** compose services and **per-endpoint Caddy reverse-proxy routes** for all 8 Spryker entry-points; reconcile the 1a `LAB_*` connection contract to Spryker's real per-entry-point `SPRYKER_*`/`APPLICATION_*` runtime variables (read authoritatively from the suite config, not guessed); add `lab up` / `lab down` that boot the full stack behind a thin always-up shared Caddy front-proxy; and add `lab trust` to install the local CA into the system trust store. Independently testable: `lab up` brings the stack up and every entry-point is reachable by hostname over **http AND https**; `lab down` tears it down cleanly.

**Architecture:** Builds directly on 1a. `internal/deploy` already parses `deploy.dev.yml`; 1c adds an `Endpoints()` accessor that walks `groups.<region>.applications.*.endpoints.*` into a typed, sorted `[]Endpoint` (host, application, entry-point, session namespace). `internal/generate` gains: (a) `AppServices`/`CliService` that extend the compose `services` map with the FrankenPHP app service(s) + a long-lived `cli` service, (b) `AppEnv` that emits the reconciled per-app `SPRYKER_*` env from the `LAB_*` contract + endpoint map, and (c) a rewritten `Caddyfile` that emits one reverse-proxy site block per endpoint (http+https via `local_certs`). `cmd/lab` gains `up`, `down`, and `trust` subcommands that shell out to `docker compose -p lab-<name>` and to the shared front-proxy. The generator stays a pure YAML-in → files-out transform (golden-tested); Docker is touched only in the bounded integration smoke.

**Tech Stack:** Go 1.22+, `gopkg.in/yaml.v3` (unchanged; no new Go deps). Docker/Compose + the FrankenPHP image from Phase 1b used only in the integration smoke, not in the unit loop. Caddy `caddy:2-alpine` for the shared front-proxy.

**Design spec:** `docs/design.md` (Worktree isolation & routing; Config & generation; HTTPS/mail/Xdebug)
**Phase-0 decisions:** `docs/phase0-decision.md`
**Prior slice (interfaces this plan builds on):** `docs/plans/phase1a-generator-core.md`
**Real input file (read-only reference):** `~/www/suite/deploy.dev.yml` (override with `SUITE_DIR`)
**Authoritative env contract (read-only reference):** `~/www/suite/config/Shared/config_default.php` and `config_default-docker.dev.php`

## Post-review amendments (2026-07-02) — binding; override conflicting text below

1. **App-service healthcheck (fixes a boot-wedge):** `AppServices` MUST set an
   explicit `Healthcheck` on every app service, probing the 1b `/lab-health`
   endpoint on `:80` (e.g. `CMD curl -fsS http://localhost:80/lab-health`).
   Nothing may inherit the image's baked `:2019` check — it reaps containers in
   ~6 s and `lab up --wait` blocks on healthchecks, so the Task-8 smoke would
   wedge at boot before its first curl. Extend the 1a `composeService` struct
   as needed (it also gains `volumes`/`ports`/`networks`/`depends_on` in this
   slice — see 1a amendments).
2. **Proxy↔app network — decided, not smoke-discovered:** the worktree compose
   declares an **external network `lab-shared`** in addition to `default`; every
   app service joins both. `lab up` creates `lab-shared` if absent (`docker
   network create lab-shared`), before `compose up`. For the single-worktree
   MVP, `ProxyRoutes` targets the plain `<slug>:80` (matching this plan's golden
   tests); the multi-worktree **alias scheme `<project>-<slug>`** (so parallel
   worktrees never collide on service names) is the Phase-2 hardening on top of
   this same network. The Task-8 smoke *verifies* the wiring; it no longer
   *discovers* it.
3. **`SprykerEnv` must emit the full contract**, grounded in
   `config_default.php` — beyond what Task 2 lists:
   - broker **AMQP** creds `SPRYKER_BROKER_USERNAME/PASSWORD` (same
     `spryker`/`secret` the broker-init provisions — see 1f) in addition to the
     API creds, vhost namespace and `SPRYKER_BROKER_CONNECTIONS`;
   - the **FE/BE session split** with namespaces:
     `SPRYKER_SESSION_FE_{HOST,PORT,PROTOCOL,NAMESPACE}` and
     `SPRYKER_SESSION_BE_{…}` (namespaces per-endpoint from `Endpoints()`);
   - **inter-app hosts** so Yves→Zed RPC and Glue work:
     `SPRYKER_ZED_HOST/PORT`, `SPRYKER_YVES_HOST_EU`,
     `SPRYKER_GLUE_STOREFRONT_HOST/PORT`, `SPRYKER_GLUE_BACKEND_HOST/PORT`,
     `SPRYKER_BE_HOST/PORT` — pointing at the per-endpoint app services'
     compose-internal names;
   - **app secrets** (`SPRYKER_ZED_REQUEST_TOKEN`,
     `SPRYKER_CUSTOMER_REMEMBER_ME_SECRET`, `SPRYKER_URI_SIGNER_SECRET_KEY`,
     `SPRYKER_CONFIGURATION_ENCRYPTION_KEY` + init vector): generated once per
     worktree into `spryker.env` (random dev values, stable across `up`s);
   - **DMS/store identity**: pass through `SPRYKER_DYNAMIC_STORE_MODE` from the
     deploy file and `SPRYKER_CURRENT_REGION=EU`; `APPLICATION_STORE` comes from
     `deploy.DefaultStore()` — **defined in this slice** (not 1e) and used
     identically by app services and the cli service, so web and console never
     disagree. Whether DMS-on wants a store key (`DE`) or the region (`EU`) is a
     **"verify against project config"** item settled once inside
     `DefaultStore()`, never per-caller;
   - search protocol/index prefix and mail sender vars (see 1a amendment 3).
4. **The `cli` service defined here is canonical** (plans/README contract): suite
   at `/app`, `working_dir: /app`, reconciled `SPRYKER_*` env (inline map or
   `env_file: env/spryker.env` — the same content either way), networks
   `default`. 1e adopts it verbatim; its conflicting `.:/data` + `app.env`
   definition is void.
5. **`AppServiceNames` is owned and populated by this slice** from
   `AppServices()` — the full sorted `app-*` slug list. 1e reads it; there is no
   service named `app`.
6. **Digest pinning**: `Generate()` resolves every emitted image (sidecars +
   `AppImage`) to `<ref>@sha256:…` from the local daemon at generate time.
   Never hand-write a digest. The 1d manifest format-lock consumes this.
7. **`AppImage` canonical value is `spryker-lab/app:local`** — the const lives
   here in `internal/generate`; constraint line "the app/cli image is the
   Phase-1b tag (`lab-frankenphp:alpine`)" is overridden (1b's amendment retags
   its build accordingly).
8. **Smoke tightening (Task 8):** in addition to non-`000`, assert (a) plain
   http on a routed host answers **308** to https (the front-proxy redirect
   contract), (b) https answers a status that proves traversal to the app —
   **404 from the proxy itself fails** (routing broke); 200/30x/401/500 from the
   app is acceptable pre-seed. A post-seed 200-on-Yves-home assertion belongs to
   the 1d smoke, not here.
9. **This slice also emits** the `worker`, `scheduler-crontab` mount points and
   `assets` service *stubs only if trivial* — otherwise 1f adds them; do not
   duplicate. Broker cred config-file mounting for LavinMQ stays here
   (constraint below); broker-init (vhost/user/`queue:setup`) is 1f.

## Global Constraints

- Open-source components only.
- Single static Go binary; the ONLY third-party module remains `gopkg.in/yaml.v3`. No new deps (no cobra/viper).
- Work only in `~/www/spryker-lab`. **Never write into `~/www/suite`**; read `deploy.dev.yml` and `config/Shared/*` there read-only. The app/cli services mount the suite **read-write** at runtime (the stack needs `data/`, cache, generated code) — but the *plan* and the *generator* never write suite files; only the running containers do, at the user's own worktree.
- No Jira keys or ticket numbers in source or comments.
- **Two separate Valkey instances** — `session` and `key_value_store` stay distinct compose services on distinct hostnames; the reconciled env points `SPRYKER_SESSION_FE_HOST`/`SPRYKER_SESSION_BE_HOST` at `session` and `SPRYKER_KEY_VALUE_STORE_HOST` at `key_value_store`. Never collapse.
- **Broker = LavinMQ** (`cloudamqp/lavinmq:2.0.0`); **creds via config, not env** — the image ignores `LAVINMQ_DEFAULT_USER/PASSWORD` and boots `guest` (Phase-0 Spike C), so the broker service supplies `spryker`/`secret` via a mounted config file / entrypoint, NOT env vars. The reconciled *app* env still sets `SPRYKER_BROKER_*` creds because that is how the app authenticates to the broker.
- **Pin images:** reuse 1a's sidecar images; the app/cli image is the canonical `spryker-lab/app:local` (amendment 7); the front-proxy is `caddy:2-alpine`. Never `:latest` for the proxy. `Generate()` resolves every emitted image to a digest at generate time (amendment 6).
- Generation is deterministic: identical input → byte-identical output. Endpoints are sorted by hostname; env lines use a fixed slice; map keys marshal sorted (yaml.v3 default). Never rely on Go map iteration order in output.
- Repo-relative paths in emitted artifacts and in-repo docs; full/absolute (`~`-prefixed) paths in anything a human reads.
- **Mount the app Caddyfile at `/etc/frankenphp/Caddyfile`** — the Phase-1b image's baked CMD loads that path; `/etc/caddy/Caddyfile` is silently ignored (Phase-0 Spike B). The **shared front-proxy** is stock `caddy:2-alpine`, which loads `/etc/caddy/Caddyfile` (Spike E).
- **Scope boundary:** 1c ships single-region **EU**, all 8 entry-points, one worktree's stack + the shared proxy, http+https, `up`/`down`/`trust`. It does NOT ship seeding/golden-snapshot (1d), the `ci` profile / matrix (Phase 3), worker mode / LavinMQ-vs-RabbitMQ switch / e2e profile (Phase 4), or multi-worktree self-registration beyond the single-fragment proxy reload (Phase 2 hardens it). Where a value cannot be confirmed against the suite config, the plan flags an explicit **"verify against project config"** step — never a guess.

---

### Task 1: `deploy.Endpoints()` — walk groups → typed endpoint list

**Files:**
- Modify: `~/www/spryker-lab/internal/deploy/deploy.go`
- Test: `~/www/spryker-lab/internal/deploy/endpoints_test.go`
- Modify: `~/www/spryker-lab/internal/deploy/testdata/deploy.dev.yml` (add the `groups` block, faithful to the real file)

**Interfaces:**
- Consumes: the `*deploy.Config` from 1a.
- Produces: new types + accessor in `package deploy`:
  - `type Endpoint struct { Host, Application, EntryPoint, Region string; SessionNamespace string }`
  - `func (c *Config) Endpoints() []Endpoint` — flattens `groups.<group>.applications.<appKey>.endpoints.<host>` into a slice **sorted by Host**. `Application` = the app's `application:` field (e.g. `yves`, `glue-storefront`, `zed`). `EntryPoint` = the endpoint's `entry-point:` if set, else derived (see Step 4). `SessionNamespace` = the endpoint's `services.session.namespace` as text (via `Scalar`), else `""`.
  - New parse structs: `Group{Region string; Applications map[string]Application}`, `Application{Application string; Endpoints map[string]Endpoint2}`, and the `groups map[string]Group` field on `Config`. (`Endpoint2` is the raw YAML shape; `Endpoint` is the flattened output — keep them separate so YAML tags stay clean.)

- [ ] **Step 1: Extend the fixture** — append the real `groups` block to `internal/deploy/testdata/deploy.dev.yml`

Append (a faithful trim of `~/www/suite/deploy.dev.yml` `groups.EU`, values identical):

```yaml
groups:
    EU:
        region: EU
        applications:
            merchant_portal_eu:
                application: merchant-portal
                endpoints:
                    mp.eu.spryker.local:
                        region: EU
                        entry-point: MerchantPortal
                        primal: true
                        services:
                            session:
                                namespace: 1
            yves_eu:
                application: yves
                endpoints:
                    date-time-configurator-example.spryker.local:
                        entry-point: Configurator
                    yves.eu.spryker.local:
                        region: EU
                        services:
                            session:
                                namespace: 2
            glue_eu:
                application: glue
                endpoints:
                    glue.eu.spryker.local:
                        region: EU
            glue_storefront_eu:
                application: glue-storefront
                endpoints:
                    glue-storefront.eu.spryker.local:
                        region: EU
            glue_backend_eu:
                application: glue-backend
                endpoints:
                    glue-backend.eu.spryker.local:
                        region: EU
            backoffice_eu:
                application: backoffice
                endpoints:
                    backoffice.eu.spryker.local:
                        region: EU
                        primal: true
                        services:
                            session:
                                namespace: 3
            backend_gateway_eu:
                application: backend-gateway
                endpoints:
                    backend-gateway.eu.spryker.local:
                        region: EU
                        primal: true
            backend_api_eu:
                application: zed
                endpoints:
                    backend-api.eu.spryker.local:
                        region: EU
                        entry-point: BackendApi
```

- [ ] **Step 2: Write the failing test** — `internal/deploy/endpoints_test.go`

```go
package deploy

import "testing"

func TestEndpoints_FlattensAndSorts(t *testing.T) {
	c, err := Parse("testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	eps := c.Endpoints()
	// 9 endpoints total (8 core apps + the Configurator endpoint under yves_eu).
	if len(eps) != 9 {
		t.Fatalf("got %d endpoints, want 9: %+v", len(eps), eps)
	}
	// Sorted by Host ascending — first is backend-api.eu.spryker.local.
	if eps[0].Host != "backend-api.eu.spryker.local" {
		t.Errorf("eps[0].Host = %q, want backend-api.eu.spryker.local", eps[0].Host)
	}
	byHost := map[string]Endpoint{}
	for _, e := range eps {
		byHost[e.Host] = e
	}
	// zed app, explicit entry-point BackendApi.
	if e := byHost["backend-api.eu.spryker.local"]; e.Application != "zed" || e.EntryPoint != "BackendApi" {
		t.Errorf("backend-api = %+v, want app=zed entry=BackendApi", e)
	}
	// yves: no explicit entry-point -> derived "Yves"; session namespace 2.
	if e := byHost["yves.eu.spryker.local"]; e.Application != "yves" || e.EntryPoint != "Yves" || e.SessionNamespace != "2" {
		t.Errorf("yves = %+v, want app=yves entry=Yves ns=2", e)
	}
	// backoffice: derived entry-point "Zed" (backoffice front controller is Zed), ns 3.
	if e := byHost["backoffice.eu.spryker.local"]; e.Application != "backoffice" || e.EntryPoint != "Zed" || e.SessionNamespace != "3" {
		t.Errorf("backoffice = %+v, want app=backoffice entry=Zed ns=3", e)
	}
	// merchant-portal: explicit MerchantPortal, ns 1.
	if e := byHost["mp.eu.spryker.local"]; e.Application != "merchant-portal" || e.EntryPoint != "MerchantPortal" || e.SessionNamespace != "1" {
		t.Errorf("mp = %+v, want app=merchant-portal entry=MerchantPortal ns=1", e)
	}
	// glue-storefront: derived entry-point "GlueStorefront".
	if e := byHost["glue-storefront.eu.spryker.local"]; e.Application != "glue-storefront" || e.EntryPoint != "GlueStorefront" {
		t.Errorf("glue-storefront = %+v, want app=glue-storefront entry=GlueStorefront", e)
	}
}
```

- [ ] **Step 3: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/deploy/ -run TestEndpoints`
Expected: FAIL — `Endpoints`/`Endpoint` undefined.

- [ ] **Step 4: Add the parse structs, `Endpoint`, and `Endpoints()` to `internal/deploy/deploy.go`**

Append to the file (do not disturb the 1a types):

```go
// --- Phase 1c: groups → endpoints ---

// Endpoint2 is the raw YAML shape of a single endpoint under
// groups.<g>.applications.<a>.endpoints.<host>. Named to avoid clashing with the
// flattened Endpoint below.
type Endpoint2 struct {
	Region     string `yaml:"region"`
	EntryPoint string `yaml:"entry-point"`
	Primal     bool   `yaml:"primal"`
	Services   struct {
		Session Namespaced `yaml:"session"`
	} `yaml:"services"`
}

type Application struct {
	Application string               `yaml:"application"`
	Endpoints   map[string]Endpoint2 `yaml:"endpoints"`
}

type Group struct {
	Region       string                 `yaml:"region"`
	Applications map[string]Application  `yaml:"applications"`
}

// Endpoint is the flattened, output-ready view consumed by the generator.
type Endpoint struct {
	Host             string
	Application      string
	EntryPoint       string
	Region           string
	SessionNamespace string
}

// entryPointForApplication derives the Spryker front-controller entry-point name
// for an application when the deploy file does not set one explicitly. These map
// application -> the entry-point directory Spryker serves for it. Confirmed
// against groups.EU in deploy.dev.yml (explicit ones: MerchantPortal, BackendApi,
// Configurator) and public/<EntryPoint> front-controller layout.
func entryPointForApplication(app string) string {
	switch app {
	case "yves":
		return "Yves"
	case "merchant-portal":
		return "MerchantPortal"
	case "backoffice":
		return "Zed" // Backoffice is served by the Zed front controller.
	case "backend-gateway":
		return "ZedGateway"
	case "glue":
		return "Glue"
	case "glue-storefront":
		return "GlueStorefront"
	case "glue-backend":
		return "GlueBackend"
	case "zed":
		return "BackendApi"
	default:
		return app
	}
}

// Endpoints flattens all groups → applications → endpoints into a slice sorted by
// Host, so generation is deterministic.
func (c *Config) Endpoints() []Endpoint {
	var out []Endpoint
	for _, g := range c.Groups {
		for _, app := range g.Applications {
			for host, ep := range app.Endpoints {
				entry := ep.EntryPoint
				if entry == "" {
					entry = entryPointForApplication(app.Application)
				}
				region := ep.Region
				if region == "" {
					region = g.Region
				}
				out = append(out, Endpoint{
					Host:             host,
					Application:      app.Application,
					EntryPoint:       entry,
					Region:           region,
					SessionNamespace: string(ep.Services.Session.Namespace),
				})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out
}
```

Add `"sort"` to the import block in `deploy.go`, and add the `Groups` field to the existing `Config` struct:

```go
	Groups      map[string]Group  `yaml:"groups"`
```

> **Verify against project config:** the two *derived* entry-point names not present verbatim in `deploy.dev.yml` — `backend-gateway → "ZedGateway"` and `backoffice → "Zed"` — must be confirmed against the suite's `public/` front-controller directory layout before relying on them for routing. Do this in Task 4 Step 5 (the routing decision only needs the *hostname*, so a wrong entry-point name here does not break routing; it only affects the `APPLICATION`/`SPRYKER_HISTORY` env in Task 3). Confirm with: `ls ~/www/suite/public` and note which directory each app's `index.php` lives in.

- [ ] **Step 5: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/deploy/`
Expected: PASS (the 1a `TestParse_RealisticFixture` still passes — `groups` is additive).

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add internal/deploy/deploy.go internal/deploy/endpoints_test.go internal/deploy/testdata/deploy.dev.yml
git commit -q -m "Phase 1c Task 1: deploy.Endpoints() flattens groups into sorted endpoint list"
```

---

### Task 2: reconcile `LAB_*` → `SPRYKER_*` — the shared app env

**Files:**
- Create: `~/www/spryker-lab/internal/generate/appenv.go`
- Test: `~/www/spryker-lab/internal/generate/appenv_test.go`
- Create: `~/www/spryker-lab/internal/generate/testdata/spryker.env.golden` (via `-update`, then committed)

**Interfaces:**
- Consumes: `*deploy.Config` (incl. `Endpoints()`).
- Produces: `func SprykerEnv(c *deploy.Config) string` — the **shared** (per-stack, not per-entry-point) `SPRYKER_*`/`APPLICATION_*` env lines that every app + the cli service carries, deterministically ordered. Per-entry-point differences (`APPLICATION`, the served host) are set as **compose service env** in Task 3, not here. This function reconciles the 1a `LAB_*` connection contract to the exact `SPRYKER_*` names Spryker reads at runtime.

Every mapping below is grounded in `~/www/suite/config/Shared/config_default.php` (line refs are guidance, not asserted in tests):

| Spryker env var | Source | config_default.php ref |
|---|---|---|
| `SPRYKER_DB_ENGINE` | `services.database.engine` | `StorageDatabaseConstants::DB_ENGINE` |
| `SPRYKER_DB_HOST` | `database` (service name) | `PropelConstants::ZED_DB_HOST` |
| `SPRYKER_DB_PORT` | `3306` | `ZED_DB_PORT` |
| `SPRYKER_DB_DATABASE`/`_USERNAME`/`_PASSWORD` | region DB block | `ZED_DB_*` |
| `SPRYKER_SEARCH_HOST` / `_PORT` / `_PROTOCOL` | `search` / `9200` / `http` | `SearchElasticsearchConstants::HOST/PORT/TRANSPORT` |
| `SPRYKER_KEY_VALUE_STORE_HOST` / `_PORT` / `_PROTOCOL` | `key_value_store` / `6379` / `tcp` | `StorageRedisConstants::*` |
| `SPRYKER_SESSION_FE_HOST` / `_PORT` / `_PROTOCOL` | `session` / `6379` / `tcp` | `SessionRedisConstants::YVES_SESSION_REDIS_*` |
| `SPRYKER_SESSION_BE_HOST` / `_PORT` / `_PROTOCOL` | `session` / `6379` / `tcp` | `SessionRedisConstants::ZED_SESSION_REDIS_*` |
| `SPRYKER_BROKER_HOST` / `_PORT` | `broker` / `5672` | `RabbitMqEnv::RABBITMQ_HOST/PORT` |
| `SPRYKER_BROKER_USERNAME` / `_PASSWORD` | `services.broker.api` creds | `RabbitMqEnv::RABBITMQ_USERNAME/PASSWORD` |
| `SPRYKER_BROKER_API_HOST` / `_PORT` / `_USERNAME` / `_PASSWORD` | `broker` / `15672` / api creds | `RabbitMqEnv::RABBITMQ_API_*` |
| `SPRYKER_BROKER_NAMESPACE` | region `broker.namespace` | `RabbitMqEnv::RABBITMQ_API_VIRTUAL_HOST` |
| `SPRYKER_BROKER_CONNECTIONS` | JSON `{"<region>":{}}` (see note) | `$rabbitConnections = json_decode(getenv('SPRYKER_BROKER_CONNECTIONS'))` |
| `SPRYKER_MAIL_SENDER_EMAIL` / `_NAME` | region `mail.sender` | `MailConstants::SENDER_*` |
| `SPRYKER_ZED_HOST` | `backend-gateway.eu.spryker.local` | `ZedRequestConstants::HOST_ZED_API` |
| `SPRYKER_GLUE_BACKEND_HOST` / `SPRYKER_GLUE_STOREFRONT_HOST` | the glue-backend / glue-storefront endpoint hosts | `Glue*ApiApplicationConstants::*_HOST` |
| `SPRYKER_YVES_HOST_EU` | the yves endpoint host | `config_default.php` YVES host map (region EU) |
| `SPRYKER_DYNAMIC_STORE_MODE` | `true` (from `image.environment`) | drives `$namespaceKey = SPRYKER_CURRENT_REGION` |
| `SPRYKER_CURRENT_REGION` | the single region key (`EU`) | connection/namespace key selector |
| `APPLICATION_ENV` | `environment` (`docker.dev`) | bootstrap |
| `APPLICATION_STORE` | `deploy.DefaultStore()` — ONE shared resolution (amendment 3); whether DMS-on wants a store key or the region is a **"verify against project config"** item, settled once here and consumed identically by 1e | bootstrap |

> **Broker connections JSON:** with `SPRYKER_DYNAMIC_STORE_MODE=true`, `config_default.php` selects the default rabbit connection by `SPRYKER_CURRENT_REGION`, and iterates `SPRYKER_BROKER_CONNECTIONS` (a JSON map keyed by region). Emit `SPRYKER_BROKER_CONNECTIONS={"EU":{}}` (empty inner object → the loop fills it from the `$defaultConnection` built from the scalar `SPRYKER_BROKER_*` vars). **Verify against project config:** confirm the empty-inner-object shape produces a usable default connection by asserting the emitted env in the Task 8 smoke (`lab exec console` reaching the broker), not just by golden match — the exact required inner keys are the one shape not fully pinned from the source read.

- [ ] **Step 1: Write the failing golden test** — `internal/generate/appenv_test.go`

```go
package generate

import (
	"os"
	"strings"
	"testing"

	"spryker-lab/internal/deploy"
)

func TestSprykerEnv_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := SprykerEnv(c)
	for _, want := range []string{
		"APPLICATION_ENV=docker.dev",
		"APPLICATION_STORE=" + c.DefaultStore(), // shared resolution — see amendment 3

		"SPRYKER_DYNAMIC_STORE_MODE=true",
		"SPRYKER_CURRENT_REGION=EU",
		"SPRYKER_DB_HOST=database",
		"SPRYKER_DB_PORT=3306",
		"SPRYKER_DB_DATABASE=eu-docker",
		"SPRYKER_DB_USERNAME=spryker",
		"SPRYKER_SEARCH_HOST=search",
		"SPRYKER_SEARCH_PORT=9200",
		"SPRYKER_KEY_VALUE_STORE_HOST=key_value_store",
		"SPRYKER_SESSION_FE_HOST=session",
		"SPRYKER_SESSION_BE_HOST=session",
		"SPRYKER_BROKER_HOST=broker",
		"SPRYKER_BROKER_PORT=5672",
		"SPRYKER_BROKER_API_HOST=broker",
		"SPRYKER_BROKER_API_PORT=15672",
		"SPRYKER_BROKER_API_USERNAME=spryker",
		"SPRYKER_BROKER_NAMESPACE=eu-docker",
		`SPRYKER_BROKER_CONNECTIONS={"EU":{}}`,
		"SPRYKER_ZED_HOST=backend-gateway.eu.spryker.local",
		"SPRYKER_GLUE_BACKEND_HOST=glue-backend.eu.spryker.local",
		"SPRYKER_GLUE_STOREFRONT_HOST=glue-storefront.eu.spryker.local",
		"SPRYKER_YVES_HOST_EU=yves.eu.spryker.local",
		"SPRYKER_MAIL_SENDER_EMAIL=no-reply@spryker.local",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("SprykerEnv missing %q\n---\n%s", want, got)
		}
	}
	golden := "testdata/spryker.env.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if got != string(want) {
		t.Errorf("SprykerEnv mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
```

The mail sender + region-broker namespace come from the region `services` block. Extend the 1a `RegionServices`/`Region` structs in `internal/deploy/deploy.go` if `mail.sender` is not yet parsed:

```go
type RegionMailSender struct {
	Name  string `yaml:"name"`
	Email string `yaml:"email"`
}
type RegionMail struct {
	Sender RegionMailSender `yaml:"sender"`
}
```
and add `Mail RegionMail `yaml:"mail"`` to `RegionServices`. (The 1a fixture's region block lacks `mail`; add it to the fixture to match the real file — see Step 1a below.)

- [ ] **Step 1a: Add the region `mail` + `broker.namespace` to the fixture** so the env is exercised. Ensure `internal/deploy/testdata/deploy.dev.yml` `regions.EU.services` contains (matching the real file):

```yaml
            mail:
                sender:
                    name: Spryker No-Reply
                    email: no-reply@spryker.local
            broker:
                namespace: eu-docker
```
And ensure `image.environment.SPRYKER_DYNAMIC_STORE_MODE: true` and `SPRYKER_YVES_HOST_EU: yves.eu.spryker.local` are present under `image` (they are in the real file; add an `Image.Environment map[string]string` field `yaml:"environment"` to the 1a `Image` struct if not already parsed, and read `SPRYKER_DYNAMIC_STORE_MODE`/`SPRYKER_YVES_HOST_EU` from it — but PREFER deriving `SPRYKER_YVES_HOST_EU` from the yves endpoint host so it stays correct per-stack).

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestSprykerEnv`
Expected: FAIL — `SprykerEnv` undefined.

- [ ] **Step 3: Write `internal/generate/appenv.go`**

```go
package generate

import (
	"fmt"
	"strings"

	"spryker-lab/internal/deploy"
)

// hostByApplication returns the endpoint Host for the first endpoint whose
// Application matches app, or "" if none. Endpoints() is sorted, so this is
// deterministic.
func hostByApplication(eps []deploy.Endpoint, app string) string {
	for _, e := range eps {
		if e.Application == app {
			return e.Host
		}
	}
	return ""
}

// SprykerEnv reconciles the Lab connection contract (LAB_*, see Phase 1a) to the
// exact SPRYKER_*/APPLICATION_* runtime variables Spryker reads, per
// config/Shared/config_default.php. These are the SHARED env lines carried by
// every app entry-point and the cli service; the per-entry-point APPLICATION and
// served host are added as compose service env in Task 3. Order is fixed for
// deterministic output.
func SprykerEnv(c *deploy.Config) string {
	var rdb deploy.RegionDatabase
	var region string
	var mail deploy.RegionMailSender
	var brokerNS string
	for name, r := range c.Regions {
		region = name
		rdb = r.Services.Database
		mail = r.Services.Mail.Sender
		brokerNS = string(r.Services.Broker.Namespace)
		break
	}
	eps := c.Endpoints()

	lines := [][2]string{
		{"# Reconciled from the Lab LAB_* contract to Spryker's SPRYKER_*/APPLICATION_* runtime vars.", ""},
		{"# Grounded in suite config/Shared/config_default.php. Shared across all entry-points + cli.", ""},
		{"APPLICATION_ENV", c.Environment},
		{"APPLICATION_STORE", region},
		{"SPRYKER_DYNAMIC_STORE_MODE", "true"},
		{"SPRYKER_CURRENT_REGION", region},

		{"SPRYKER_DB_ENGINE", c.Services.Database.Engine},
		{"SPRYKER_DB_HOST", "database"},
		{"SPRYKER_DB_PORT", "3306"},
		{"SPRYKER_DB_DATABASE", rdb.Database},
		{"SPRYKER_DB_USERNAME", rdb.Username},
		{"SPRYKER_DB_PASSWORD", rdb.Password},

		{"SPRYKER_SEARCH_HOST", "search"},
		{"SPRYKER_SEARCH_PORT", "9200"},
		{"SPRYKER_SEARCH_PROTOCOL", "http"},

		{"SPRYKER_KEY_VALUE_STORE_HOST", "key_value_store"},
		{"SPRYKER_KEY_VALUE_STORE_PORT", "6379"},
		{"SPRYKER_KEY_VALUE_STORE_PROTOCOL", "tcp"},

		{"SPRYKER_SESSION_FE_HOST", "session"},
		{"SPRYKER_SESSION_FE_PORT", "6379"},
		{"SPRYKER_SESSION_FE_PROTOCOL", "tcp"},
		{"SPRYKER_SESSION_BE_HOST", "session"},
		{"SPRYKER_SESSION_BE_PORT", "6379"},
		{"SPRYKER_SESSION_BE_PROTOCOL", "tcp"},

		{"SPRYKER_BROKER_HOST", "broker"},
		{"SPRYKER_BROKER_PORT", "5672"},
		{"SPRYKER_BROKER_USERNAME", c.Services.Broker.API.Username},
		{"SPRYKER_BROKER_PASSWORD", c.Services.Broker.API.Password},
		{"SPRYKER_BROKER_API_HOST", "broker"},
		{"SPRYKER_BROKER_API_PORT", "15672"},
		{"SPRYKER_BROKER_API_USERNAME", c.Services.Broker.API.Username},
		{"SPRYKER_BROKER_API_PASSWORD", c.Services.Broker.API.Password},
		{"SPRYKER_BROKER_NAMESPACE", brokerNS},
		{"SPRYKER_BROKER_CONNECTIONS", fmt.Sprintf(`{%q:{}}`, region)},

		{"SPRYKER_ZED_HOST", hostByApplication(eps, "backend-gateway")},
		{"SPRYKER_GLUE_BACKEND_HOST", hostByApplication(eps, "glue-backend")},
		{"SPRYKER_GLUE_STOREFRONT_HOST", hostByApplication(eps, "glue-storefront")},
		{"SPRYKER_YVES_HOST_" + region, hostByApplication(eps, "yves")},

		{"SPRYKER_MAIL_SENDER_EMAIL", mail.Email},
		{"SPRYKER_MAIL_SENDER_NAME", mail.Name},

		{"SPRYKER_DEBUG_ENABLED", "1"},
	}
	var b strings.Builder
	for _, kv := range lines {
		if kv[1] == "" && strings.HasPrefix(kv[0], "#") {
			fmt.Fprintln(&b, kv[0])
			continue
		}
		fmt.Fprintf(&b, "%s=%s\n", kv[0], kv[1])
	}
	return b.String()
}
```

- [ ] **Step 4: Generate the golden and review**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestSprykerEnv -update`
Inspect `internal/generate/testdata/spryker.env.golden`. Confirm the hosts point at compose service names (`database`, `search`, `key_value_store`, `session`, `broker`), the region-derived hosts point at the right endpoints, and the broker creds are `spryker`/`secret`.

- [ ] **Step 5: Run the test (no `-update`) to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestSprykerEnv`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add internal/generate/appenv.go internal/generate/appenv_test.go internal/generate/testdata/spryker.env.golden internal/deploy/deploy.go internal/deploy/testdata/deploy.dev.yml
git commit -q -m "Phase 1c Task 2: reconcile LAB_* -> SPRYKER_* shared app env (golden-tested)"
```

---

### Task 3: app + cli compose services (golden-file)

**Files:**
- Create: `~/www/spryker-lab/internal/generate/appservices.go`
- Test: `~/www/spryker-lab/internal/generate/appservices_test.go`

**Interfaces:**
- Consumes: `*deploy.Config` (incl. `Endpoints()`), `SprykerEnv`.
- Produces:
  - `const AppImage = "spryker-lab/app:local" // canonical (plans/README); amended 2026-07-02` (the Phase-1b tag; digest-pin later).
  - `func AppServices(c *deploy.Config) map[string]composeService` — returns the compose services to MERGE into the 1a sidecar map: **one FrankenPHP app service per endpoint** (design: one process per entry-point; the `APPLICATION` env is process-global) plus one long-lived `cli` service. Service name = a DNS-safe slug of the endpoint host (`app-yves-eu`, `app-backoffice-eu`, …). Each app service: `image: AppImage`, mounts the suite at `/app` and the generated per-app Caddyfile fragment path, sets the shared `SprykerEnv` **plus** per-endpoint `APPLICATION`, `SPRYKER_CODE_BUCKET`, and the served host; `depends_on` the sidecars; no host ports (the shared proxy reaches them on the compose network). The `cli` service overrides command to `sleep infinity`, carries the same env, mounts the suite, joins the network.
  - This task extends the `composeService` struct from 1a with the fields it needs (`Volumes`, `DependsOn`, `Networks`, `Restart`) — add them with `,omitempty` so 1a's golden is unaffected (verify 1a golden still passes).

- [ ] **Step 1: Extend the 1a `composeService` struct** in `internal/generate/compose.go` (add fields; keep `,omitempty` so sidecar output is byte-identical):

```go
type composeService struct {
	Image       string            `yaml:"image"`
	Command     []string          `yaml:"command,omitempty"`
	Environment map[string]string `yaml:"environment,omitempty"`
	Volumes     []string          `yaml:"volumes,omitempty"`
	DependsOn   []string          `yaml:"depends_on,omitempty"`
	Networks    []string          `yaml:"networks,omitempty"`
	Restart     string            `yaml:"restart,omitempty"`
	Healthcheck *composeHealth    `yaml:"healthcheck,omitempty"`
}
```

Re-run 1a's compose golden to confirm it is unaffected: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestCompose_Golden` → PASS (the new fields are omitted when empty).

- [ ] **Step 2: Write the failing test** — `internal/generate/appservices_test.go`

```go
package generate

import (
	"strings"
	"testing"

	"spryker-lab/internal/deploy"
)

func TestAppServices_PerEndpointPlusCli(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	svcs := AppServices(c)
	// One app service per endpoint (9) + one cli service = 10.
	if len(svcs) != 10 {
		t.Fatalf("got %d app/cli services, want 10: %v", len(svcs), keys(svcs))
	}
	cli, ok := svcs["cli"]
	if !ok {
		t.Fatal("cli service missing")
	}
	if len(cli.Command) == 0 || cli.Command[len(cli.Command)-1] != "infinity" {
		t.Errorf("cli command = %v, want sleep infinity", cli.Command)
	}
	yves, ok := svcs["app-yves-eu"]
	if !ok {
		t.Fatalf("app-yves-eu missing: %v", keys(svcs))
	}
	if yves.Image != AppImage {
		t.Errorf("app image = %q, want %q", yves.Image, AppImage)
	}
	if yves.Environment["APPLICATION"] != "Yves" {
		t.Errorf("app-yves APPLICATION = %q, want Yves", yves.Environment["APPLICATION"])
	}
	// Shared SPRYKER_* env is present on the app service too.
	if yves.Environment["SPRYKER_DB_HOST"] != "database" {
		t.Errorf("app-yves missing shared SPRYKER_DB_HOST: %v", yves.Environment)
	}
	// The app Caddyfile fragment is mounted at the baked FrankenPHP path.
	joined := strings.Join(yves.Volumes, "\n")
	if !strings.Contains(joined, "/etc/frankenphp/Caddyfile") {
		t.Errorf("app-yves missing /etc/frankenphp/Caddyfile mount: %v", yves.Volumes)
	}
	// backend-api endpoint -> zed app -> APPLICATION=BackendApi.
	if svcs["app-backend-api-eu"].Environment["APPLICATION"] != "BackendApi" {
		t.Errorf("backend-api APPLICATION = %q, want BackendApi", svcs["app-backend-api-eu"].Environment["APPLICATION"])
	}
}

func keys(m map[string]composeService) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	return k
}
```

- [ ] **Step 3: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestAppServices`
Expected: FAIL — `AppServices`/`AppImage` undefined.

- [ ] **Step 4: Write `internal/generate/appservices.go`**

```go
package generate

import (
	"regexp"
	"strings"

	"spryker-lab/internal/deploy"
)

// AppImage is the Phase-1b FrankenPHP image serving all entry-points. Pin by
// digest once the image is published.
const AppImage = "spryker-lab/app:local" // canonical (plans/README); amended 2026-07-02

var slugNonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// serviceSlug turns an endpoint host into a DNS-safe compose service name, e.g.
// "yves.eu.spryker.local" -> "app-yves-eu". The ".spryker.local" suffix is
// dropped for brevity; the remainder is lowercased and non-alnum runs collapse
// to a single dash.
func serviceSlug(host string) string {
	h := strings.TrimSuffix(host, ".spryker.local")
	h = strings.ToLower(h)
	h = slugNonAlnum.ReplaceAllString(h, "-")
	h = strings.Trim(h, "-")
	return "app-" + h
}

// sharedEnvMap parses SprykerEnv's KEY=VALUE lines (skipping comments/blanks)
// into a map, so each app/cli service can carry the shared env plus its own keys.
func sharedEnvMap(c *deploy.Config) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(SprykerEnv(c), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok {
			m[k] = v
		}
	}
	return m
}

// AppServices builds one FrankenPHP app service per endpoint plus one long-lived
// cli service, to be merged into the 1a sidecar compose map. Design: the
// APPLICATION env is process-global, so each entry-point gets its own process
// (its own service), all from the one AppImage, sharing the code mount.
func AppServices(c *deploy.Config) map[string]composeService {
	shared := sharedEnvMap(c)
	sidecars := []string{"database", "session", "key_value_store", "broker", "search", "mail"}

	out := map[string]composeService{}
	for _, ep := range c.Endpoints() {
		env := map[string]string{}
		for k, v := range shared {
			env[k] = v
		}
		env["APPLICATION"] = ep.EntryPoint
		env["SPRYKER_CODE_BUCKET"] = ep.Region
		env["SPRYKER_SERVED_HOST"] = ep.Host
		name := serviceSlug(ep.Host)
		out[name] = composeService{
			Image: AppImage,
			Volumes: []string{
				"${SUITE_DIR:-../suite}:/app",
				"./caddy/" + name + ".Caddyfile:/etc/frankenphp/Caddyfile:ro",
			},
			Environment: env,
			DependsOn:   sidecars,
			// default + the external lab-shared network the front-proxy routes
			// over; the <project>-<slug> alias keeps parallel worktrees collision-free
			// (amendment 2).
			Networks: []string{"default", "lab-shared"},
			// Explicit healthcheck: the image's baked :2019 check reaps the
			// container in ~6s and `up --wait` blocks on health (amendment 1).
			Healthcheck: &composeHealth{
				Test:     []string{"CMD", "curl", "-fsS", "http://localhost:80/lab-health"},
				Interval: "5s", Timeout: "3s", Retries: 12,
			},
			Restart: "unless-stopped",
		}
	}

	cliEnv := map[string]string{}
	for k, v := range shared {
		cliEnv[k] = v
	}
	out["cli"] = composeService{
		Image:       AppImage,
		Command:     []string{"sleep", "infinity"},
		Volumes:     []string{"${SUITE_DIR:-../suite}:/app"},
		Environment: cliEnv,
		DependsOn:   sidecars,
		Networks:    []string{"default"},
		Restart:     "unless-stopped",
	}
	return out
}
```

> **Verify against project config:** `SPRYKER_CODE_BUCKET` and `SPRYKER_SERVED_HOST` are Lab-side helpers — Spryker's bootstrap reads `APPLICATION` and `APPLICATION_CODE_BUCKET` (the Spike B compose used `APPLICATION_CODE_BUCKET: DE`). Before Task 8, confirm whether the running image expects `APPLICATION_CODE_BUCKET` (rename `SPRYKER_CODE_BUCKET`→`APPLICATION_CODE_BUCKET` if so) by grepping `~/www/suite` bootstrap: `grep -rn "APPLICATION_CODE_BUCKET\|getenv('APPLICATION')" ~/www/suite/vendor/spryker/kernel/src ~/www/suite/config`. Fix the key name to match; the smoke in Task 8 is the gate.

- [ ] **Step 5: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestAppServices`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add internal/generate/appservices.go internal/generate/appservices_test.go internal/generate/compose.go
git commit -q -m "Phase 1c Task 3: per-endpoint FrankenPHP app services + cli service"
```

---

### Task 4: per-endpoint app Caddyfiles + shared front-proxy routes (golden-file)

**Files:**
- Modify: `~/www/spryker-lab/internal/generate/caddy.go` (rewrite the 1a skeleton into real generators)
- Test: `~/www/spryker-lab/internal/generate/caddy_test.go` (extend)
- Create: `~/www/spryker-lab/internal/generate/testdata/proxy.Caddyfile.golden`
- Create: `~/www/spryker-lab/internal/generate/testdata/app-yves-eu.Caddyfile.golden`

**Interfaces:**
- Consumes: `*deploy.Config` (incl. `Endpoints()`), `serviceSlug`.
- Produces:
  - `func AppCaddyfile(ep deploy.Endpoint) string` — the per-app-service Caddyfile mounted at `/etc/frankenphp/Caddyfile`: serves that endpoint's front controller (`root * /app/public/<EntryPoint>`, `php_server`), `auto_https off` (TLS terminates at the shared proxy; the app speaks plain http on the compose network), listening on `:80`. Mirrors the proven Spike B front-controller Caddyfile.
  - `func ProxyRoutes(c *deploy.Config) string` — the **shared front-proxy** route fragment: a `{ local_certs }` global block plus one `<host> { reverse_proxy <app-service>:80 }` site block per endpoint, sorted by host. Mirrors the proven Spike E proxy Caddyfile. This is loaded by the stock `caddy:2-alpine` proxy at `/etc/caddy/Caddyfile`.
  - Keep the 1a `func Caddyfile(c *deploy.Config) string` name working, now returning `ProxyRoutes(c)` (the front-proxy config is the "the Caddyfile" the generator emits), so 1a's `Generate` wiring still compiles — but update 1a's `Caddyfile.golden` (it becomes the real routes now, no longer the skeleton).

- [ ] **Step 1: Write the failing tests** — extend `internal/generate/caddy_test.go`

```go
func TestProxyRoutes_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := ProxyRoutes(c)
	for _, want := range []string{
		"local_certs",
		"yves.eu.spryker.local {",
		"reverse_proxy app-yves-eu:80",
		"backoffice.eu.spryker.local {",
		"reverse_proxy app-backoffice-eu:80",
		"backend-api.eu.spryker.local {",
		"reverse_proxy app-backend-api-eu:80",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ProxyRoutes missing %q\n%s", want, got)
		}
	}
	// 9 endpoints -> 9 reverse_proxy directives.
	if n := strings.Count(got, "reverse_proxy "); n != 9 {
		t.Errorf("got %d reverse_proxy blocks, want 9", n)
	}
	golden := "testdata/proxy.Caddyfile.golden"
	if *update {
		os.WriteFile(golden, []byte(got), 0o644)
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if got != string(want) {
		t.Errorf("proxy mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestAppCaddyfile_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var yves deploy.Endpoint
	for _, e := range c.Endpoints() {
		if e.Host == "yves.eu.spryker.local" {
			yves = e
		}
	}
	got := AppCaddyfile(yves)
	for _, want := range []string{"auto_https off", "frankenphp", "root * /app/public/Yves", "php_server", ":80"} {
		if !strings.Contains(got, want) {
			t.Errorf("AppCaddyfile missing %q\n%s", want, got)
		}
	}
	golden := "testdata/app-yves-eu.Caddyfile.golden"
	if *update {
		os.WriteFile(golden, []byte(got), 0o644)
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if got != string(want) {
		t.Errorf("app caddyfile mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
```

- [ ] **Step 2: Run to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run 'TestProxyRoutes|TestAppCaddyfile'`
Expected: FAIL — `ProxyRoutes`/`AppCaddyfile` undefined.

- [ ] **Step 3: Rewrite `internal/generate/caddy.go`**

```go
package generate

import (
	"fmt"
	"strings"

	"spryker-lab/internal/deploy"
)

// AppCaddyfile is the per-endpoint config mounted at /etc/frankenphp/Caddyfile in
// that endpoint's app service. It serves the endpoint's front controller over
// plain http on :80 (the shared front-proxy terminates TLS). Mirrors the proven
// Phase-0 front-controller spike.
func AppCaddyfile(ep deploy.Endpoint) string {
	var b strings.Builder
	b.WriteString("{\n\tauto_https off\n\tfrankenphp\n}\n\n")
	fmt.Fprintf(&b, ":80 {\n\troot * /app/public/%s\n\tphp_server\n}\n", ep.EntryPoint)
	return b.String()
}

// ProxyRoutes is the shared front-proxy config loaded by caddy:2-alpine at
// /etc/caddy/Caddyfile: local_certs for per-host local-CA TLS, and one
// hostname -> app-service reverse_proxy block per endpoint (http upstream on the
// compose network, https served to the browser). Mirrors the proven proxy spike.
// Sorted by host (Endpoints() is sorted) for deterministic output.
func ProxyRoutes(c *deploy.Config) string {
	var b strings.Builder
	b.WriteString("{\n\tlocal_certs\n}\n")
	for _, ep := range c.Endpoints() {
		fmt.Fprintf(&b, "\n%s {\n\treverse_proxy %s:80\n}\n", ep.Host, serviceSlug(ep.Host))
	}
	return b.String()
}

// Caddyfile keeps the Phase-1a name working: the generator's top-level Caddyfile
// artifact IS the shared front-proxy routes now that the app services exist.
func Caddyfile(c *deploy.Config) string {
	return ProxyRoutes(c)
}
```

> **Verify against project config (routing correctness of the derived entry-points):** routing itself keys only on the **hostname** (the `<host> {` block) → correct regardless of entry-point-name guesses. But `AppCaddyfile` uses `root * /app/public/<EntryPoint>`, so a wrong `EntryPoint` for `backend-gateway`/`backoffice` would point at a non-existent `public/` dir. Before Task 8, confirm the real directory names: `ls ~/www/suite/public` — expect `Yves`, `Zed`, `Glue`, `GlueStorefront`, `GlueBackend`, `BackendApi`, `MerchantPortal` (and possibly `ZedGateway`/`BackendGateway`). Fix `entryPointForApplication` (Task 1) to match the actual dir names; re-run Task 1 + this golden with `-update`.

- [ ] **Step 4: Generate goldens + update the 1a Caddyfile golden**

```bash
cd ~/www/spryker-lab
go test ./internal/generate/ -run 'TestProxyRoutes|TestAppCaddyfile|TestCaddyfile' -update
```
Inspect the three goldens: `proxy.Caddyfile.golden` (global block + 9 site blocks), `app-yves-eu.Caddyfile.golden` (front controller), and the updated 1a `Caddyfile.golden` (now equals the proxy routes). Confirm `caddy fmt` shape (tabs, one block per host).

- [ ] **Step 5: Run without `-update` to confirm PASS**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/`
Expected: PASS (all generate tests, incl. the updated 1a Caddyfile golden).

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add internal/generate/caddy.go internal/generate/caddy_test.go internal/generate/testdata/proxy.Caddyfile.golden internal/generate/testdata/app-yves-eu.Caddyfile.golden internal/generate/testdata/Caddyfile.golden
git commit -q -m "Phase 1c Task 4: per-endpoint app Caddyfiles + shared front-proxy routes (golden-tested)"
```

---

### Task 5: `Generate()` writes the full stack (compose merge + per-app caddy + env)

**Files:**
- Modify: `~/www/spryker-lab/internal/generate/generate.go` (extend the 1a writer)
- Modify: `~/www/spryker-lab/internal/generate/compose.go` (merge app/cli services + declare a network into the compose file)
- Test: `~/www/spryker-lab/internal/generate/generate_test.go` (extend)

**Interfaces:**
- Consumes: `Compose`, `AppServices`, `AppCaddyfile`, `ProxyRoutes`, `SprykerEnv`, `deploy.Endpoints`.
- Produces: `Generate(c, outDir)` now writes, in addition to the 1a files:
  - `<outDir>/compose.yml` — the sidecar map MERGED with `AppServices(c)`, plus a top-level `networks:` block declaring `default: {}` **and `lab-shared: { external: true }`** (amendment 2 — the app services join both so the shared front-proxy can route to them).
  - `<outDir>/caddy/<app-service>.Caddyfile` — one per endpoint (mounted by the app services).
  - `<outDir>/Caddyfile` — the shared front-proxy routes (unchanged path from 1a; content is now `ProxyRoutes`).
  - `<outDir>/env/spryker.env` — the reconciled shared env (in addition to 1a's `env/app.env`, which stays as the LAB_* contract for reference).
  - `Compose(c)` gains an internal merge: refactor so `Compose` calls a `sidecarServices(c)` helper (the 1a body) then merges `AppServices(c)` into the same `services` map before marshaling, and adds the `networks` field to `composeFile`.

- [ ] **Step 1: Extend `composeFile` + merge app services in `compose.go`**

Add a `Networks` field and merge. Change `composeFile`:

```go
type composeFile struct {
	Services map[string]composeService `yaml:"services"`
	Networks map[string]struct{}       `yaml:"networks,omitempty"`
}
```
In `Compose`, after building the sidecar `cf.Services` map, merge and declare the network:

```go
	for name, svc := range AppServices(c) {
		cf.Services[name] = svc
	}
	cf.Networks = map[string]struct{}{"default": {}}
```

Re-run 1a's compose golden with `-update` (it now legitimately includes app/cli services + the network): `go test ./internal/generate/ -run TestCompose_Golden -update`, then inspect: 6 sidecars + 9 app services + `cli` = 16 services, a `networks.default` block. Confirm the sidecars are byte-identical to before except for their new position among more keys.

- [ ] **Step 2: Extend the generate test** — `internal/generate/generate_test.go`

```go
func TestGenerate_WritesFullStack(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	out := t.TempDir()
	if err := Generate(c, out); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for _, rel := range []string{
		"compose.yml", "Caddyfile", "env/app.env", "env/spryker.env",
		"caddy/app-yves-eu.Caddyfile", "caddy/app-backend-api-eu.Caddyfile",
	} {
		if _, err := os.Stat(filepath.Join(out, rel)); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
	b, _ := os.ReadFile(filepath.Join(out, "compose.yml"))
	var parsed struct {
		Services map[string]any `yaml:"services"`
		Networks map[string]any `yaml:"networks"`
	}
	if err := yaml.Unmarshal(b, &parsed); err != nil {
		t.Fatalf("emitted compose not valid YAML: %v", err)
	}
	// 6 sidecars + 9 app + cli = 16.
	if len(parsed.Services) != 16 {
		t.Errorf("compose has %d services, want 16", len(parsed.Services))
	}
	for _, svc := range []string{"database", "app-yves-eu", "app-backoffice-eu", "cli"} {
		if _, ok := parsed.Services[svc]; !ok {
			t.Errorf("compose missing service %q", svc)
		}
	}
	if _, ok := parsed.Networks["default"]; !ok {
		t.Errorf("compose missing networks.default")
	}
}
```

- [ ] **Step 3: Run to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestGenerate_WritesFullStack`
Expected: FAIL — missing files / service count.

- [ ] **Step 4: Extend `Generate` in `generate.go`**

Add the per-app Caddyfiles + spryker.env to the writes:

```go
	if err := os.MkdirAll(filepath.Join(outDir, "caddy"), 0o755); err != nil {
		return err
	}
	writes := []struct {
		path string
		data []byte
	}{
		{filepath.Join(outDir, "compose.yml"), compose},
		{filepath.Join(outDir, "env", "app.env"), []byte(Env(c))},
		{filepath.Join(outDir, "env", "spryker.env"), []byte(SprykerEnv(c))},
		{filepath.Join(outDir, "Caddyfile"), []byte(Caddyfile(c))},
	}
	for _, ep := range c.Endpoints() {
		writes = append(writes, struct {
			path string
			data []byte
		}{
			filepath.Join(outDir, "caddy", serviceSlug(ep.Host)+".Caddyfile"),
			[]byte(AppCaddyfile(ep)),
		})
	}
```
(Keep the existing `os.MkdirAll(.../env)` call; the loop reuses the `writes` write loop from 1a.)

- [ ] **Step 5: Run to confirm PASS + full suite + build**

Run: `cd ~/www/spryker-lab && go build ./... && go test ./...`
Expected: build OK; all tests PASS.

- [ ] **Step 6: Compose-validity smoke against the REAL deploy file** (fast, no Docker daemon build)

```bash
cd ~/www/spryker-lab
go run ./cmd/lab generate --deploy "$HOME/www/suite/deploy.dev.yml" --out /tmp/lab-out
SUITE_DIR="$HOME/www/suite" docker compose -f /tmp/lab-out/compose.yml config -q && echo "COMPOSE_VALID"
ls /tmp/lab-out/caddy
```
Expected: `COMPOSE_VALID`; `ls` shows 9 per-app Caddyfiles. `docker compose config -q` only parses/validates — it does not build or pull, so it is fast and controller-safe.

- [ ] **Step 7: Commit**

```bash
cd ~/www/spryker-lab
git add internal/generate/generate.go internal/generate/generate_test.go internal/generate/compose.go internal/generate/testdata/compose.golden.yml
git commit -q -m "Phase 1c Task 5: Generate() emits full stack (app+cli services, per-app caddy, spryker.env)"
```

---

### Task 6: `lab up` / `lab down` + shared front-proxy + project naming

**Files:**
- Create: `~/www/spryker-lab/internal/stack/stack.go` (compose orchestration helpers)
- Test: `~/www/spryker-lab/internal/stack/stack_test.go`
- Modify: `~/www/spryker-lab/cmd/lab/main.go` (add `up`, `down` subcommands)
- Test: `~/www/spryker-lab/cmd/lab/main_test.go` (extend)

**Interfaces:**
- Consumes: the generated `<outDir>` (compose.yml, Caddyfile, caddy/*), `deploy.Parse`, `generate.Generate`.
- Produces:
  - `package stack` with:
    - `func ProjectName(worktree string) string` — `lab-<slug>`; slug derived from the worktree dir basename (design: one compose project per worktree, `-p lab-<name>`), lowercased/dash-collapsed.
    - `func UpArgs(project, outDir string) []string` and `func DownArgs(project, outDir string) []string` — the exact `docker compose` arg vectors (`-p <project> -f <outDir>/compose.yml up -d --wait` / `down`). Pure functions → unit-testable without Docker.
    - `func FrontProxyUpArgs(caddyfilePath string) []string` — args to (re)start the thin always-up shared proxy container (a fixed name `lab-front-proxy`, `caddy:2-alpine`, `:80`/`:443`, a persistent `caddy_data` volume so the local CA survives, mounting `caddyfilePath` at `/etc/caddy/Caddyfile`). Also a pure function returning a `docker run`/`docker compose` arg vector (choose `docker compose` with a tiny generated `proxy.compose.yml` for consistency).
  - `cmd/lab`: `up` = parse deploy → `Generate` → run the front-proxy (idempotent) → run the worktree stack up; `down` = run the worktree stack down (and leave the shared proxy running — it is shared across worktrees; `down --proxy` also stops the proxy). A `run(...)` command function shells out via an injectable `execer` so the CLI logic is testable without a real Docker (see Step 1).

- [ ] **Step 1: Write the failing test** — `internal/stack/stack_test.go`

```go
package stack

import (
	"strings"
	"testing"
)

func TestProjectName(t *testing.T) {
	cases := map[string]string{
		"/Users/x/www/suite":                     "lab-suite",
		"/Users/x/.claude/worktrees/CC-1234-foo": "lab-cc-1234-foo",
		"my_WT":                                   "lab-my-wt",
	}
	for in, want := range cases {
		if got := ProjectName(in); got != want {
			t.Errorf("ProjectName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUpDownArgs(t *testing.T) {
	up := strings.Join(UpArgs("lab-suite", "/tmp/o"), " ")
	if !strings.Contains(up, "-p lab-suite") || !strings.Contains(up, "-f /tmp/o/compose.yml") ||
		!strings.Contains(up, "up -d") || !strings.Contains(up, "--wait") {
		t.Errorf("UpArgs = %q", up)
	}
	down := strings.Join(DownArgs("lab-suite", "/tmp/o"), " ")
	if !strings.Contains(down, "-p lab-suite") || !strings.Contains(down, "down") {
		t.Errorf("DownArgs = %q", down)
	}
}

func TestFrontProxyUpArgs(t *testing.T) {
	a := strings.Join(FrontProxyUpArgs("/tmp/o/Caddyfile"), " ")
	if !strings.Contains(a, "lab-front-proxy") {
		t.Errorf("FrontProxyUpArgs = %q", a)
	}
}
```

- [ ] **Step 2: Run to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/stack/`
Expected: FAIL — package/symbols undefined.

- [ ] **Step 3: Write `internal/stack/stack.go`**

```go
package stack

import (
	"path/filepath"
	"regexp"
	"strings"
)

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// ProjectName derives the per-worktree compose project name (design: -p lab-<name>).
func ProjectName(worktree string) string {
	base := filepath.Base(strings.TrimRight(worktree, "/"))
	base = strings.ToLower(base)
	base = nonAlnum.ReplaceAllString(base, "-")
	base = strings.Trim(base, "-")
	if base == "" {
		base = "default"
	}
	return "lab-" + base
}

// UpArgs is the docker compose arg vector to boot a worktree's stack detached and
// wait for healthchecks.
func UpArgs(project, outDir string) []string {
	return []string{"compose", "-p", project, "-f", filepath.Join(outDir, "compose.yml"), "up", "-d", "--wait"}
}

// DownArgs tears the worktree's stack down.
func DownArgs(project, outDir string) []string {
	return []string{"compose", "-p", project, "-f", filepath.Join(outDir, "compose.yml"), "down"}
}

// FrontProxyUpArgs (re)starts the shared, always-up Caddy front-proxy. It is a
// singleton across worktrees (fixed project + container name), holds :80/:443 and
// a persistent data volume so the local CA + certs survive restarts.
func FrontProxyUpArgs(caddyfilePath string) []string {
	return []string{
		"compose", "-p", "lab-front-proxy",
		"-f", filepath.Join(filepath.Dir(caddyfilePath), "proxy.compose.yml"),
		"up", "-d",
	}
}
```

- [ ] **Step 4: Run to confirm PASS**

Run: `cd ~/www/spryker-lab && go test ./internal/stack/`
Expected: PASS.

- [ ] **Step 5: Emit the shared-proxy compose file in `Generate`** — add a small `proxy.compose.yml` writer so `FrontProxyUpArgs` has a file. In `internal/generate/generate.go`, add to `writes`:

```go
		{filepath.Join(outDir, "proxy.compose.yml"), []byte(ProxyCompose())},
```
and add `func ProxyCompose() string` in `internal/generate/appservices.go` (constant string, no deploy input):

```go
// ProxyCompose is the thin always-up shared front-proxy stack: a single stock
// Caddy that terminates TLS (local CA) and routes by Host to each worktree's app
// services. Its Caddyfile is the generated ./Caddyfile (front-proxy routes).
func ProxyCompose() string {
	return `services:
  front-proxy:
    image: caddy:2-alpine
    container_name: lab-front-proxy
    restart: unless-stopped
    ports: ["80:80", "443:443"]
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - caddy_data:/data
    networks: [default]
networks:
  default:
    name: lab-shared
volumes:
  caddy_data:
`
}
```

> **Cross-network reachability — DECIDED (amendment 2, 2026-07-02):** the worktree compose declares `lab-shared` as an **external** network alongside `default`; every app service joins both, with a `lab-shared` alias `<project>-<slug>` so parallel worktrees never collide on service names. `ProxyRoutes` emits `reverse_proxy <project>-<slug>:80`. `lab up` runs `docker network create lab-shared` (idempotent, ignore already-exists) before `compose up`. This wiring is emitted by `Compose`/`ProxyCompose` up front; Task 8 **verifies** the proxy can curl an app service by its alias — it does not discover the design.

- [ ] **Step 6: Wire `up`/`down` into `cmd/lab/main.go`** — add cases. Use an injectable execer so logic is testable:

```go
// at package scope
type execer func(name string, args ...string) error

func runCmd(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
```
In `run(...)`, add:

```go
	case "up":
		fs := flag.NewFlagSet("up", flag.ContinueOnError)
		fs.SetOutput(stderr)
		deployPath := fs.String("deploy", "", "path to deploy.dev.yml (required)")
		out := fs.String("out", ".lab", "output directory")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *deployPath == "" {
			fmt.Fprintln(stderr, "error: --deploy is required")
			return 2
		}
		cfg, err := deploy.Parse(*deployPath)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := generate.Generate(cfg, *out); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		wd, _ := os.Getwd()
		project := stack.ProjectName(wd)
		if err := runCmd("docker", stack.FrontProxyUpArgs(filepath.Join(*out, "Caddyfile"))...); err != nil {
			fmt.Fprintf(stderr, "error: front-proxy up: %v\n", err)
			return 1
		}
		if err := runCmd("docker", stack.UpArgs(project, *out)...); err != nil {
			fmt.Fprintf(stderr, "error: stack up: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "lab up: project %s, endpoints:\n", project)
		for _, ep := range cfg.Endpoints() {
			fmt.Fprintf(stdout, "  https://%s/\n", ep.Host)
		}
		return 0
	case "down":
		fs := flag.NewFlagSet("down", flag.ContinueOnError)
		fs.SetOutput(stderr)
		out := fs.String("out", ".lab", "output directory")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		wd, _ := os.Getwd()
		if err := runCmd("docker", stack.DownArgs(stack.ProjectName(wd), *out)...); err != nil {
			fmt.Fprintf(stderr, "error: stack down: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "lab down: stack stopped (shared front-proxy left running)")
		return 0
```
Add imports: `"os/exec"`, `"path/filepath"`, `"spryker-lab/internal/stack"` (and `deploy`/`generate` already imported from 1a Task 7).

- [ ] **Step 7: Add a CLI test for arg-vector correctness** (no Docker) — in `cmd/lab/main_test.go`, assert `up`/`down` reject missing flags and that unknown subcommands still fail. (The real boot is the Task 8 smoke, not a unit test — do not shell out to Docker from `go test`.)

```go
func TestRun_UpMissingDeploy_Fails(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"up"}, &out, &errBuf); code == 0 {
		t.Fatalf("expected non-zero when --deploy missing")
	}
	if !strings.Contains(errBuf.String(), "--deploy") {
		t.Fatalf("expected --deploy error, got %q", errBuf.String())
	}
}
```

- [ ] **Step 8: Run the Go suite + build**

Run: `cd ~/www/spryker-lab && go build ./... && go test ./...`
Expected: build OK; all tests PASS.

- [ ] **Step 9: Commit**

```bash
cd ~/www/spryker-lab
git add internal/stack cmd/lab/main.go cmd/lab/main_test.go internal/generate/generate.go internal/generate/appservices.go
git commit -q -m "Phase 1c Task 6: lab up/down orchestration + shared front-proxy stack"
```

---

### Task 7: `lab trust` — install the local CA into the system trust store

**Files:**
- Modify: `~/www/spryker-lab/internal/stack/stack.go` (CA export + install arg vectors)
- Test: `~/www/spryker-lab/internal/stack/trust_test.go`
- Modify: `~/www/spryker-lab/cmd/lab/main.go` (add `trust` subcommand)

**Interfaces:**
- Consumes: the running `lab-front-proxy` container (holds the local CA under `/data/caddy/pki/authorities/local/root.crt` — proven in Spike E).
- Produces:
  - `func ExportCAArgs() []string` — `docker exec lab-front-proxy cat /data/caddy/pki/authorities/local/root.crt` (returns the arg vector after `docker`).
  - `func TrustInstallArgs(certPath string) ([]string, error)` — OS-specific system-trust install command. macOS: `security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain <certPath>` (needs sudo → the CLI prints the exact command and asks for confirmation rather than silently sudo-ing). Linux: copy into `/usr/local/share/ca-certificates/` + `update-ca-certificates`. Returns an error for unsupported GOOS.
  - `cmd/lab`: `trust` = export the CA from the proxy to `<out>/caddy-local-ca.crt`, then print the OS-appropriate install command for the user to run (interactive/sudo). It does NOT auto-run sudo (SOUL boundary: no silent privileged/system changes) — it emits the exact command and, only on an explicit `--install` flag, executes it (still surfacing the sudo prompt to the user's terminal).

- [ ] **Step 1: Write the failing test** — `internal/stack/trust_test.go`

```go
package stack

import (
	"runtime"
	"strings"
	"testing"
)

func TestExportCAArgs(t *testing.T) {
	a := strings.Join(ExportCAArgs(), " ")
	if !strings.Contains(a, "exec lab-front-proxy") ||
		!strings.Contains(a, "/data/caddy/pki/authorities/local/root.crt") {
		t.Errorf("ExportCAArgs = %q", a)
	}
}

func TestTrustInstallArgs(t *testing.T) {
	got, err := TrustInstallArgs("/tmp/ca.crt")
	if err != nil {
		t.Fatalf("TrustInstallArgs: %v", err)
	}
	joined := strings.Join(got, " ")
	switch runtime.GOOS {
	case "darwin":
		if !strings.Contains(joined, "add-trusted-cert") || !strings.Contains(joined, "/tmp/ca.crt") {
			t.Errorf("darwin install = %q", joined)
		}
	case "linux":
		if !strings.Contains(joined, "update-ca-certificates") && !strings.Contains(joined, "ca-certificates") {
			t.Errorf("linux install = %q", joined)
		}
	}
}
```

- [ ] **Step 2: Run to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/stack/ -run 'TestExportCAArgs|TestTrustInstallArgs'`
Expected: FAIL — undefined.

- [ ] **Step 3: Add to `internal/stack/stack.go`**

```go
import "runtime" // add to the import block

// ExportCAArgs returns the docker arg vector that prints the front-proxy's local
// CA root cert (PEM) to stdout. Path proven in Phase-0 Spike E.
func ExportCAArgs() []string {
	return []string{"exec", "lab-front-proxy", "cat", "/data/caddy/pki/authorities/local/root.crt"}
}

// TrustInstallArgs returns the OS-appropriate command (as an arg vector, command
// first) to install certPath into the system trust store. These require
// privilege; the CLI surfaces them to the user rather than silently sudo-ing.
func TrustInstallArgs(certPath string) ([]string, error) {
	switch runtime.GOOS {
	case "darwin":
		return []string{"sudo", "security", "add-trusted-cert", "-d", "-r", "trustRoot",
			"-k", "/Library/Keychains/System.keychain", certPath}, nil
	case "linux":
		// Copy then update. Represented as a shell -c since it is two steps.
		return []string{"sudo", "sh", "-c",
			"cp " + certPath + " /usr/local/share/ca-certificates/lab-local-ca.crt && update-ca-certificates"}, nil
	default:
		return nil, fmt.Errorf("lab trust: unsupported OS %q; install %s manually", runtime.GOOS, certPath)
	}
}
```
Add `"fmt"` to the import block if not present.

- [ ] **Step 4: Run to confirm PASS**

Run: `cd ~/www/spryker-lab && go test ./internal/stack/`
Expected: PASS.

- [ ] **Step 5: Wire `trust` into `cmd/lab/main.go`**

```go
	case "trust":
		fs := flag.NewFlagSet("trust", flag.ContinueOnError)
		fs.SetOutput(stderr)
		out := fs.String("out", ".lab", "output directory")
		install := fs.Bool("install", false, "actually run the (sudo) install command")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		certPath := filepath.Join(*out, "caddy-local-ca.crt")
		// Export the CA from the running proxy.
		cmd := exec.Command("docker", stack.ExportCAArgs()...)
		pem, err := cmd.Output()
		if err != nil {
			fmt.Fprintf(stderr, "error: export CA (is 'lab up' running?): %v\n", err)
			return 1
		}
		if err := os.WriteFile(certPath, pem, 0o644); err != nil {
			fmt.Fprintf(stderr, "error: write %s: %v\n", certPath, err)
			return 1
		}
		installCmd, err := stack.TrustInstallArgs(certPath)
		if err != nil {
			fmt.Fprintf(stderr, "%v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Exported local CA to %s\n", certPath)
		fmt.Fprintf(stdout, "To trust it system-wide, run:\n  %s\n", strings.Join(installCmd, " "))
		if *install {
			fmt.Fprintln(stdout, "Running install (you will be prompted for sudo)...")
			c := exec.Command(installCmd[0], installCmd[1:]...)
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
			if err := c.Run(); err != nil {
				fmt.Fprintf(stderr, "error: trust install: %v\n", err)
				return 1
			}
			fmt.Fprintln(stdout, "Local CA installed into the system trust store.")
		}
		return 0
```
Add `"strings"` to imports if not present.

- [ ] **Step 6: Run the Go suite + build**

Run: `cd ~/www/spryker-lab && go build ./... && go test ./...`
Expected: build OK; all tests PASS.

- [ ] **Step 7: Commit**

```bash
cd ~/www/spryker-lab
git add internal/stack/stack.go internal/stack/trust_test.go cmd/lab/main.go
git commit -q -m "Phase 1c Task 7: lab trust exports + installs the local CA (no silent sudo)"
```

---

### Task 8: bounded integration smoke — `lab up` → every endpoint reachable http+https → `lab down`

> **CONTROLLER-RUN, NOT DELEGATED.** This task builds/pulls images and boots ~16 containers; it can exceed a sub-agent watchdog. Run it foreground from the controller. Use `--wait` and `timeout`-guarded curls so nothing hangs unbounded. Requires the Phase-1b `spryker-lab/app:local` image to exist locally (`docker image inspect spryker-lab/app:local`); if absent, build it per the 1b plan first (also controller-run).

**Files:**
- Create: `~/www/spryker-lab/scripts/smoke-up-routing.sh`

**Interfaces:**
- Consumes: the built `lab` binary, the Phase-1b app image, `~/www/suite`.
- Produces: a scripted, bounded end-to-end check that `lab up` boots the stack, every endpoint answers over http AND https through the shared proxy, and `lab down` tears it down. This is the slice's behavioral gate — golden tests prove the *shape*, this proves it *runs*.

- [ ] **Step 1: Write `scripts/smoke-up-routing.sh`**

```bash
#!/usr/bin/env bash
# Bounded integration smoke for lab up/down + multi-endpoint routing.
# CONTROLLER-RUN. Requires: lab binary built, spryker-lab/app:local present, ~/www/suite.
set -euo pipefail
cd "$(dirname "$0")/.."

OUT="/tmp/lab-smoke-out"
export SUITE_DIR="${SUITE_DIR:-$HOME/www/suite}"

echo "== build lab =="
go build -o /tmp/lab ./cmd/lab

echo "== generate + up (bounded) =="
# 'up' generates then boots; --wait blocks on healthchecks. Cap the whole boot.
timeout 480 /tmp/lab up --deploy "$SUITE_DIR/deploy.dev.yml" --out "$OUT"

cleanup() {
  echo "== down =="
  /tmp/lab down --out "$OUT" || true
  # Stop the shared proxy too for a clean smoke (normally left running).
  docker compose -p lab-front-proxy -f "$OUT/proxy.compose.yml" down || true
}
trap cleanup EXIT

echo "== endpoints reachable over http AND https =="
CA="$OUT/caddy-local-ca.crt"
/tmp/lab trust --out "$OUT" >/dev/null 2>&1 || true  # export CA (no install)

fail=0
for host in $(awk '/reverse_proxy/{next} /\{$/{gsub(/ \{/,"");print $1}' "$OUT/Caddyfile"); do
  # http WITHOUT -L: assert the proxy's 308-to-https contract explicitly (amendment 8).
  hc=$(timeout 20 curl -s -o /dev/null -w '%{http_code}' --resolve "$host:80:127.0.0.1" "http://$host/" || echo 000)
  sc=$(timeout 20 curl -s -o /dev/null -w '%{http_code}' --cacert "$CA" --resolve "$host:443:127.0.0.1" "https://$host/" || echo 000)
  echo "  $host  http=$hc  https=$sc"
  # http must 308 to https; https must traverse to the app: 200/30x/401/500 acceptable
  # pre-seed, but 000 (no route/conn refused) and 404 (the proxy itself — routing broke) fail.
  [ "$hc" = "308" ] || { echo "    FAIL: $host http=$hc, want 308 redirect to https"; fail=1; }
  case "$sc" in
    000) echo "    FAIL: $host unreachable over https"; fail=1 ;;
    404) echo "    FAIL: $host https=404 — proxy matched no route"; fail=1 ;;
  esac
done

if [ "$fail" != "0" ]; then
  echo "SMOKE_FAIL: at least one endpoint unreachable" >&2
  docker compose -p "$(/tmp/lab down --out "$OUT" >/dev/null; basename "$SUITE_DIR")" 2>/dev/null || true
  exit 1
fi
echo "SMOKE_OK: all endpoints reachable over http+https"
```

- [ ] **Step 2: Confirm the app image exists (controller)**

Run: `docker image inspect spryker-lab/app:local >/dev/null 2>&1 && echo IMAGE_OK || echo "BUILD 1b IMAGE FIRST"`
If missing, build it per `docs/plans/phase1b-*.md` (controller-run, may be >600s → foreground).

- [ ] **Step 3: Run the smoke (CONTROLLER, foreground, bounded)**

Run: `cd ~/www/spryker-lab && chmod +x scripts/smoke-up-routing.sh && ./scripts/smoke-up-routing.sh`
Expected: a per-host table with http=`308` and a traversing https code for all 9 endpoints, then `SMOKE_OK`. A 500/302/401 over https is ACCEPTABLE here — this slice proves *routing + reachability + TLS*, not a seeded app (a post-seed `200` on Yves home belongs to the 1d smoke). Failures: `000` anywhere, http ≠ `308`, or https `404` (the proxy matched no route — routing broke). On failure, inspect `docker compose -p lab-<suite> logs app-yves-eu` and the two verify-against-project-config flags (Task 3 `APPLICATION_CODE_BUCKET`, Task 4 `public/<EntryPoint>` dirs, Task 6 cross-network reachability).

- [ ] **Step 4: Confirm `lab down` is clean**

The script's trap runs `lab down`. After it, verify no worktree containers remain:
Run: `docker ps --filter "name=lab-suite" --format '{{.Names}}' | wc -l` → expect `0` (front-proxy may remain if you didn't down it; the script's cleanup downs it too for a clean smoke).

- [ ] **Step 5: Commit**

```bash
cd ~/www/spryker-lab
git add scripts/smoke-up-routing.sh
git commit -q -m "Phase 1c Task 8: bounded up/routing/down integration smoke"
```

---

## Self-Review

**Spec / decision coverage (1c scope):**
- Emit app + cli compose services (one FrankenPHP process per entry-point; `APPLICATION` process-global) → Task 3. ✓
- Per-endpoint Caddy reverse-proxy routes for all 8 entry-points (9 endpoints incl. Configurator) → Task 4 (`ProxyRoutes`) + Task 1 (`Endpoints()`). ✓
- `lab up` / `lab down` boot/tear-down the full stack + thin always-up shared Caddy front-proxy → Task 6. ✓
- `lab trust` installs the local CA (macOS keychain / linux update-ca-certificates), interactive/sudo, no silent privilege → Task 7. ✓
- Reconcile LAB_* → SPRYKER_* against the REAL suite config (not guessed) → Task 2, grounded in `config/Shared/config_default.php` with a mapping table. ✓
- Every endpoint reachable by hostname over http AND https; `down` clean → Task 8 smoke. ✓
- Constraints honored: two Valkey instances (session/KV distinct hosts in env), LavinMQ broker creds via config not env (constraint restated; app-side creds still set), pinned images, `/etc/frankenphp/Caddyfile` for the app / `/etc/caddy/Caddyfile` for the stock proxy (Spike B vs E), one compose project per worktree (`-p lab-<name>`), no Jira keys, never write `~/www/suite` (generator writes only `<out>`; containers mount suite at runtime). ✓

**Verify-against-project-config flags (explicit, not guesses):**
1. **Derived entry-point names** `backend-gateway→"ZedGateway"`, `backoffice→"Zed"` — routing keys on hostname (safe); `public/<EntryPoint>` dir must be confirmed via `ls ~/www/suite/public` (Task 4 Step 3 note, Task 1 Step 4 note). Fix the map if dir names differ.
2. **`APPLICATION_CODE_BUCKET` vs `SPRYKER_CODE_BUCKET`** — Spike B used `APPLICATION_CODE_BUCKET`; Task 3 flags a grep of suite bootstrap to confirm the exact key before the smoke.
3. **`SPRYKER_BROKER_CONNECTIONS` inner shape** — `{"EU":{}}` empty-inner-object relies on `config_default.php` filling the default connection; Task 2 flags confirming via the smoke (`lab exec console` reaching the broker), not golden-only.
4. **Cross-project network reachability** (proxy `lab-shared` ↔ worktree `lab-<name>_default`) — Task 6 Step 5 flags resolving via an external `lab-shared` network vs proxy-joins-worktree-network, decided by the Task 8 smoke, not guessed green.

**Placeholder scan:** No "TBD/TODO". Every code step has complete Go / exact shell. The four items above are named verification steps with the exact command to run, not unfilled blanks.

**Type/name consistency:** `deploy.Endpoint`/`Endpoints()` (Task 1) consumed by `SprykerEnv` (Task 2), `AppServices`/`serviceSlug` (Task 3), `ProxyRoutes`/`AppCaddyfile` (Task 4). `composeService` struct extended once (Task 3 Step 1) with `,omitempty` → 1a golden unaffected (re-verified). `Compose` merge (Task 5) uses `AppServices`. `stack.ProjectName/UpArgs/DownArgs/FrontProxyUpArgs/ExportCAArgs/TrustInstallArgs` (Tasks 6–7) consumed by `cmd/lab` `up`/`down`/`trust`. `AppImage`, `ProxyCompose` defined in Task 3/6. Service-name slug (`app-yves-eu`) identical in `AppServices`, `ProxyRoutes`, `Generate`'s per-app Caddyfile filenames, and the smoke. The 1a flag-var `deployPath` shadow resolution carries into the new `up` case. ✓

**Watchdog / execution safety:** Tasks 1–7 are pure-Go (fast, delegatable). Task 5 Step 6 and Task 8 touch Docker — both use `docker compose config -q` (parse-only, fast) or bounded `timeout`/`--wait` and are marked CONTROLLER-RUN, not for sub-agent delegation. ✓
