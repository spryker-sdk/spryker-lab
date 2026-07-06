package generate

import (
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
	Volumes     []string          `yaml:"volumes,omitempty"`
	WorkingDir  string            `yaml:"working_dir,omitempty"`
	DependsOn   []string          `yaml:"depends_on,omitempty"`
	Networks    []string          `yaml:"networks,omitempty"`
	Restart     string            `yaml:"restart,omitempty"`
	Healthcheck *composeHealth    `yaml:"healthcheck,omitempty"`
	// Profiles gates a service behind `docker compose --profile <name> ...`
	// (Task 4's one-shot "assets" builder): compose never starts a
	// profile-gated service on a bare `up`/`up --wait`, only on an explicit
	// `--profile <name> run|up` naming it.
	Profiles []string `yaml:"profiles,omitempty"`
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
}

// sidecarServices builds the backing-service sidecar map from the deploy
// file (the Phase-1a body of Compose, factored out so Compose can merge in
// AppServices before marshaling).
func sidecarServices(c *deploy.Config) (map[string]composeService, error) {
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
			Healthcheck: &composeHealth{
				Test:     []string{"CMD", "mariadb-admin", "ping", "-h", "localhost", "-uroot", "-p" + c.Services.Database.Root.Password},
				Interval: "10s", Timeout: "5s", Retries: 12,
			},
		},
		"session": {
			Image:   SessionImage,
			Command: []string{"valkey-server", "--save", "1", "1", "--dir", "/data"},
		},
		"key_value_store": {
			Image:   KeyValueStoreImage,
			Command: []string{"valkey-server", "--save", "1", "1", "--dir", "/data"},
		},
		"broker": {
			Image: BrokerImage,
		},
		"search": {
			Image: SearchImage,
			Environment: map[string]string{
				"discovery.type":          "single-node",
				"DISABLE_SECURITY_PLUGIN": "true",
				"OPENSEARCH_JAVA_OPTS":    "-Xms256m -Xmx256m",
			},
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
// (ProxyCompose, Task 6).
func Compose(c *deploy.Config) ([]byte, error) {
	services, err := sidecarServices(c)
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
	}
	return yaml.Marshal(cf)
}
