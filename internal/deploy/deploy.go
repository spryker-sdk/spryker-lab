package deploy

import (
	"fmt"
	"os"
	"sort"

	"gopkg.in/yaml.v3"
)

// Scalar holds any YAML scalar (int or string) as its text form, so fields like
// key_value_store.namespace (an int, e.g. 1) and search.namespace (a string,
// e.g. eu_search) both parse without type errors.
type Scalar string

func (s *Scalar) UnmarshalYAML(value *yaml.Node) error {
	*s = Scalar(value.Value)
	return nil
}

type Credentials struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

type Service struct {
	Engine  string      `yaml:"engine"`
	Version string      `yaml:"version"`
	Root    Credentials `yaml:"root"`
	API     Credentials `yaml:"api"`
}

type Services struct {
	Database      Service `yaml:"database"`
	Broker        Service `yaml:"broker"`
	Session       Service `yaml:"session"`
	KeyValueStore Service `yaml:"key_value_store"`
	Search        Service `yaml:"search"`
	MailCatcher   Service `yaml:"mail_catcher"`
}

type RegionDatabase struct {
	Database string `yaml:"database"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

type Namespaced struct {
	Namespace Scalar `yaml:"namespace"`
}

type RegionServices struct {
	Database      RegionDatabase `yaml:"database"`
	Broker        Namespaced     `yaml:"broker"`
	KeyValueStore Namespaced     `yaml:"key_value_store"`
	Search        Namespaced     `yaml:"search"`
}

type Region struct {
	Services RegionServices `yaml:"services"`
}

type PHP struct {
	EnabledExtensions []string          `yaml:"enabled-extensions"`
	Ini               map[string]string `yaml:"ini"`
}

type Image struct {
	Tag string `yaml:"tag"`
	PHP PHP    `yaml:"php"`
}

// Config is the parsed subset of a Spryker deploy.dev.yml that Lab needs.
type Config struct {
	Namespace   string            `yaml:"namespace"`
	Tag         string            `yaml:"tag"`
	Environment string            `yaml:"environment"`
	Image       Image             `yaml:"image"`
	Regions     map[string]Region `yaml:"regions"`
	Services    Services          `yaml:"services"`
}

// Parse reads and validates a deploy file into a Config.
func Parse(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read deploy file: %w", err)
	}
	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("parse deploy file: %w", err)
	}
	if c.Services.Database.Engine == "" {
		return nil, fmt.Errorf("deploy file has no services.database.engine")
	}
	if len(c.Regions) == 0 {
		return nil, fmt.Errorf("deploy file has no regions")
	}
	return &c, nil
}

// PrimaryRegion returns the region selected deterministically by the
// lexicographically smallest key. Phase 1a targets a single region; if a deploy
// file declares more than one, the smallest key is chosen deterministically
// rather than by random map-iteration order.
func (c *Config) PrimaryRegion() Region {
	keys := make([]string, 0, len(c.Regions))
	for k := range c.Regions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return c.Regions[keys[0]]
}
