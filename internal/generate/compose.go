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
}

type composeFile struct {
	Services map[string]composeService `yaml:"services"`
}

// Compose builds the backing-service sidecar stack from the deploy file. It does
// NOT emit the app or cli containers or per-endpoint routing (Phase 1b/1c).
func Compose(c *deploy.Config) ([]byte, error) {
	dbImage, err := DatabaseImage(c.Services.Database.Engine, c.Services.Database.Version)
	if err != nil {
		return nil, err
	}
	// The single region's DB block carries the app database name + creds.
	db := c.PrimaryRegion().Services.Database

	cf := composeFile{Services: map[string]composeService{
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
	}}
	return yaml.Marshal(cf)
}
