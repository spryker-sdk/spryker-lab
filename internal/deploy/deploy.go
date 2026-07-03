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

// RegionMailSender is the region's outbound-mail identity, source of
// SPRYKER_MAIL_SENDER_EMAIL/_NAME (MailConstants::SENDER_EMAIL/NAME).
type RegionMailSender struct {
	Name  string `yaml:"name"`
	Email string `yaml:"email"`
}

type RegionMail struct {
	Sender RegionMailSender `yaml:"sender"`
}

type RegionServices struct {
	Mail          RegionMail     `yaml:"mail"`
	Database      RegionDatabase `yaml:"database"`
	Broker        Namespaced     `yaml:"broker"`
	KeyValueStore Namespaced     `yaml:"key_value_store"`
	Search        Namespaced     `yaml:"search"`
}

// Store is a single store under a region (e.g. DE). The MVP is single-store;
// the map lets a later multi-store slice carry per-store config without a
// model change.
type Store struct{}

type Region struct {
	Services RegionServices   `yaml:"services"`
	Stores   map[string]Store `yaml:"stores"`
}

type PHP struct {
	EnabledExtensions []string          `yaml:"enabled-extensions"`
	Ini               map[string]string `yaml:"ini"`
}

// Image.Environment carries the deploy file's image.environment map — mixed
// scalar types (bool SPRYKER_DYNAMIC_STORE_MODE, string SPRYKER_YVES_HOST_EU,
// int ..._PORT keys, ...), hence Scalar values, matching the Namespaced
// pattern above.
type Image struct {
	Tag         string            `yaml:"tag"`
	PHP         PHP               `yaml:"php"`
	Environment map[string]Scalar `yaml:"environment"`
}

// Config is the parsed subset of a Spryker deploy.dev.yml that Lab needs.
type Config struct {
	Namespace   string            `yaml:"namespace"`
	Tag         string            `yaml:"tag"`
	Environment string            `yaml:"environment"`
	Image       Image             `yaml:"image"`
	Regions     map[string]Region `yaml:"regions"`
	Services    Services          `yaml:"services"`
	Groups      map[string]Group  `yaml:"groups"`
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

// DefaultStore returns the Spryker store key used for APPLICATION_STORE — the
// legacy per-store identity some framework code paths still require even when
// SPRYKER_DYNAMIC_STORE_MODE is on.
//
// It is config-driven: the primary region (PrimaryRegion — deterministic,
// lexicographically smallest region key) may declare a "stores" map, and if
// it does, the first store key wins. "First" means the lexicographically
// smallest key (sorted), never map/document order: a YAML mapping decoded
// into a Go map carries no reliable iteration order, so sorting is the only
// deterministic choice without hand-rolling an ordered YAML decode.
//
// Most deploy files declare no stores at all — the real
// ~/www/suite/deploy.dev.yml's EU region carries no "stores" key whatsoever
// (confirmed by reading it directly). In that case the region code is NOT a
// usable fallback: "EU" is a region, not a store, and setting
// APPLICATION_STORE=EU would regress the passing Phase 1c integration smoke.
// Instead the fallback is the fixed string "DE": the suite's
// config/Shared/stores.php names DE as the base store template that every
// other store (AT, US) extends, so it is the correct, stable single default
// regardless of which region is primary. In dynamic-store mode,
// config_default.php's day-to-day namespace resolution already keys off
// SPRYKER_CURRENT_REGION, not APPLICATION_STORE, so this fallback does not
// disagree with that path — it only satisfies the framework code that still
// expects a real store key.
//
// With zero regions (a Config{} built directly rather than via Parse, which
// itself rejects zero regions) this returns "" — there is no region to be
// primary and no sensible store to default to.
//
// Defined once here so the app services (Phase 1c) and the cli service
// (Phase 1e) never disagree.
func (c *Config) DefaultStore() string {
	if len(c.Regions) == 0 {
		return ""
	}
	region := c.PrimaryRegion()
	if len(region.Stores) == 0 {
		return "DE"
	}
	storeNames := make([]string, 0, len(region.Stores))
	for name := range region.Stores {
		storeNames = append(storeNames, name)
	}
	sort.Strings(storeNames)
	return storeNames[0]
}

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
	Applications map[string]Application `yaml:"applications"`
}

// Endpoint is the flattened, output-ready view consumed by the generator.
type Endpoint struct {
	Host             string
	Application      string
	EntryPoint       string
	Region           string
	SessionNamespace string
}

// EntryPointForApplication derives the Spryker front-controller entry-point name
// for an application when the deploy file does not set one explicitly. These map
// application -> the entry-point directory Spryker serves for it. Exported so
// Phase 1c's SprykerEnv reconciliation (internal/generate) can also use it to
// pick an application's CANONICAL endpoint when it declares more than one
// (e.g. "yves" carries both the real storefront and a "Configurator" demo
// endpoint under an explicit, different entry-point override).
//
// yves/merchant-portal/backoffice/backend-gateway/glue/glue-storefront/
// glue-backend/zed are all confirmed against the real suite's public/
// front-controller directories (Yves, MerchantPortal, Backoffice,
// BackendGateway, Glue, GlueStorefront, GlueBackend, BackendApi all exist
// verbatim; `ls ~/www/suite/public`) and cross-checked against
// deploy.web.yml's own `entry-point: Backoffice` / `entry-point:
// BackendGateway` overrides for the equivalent applications.
func EntryPointForApplication(app string) string {
	switch app {
	case "yves":
		return "Yves"
	case "merchant-portal":
		return "MerchantPortal"
	case "backoffice":
		return "Backoffice"
	case "backend-gateway":
		return "BackendGateway"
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
					entry = EntryPointForApplication(app.Application)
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
	sort.SliceStable(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out
}
