package generate

import (
	"fmt"
	"strings"

	"spryker-lab/internal/deploy"
)

// Env emits the Lab service-connection contract. Keys are Lab-internal (LAB_*);
// mapping them to Spryker's exact SPRYKER_* runtime variables happens in Phase 1c
// against the real project config. Order is fixed for deterministic output.
func Env(c *deploy.Config) string {
	// The single region's DB block carries the app database name + creds.
	var db deploy.RegionDatabase
	for _, r := range c.Regions {
		db = r.Services.Database
		break
	}
	lines := [][2]string{
		{"# Lab service-connection contract (LAB_*). Reconciled to SPRYKER_* in Phase 1c.", ""},
		{"APPLICATION_ENV", c.Environment},
		{"LAB_DB_ENGINE", c.Services.Database.Engine},
		{"LAB_DB_HOST", "database"},
		{"LAB_DB_PORT", "3306"},
		{"LAB_DB_DATABASE", db.Database},
		{"LAB_DB_USERNAME", db.Username},
		{"LAB_DB_PASSWORD", db.Password},
		{"LAB_SESSION_HOST", "session"},
		{"LAB_SESSION_PORT", "6379"},
		{"LAB_KEY_VALUE_STORE_HOST", "key_value_store"},
		{"LAB_KEY_VALUE_STORE_PORT", "6379"},
		{"LAB_BROKER_HOST", "broker"},
		{"LAB_BROKER_PORT", "5672"},
		{"LAB_BROKER_API_HOST", "broker"},
		{"LAB_BROKER_API_PORT", "15672"},
		{"LAB_BROKER_API_USERNAME", c.Services.Broker.API.Username},
		{"LAB_BROKER_API_PASSWORD", c.Services.Broker.API.Password},
		{"LAB_SEARCH_HOST", "search"},
		{"LAB_SEARCH_PORT", "9200"},
		{"LAB_MAIL_HOST", "mail"},
		{"LAB_MAIL_PORT", "1025"},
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
