package generate

import (
	"path/filepath"

	"gopkg.in/yaml.v3"

	"spryker-lab/internal/deploy"
)

type composeHealth struct {
	Test     []string `yaml:"test"`
	Interval string   `yaml:"interval,omitempty"`
	Timeout  string   `yaml:"timeout,omitempty"`
	Retries  int      `yaml:"retries,omitempty"`
}

type composeService struct {
	Image       string            `yaml:"image"`
	Command     []string          `yaml:"command,omitempty"`
	Environment map[string]string `yaml:"environment,omitempty"`
	// EnvFile names compose-spec's `env_file` sources, relative to the
	// compose file's own directory (same "./" form as the Caddyfile/crontab/
	// mariadb.cnf mounts below). Generate() writes the generated app secrets
	// (EnsureAppSecrets) into env/spryker.env alongside compose.yml — a
	// service only picks those secrets up by listing that path here;
	// otherwise the file is written but never consumed (the bug this field
	// fixes: SPRYKER_CUSTOMER_REMEMBER_ME_SECRET etc. silently empty in every
	// container). Compose's own precedence (`environment:` wins over
	// `env_file:` on overlapping keys) keeps the per-endpoint inline values
	// above authoritative.
	EnvFile    []string `yaml:"env_file,omitempty"`
	Volumes    []string `yaml:"volumes,omitempty"`
	WorkingDir string   `yaml:"working_dir,omitempty"`
	DependsOn  []string `yaml:"depends_on,omitempty"`
	// Networks uses compose-spec's MAPPING form (`networks: {default: null}`)
	// rather than the list form, because the single app service needs
	// per-network aliases: it claims the retired per-endpoint service slugs
	// (app-yves-eu, app-backend-gateway-eu, ...) so SprykerEnv's inter-app
	// hosts keep resolving on the compose network (Phase 2 consolidation). A
	// nil *serviceNetwork marshals as `null`, compose-spec's plain-attachment
	// spelling.
	Networks    map[string]*serviceNetwork `yaml:"networks,omitempty"`
	Restart     string                     `yaml:"restart,omitempty"`
	Healthcheck *composeHealth             `yaml:"healthcheck,omitempty"`
	// Profiles gates a service behind `docker compose --profile <name> ...`
	// (Task 4's one-shot "assets" builder): compose never starts a
	// profile-gated service on a bare `up`/`up --wait`, only on an explicit
	// `--profile <name> run|up` naming it.
	Profiles []string `yaml:"profiles,omitempty"`
}

// serviceNetwork is one service-level network attachment (the value side of
// composeService.Networks' mapping form). Aliases adds compose network
// aliases — extra DNS names other containers on that network resolve to this
// service.
type serviceNetwork struct {
	Aliases []string `yaml:"aliases,omitempty"`
}

// composeNetwork is a top-level compose network declaration. The zero value
// ({}) is a plain lab-private bridge network; External marks a network that
// must already exist (created by `lab up`, not by compose) — used for the
// shared "lab-shared" network the front-proxy routes over (amendment 2).
type composeNetwork struct {
	External bool `yaml:"external,omitempty"`
}

type composeFile struct {
	Services map[string]composeService `yaml:"services"`
	Networks map[string]composeNetwork `yaml:"networks,omitempty"`
	// Volumes declares named volumes (currently only the assets builder's
	// npm cache); a nil value marshals as `null`, compose's plain declaration.
	Volumes map[string]*struct{} `yaml:"volumes,omitempty"`
}

// DataDirStoreKeys names the four datastore sidecars whose data dirs get a
// host-bound bind mount under <dataDir>/<key> (Task 0 / Phase 1d's snapshot
// contract: a golden set needs a host-reachable dir to snapshot/seed, which
// an anonymous container volume never gives it). The broker is deliberately
// excluded — its state is re-created by broker-init every `lab up`, never
// carried in a golden snapshot. cmd/lab's `up` handler (labDataDir()) must
// os.MkdirAll exactly these subdirectories before compose up, since
// MariaDB/OpenSearch initialize an empty dir fine but require the dir itself
// to already exist.
var DataDirStoreKeys = []string{"db", "session", "key_value_store", "os"}

// dataDirVolume renders one sidecar's data-dir bind mount as a literal
// absolute host path, e.g. "/home/x/.lab/data/lab-suite/db:/var/lib/mysql" —
// deliberately NOT "${...}" runtime interpolation: the generated compose is
// already machine-specific via digest pinning, and an unset var at
// `docker compose exec` time would silently break the mount instead of
// failing loudly at generate time.
func dataDirVolume(dataDir, key, containerPath string) string {
	return filepath.Join(dataDir, key) + ":" + containerPath
}

// sidecarServices builds the backing-service sidecar map from the deploy
// file (the Phase-1a body of Compose, factored out so Compose can merge in
// AppServices before marshaling). dataDir is the caller-resolved absolute
// host dir backing DataDirStoreKeys' bind mounts (see Compose).
func sidecarServices(c *deploy.Config, dataDir string) (map[string]composeService, error) {
	dbImage, err := DatabaseImage(c.Services.Database.Engine, c.Services.Database.Version)
	if err != nil {
		return nil, err
	}
	// The single region's DB block carries the app database name + creds.
	db := c.PrimaryRegion().Services.Database

	return map[string]composeService{
		"database": {
			Image: dbImage,
			Environment: map[string]string{
				"MARIADB_ROOT_PASSWORD": c.Services.Database.Root.Password,
				"MARIADB_DATABASE":      db.Database,
				"MARIADB_USER":          db.Username,
				"MARIADB_PASSWORD":      db.Password,
			},
			Volumes: []string{
				dataDirVolume(dataDir, "db", "/var/lib/mysql"),
				// MariaDBCnf (mariadb.go) reproduces DockerSDK's
				// schema-compatible charset/collation/sql-mode — the stock
				// image's utf8mb4 default breaks long-VARCHAR foreign keys
				// (e.g. spy_oauth_access_token -> spy_oauth_client) with
				// InnoDB errno 150. Mounted the same relative-to-outDir way
				// the per-app Caddyfiles and the crontab are (Generate()
				// writes it alongside compose.yml).
				"./mariadb.cnf:/etc/mysql/mariadb.conf.d/zz-lab.cnf:ro",
			},
			Healthcheck: &composeHealth{
				Test:     []string{"CMD", "mariadb-admin", "ping", "-h", "localhost", "-uroot", "-p" + c.Services.Database.Root.Password},
				Interval: "10s", Timeout: "5s", Retries: 12,
			},
		},
		"session": {
			Image:   SessionImage,
			Command: []string{"valkey-server", "--save", "1", "1", "--dir", "/data"},
			Volumes: []string{dataDirVolume(dataDir, "session", "/data")},
		},
		"key_value_store": {
			Image:   KeyValueStoreImage,
			Command: []string{"valkey-server", "--save", "1", "1", "--dir", "/data"},
			Volumes: []string{dataDirVolume(dataDir, "key_value_store", "/data")},
		},
		"broker": {
			Image: BrokerImage,
			// Boot the application broker user as a remote-capable
			// administrator: RabbitMQ restricts only the built-in "guest"
			// account to loopback, so broker-init can't bootstrap over the
			// compose network as guest the way it did against LavinMQ. Seeding
			// RABBITMQ_DEFAULT_USER/PASS with the deploy file's broker API creds
			// creates that user (administrator-tagged, remotely reachable) when
			// the broker boots on a pristine mnesia dir. broker-init then
			// authenticates as it to create the vhost, grant permissions, and
			// declare queues. RABBITMQ_DEFAULT_* is honoured only on a pristine
			// data dir; the rabbitmq image declares an anonymous VOLUME for
			// /var/lib/rabbitmq, so a recreate onto a migrated volume can skip
			// it — harmless because broker-init re-PUTs the user/vhost/perms
			// idempotently every `lab up` regardless. The vhost itself is left
			// to broker-init (not RABBITMQ_DEFAULT_VHOST) so provisioning stays
			// broker-agnostic and matches the 1d snapshot model (broker state
			// re-created on boot, never carried in the snapshot).
			Environment: map[string]string{
				"RABBITMQ_DEFAULT_USER": c.Services.Broker.API.Username,
				"RABBITMQ_DEFAULT_PASS": c.Services.Broker.API.Password,
			},
			// RabbitMQ ships no baked HEALTHCHECK (LavinMQ did), so add one or
			// `up --wait` treats the broker as ready the moment the container
			// starts — before the node and its management listener (:15672,
			// which broker-init curls) actually accept connections. The probe
			// checks both the AMQP (5672) and management (15672) listeners with
			// nc, NOT rabbitmq-diagnostics: the diagnostics CLI boots a whole
			// Erlang VM per probe, which at a 10s interval kept the broker
			// container's CPU permanently hot (observed live, 2026-07-10 —
			// docker stats snapshots caught it at ~58%). TCP connects cost
			// nothing, so the interval can also drop to 5s for faster
			// `up --wait` gating.
			Healthcheck: &composeHealth{
				Test:     []string{"CMD-SHELL", "nc -z 127.0.0.1 5672 && nc -z 127.0.0.1 15672"},
				Interval: "5s", Timeout: "3s", Retries: 30,
			},
		},
		"search": {
			Image: SearchImage,
			Environment: map[string]string{
				"discovery.type":          "single-node",
				"DISABLE_SECURITY_PLUGIN": "true",
				// Explicit, not left at the image's own default (amendment
				// 10): the golden build/seeded boot must set the heap
				// deliberately. 512m is the amendment's starting point,
				// adjusted later from measurement evidence.
				"OPENSEARCH_JAVA_OPTS": "-Xms512m -Xmx512m",
			},
			Volumes: []string{dataDirVolume(dataDir, "os", "/usr/share/opensearch/data")},
		},
		"mail": {
			Image: MailImage,
		},
	}, nil
}

// pinImages resolves every service's Image field to a locally-pinned
// "<ref>@sha256:..." reference via ResolveImageDigest (amendment 6) —
// Generate() must never emit an unpinned, driftable image ref. Resolution is
// memoized per unique ref, since AppImage is shared by every app + cli
// service.
func pinImages(services map[string]composeService) error {
	cache := map[string]string{}
	for name, svc := range services {
		pinned, ok := cache[svc.Image]
		if !ok {
			var err error
			pinned, err = ResolveImageDigest(svc.Image)
			if err != nil {
				return err
			}
			cache[svc.Image] = pinned
		}
		svc.Image = pinned
		services[name] = svc
	}
	return nil
}

// Compose builds the full worktree compose file: the backing-service
// sidecars merged with the per-endpoint app services + the cli service
// (AppServices), every image pinned to a local digest, and the top-level
// networks block declaring both the private "default" network and the
// external "lab-shared" network the shared front-proxy routes over
// (amendment 2). It does NOT emit the shared front-proxy's own stack
// (ProxyCompose, Task 6). dataDir is the absolute host dir under which the
// four datastore sidecars' data dirs are bind-mounted (DataDirStoreKeys) —
// the caller (cmd/lab's labDataDir()) resolves it once from LAB_DATA_DIR or
// $HOME/.lab/data/<project>.
func Compose(c *deploy.Config, dataDir string) ([]byte, error) {
	services, err := sidecarServices(c, dataDir)
	if err != nil {
		return nil, err
	}
	for name, svc := range AppServices(c) {
		services[name] = svc
	}
	services["assets"] = AssetsService()
	if err := pinImages(services); err != nil {
		return nil, err
	}
	cf := composeFile{
		Services: services,
		Networks: map[string]composeNetwork{
			"default":    {},
			"lab-shared": {External: true},
		},
		Volumes: map[string]*struct{}{npmCacheVolume: nil},
	}
	return yaml.Marshal(cf)
}
