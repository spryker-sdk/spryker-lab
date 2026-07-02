package deploy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParse_RealisticFixture(t *testing.T) {
	c, err := Parse("testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c.Environment != "docker.dev" {
		t.Errorf("Environment = %q, want docker.dev", c.Environment)
	}
	if c.Services.Database.Engine != "mysql" || c.Services.Database.Version != "mariadb-11.8" {
		t.Errorf("Database = %+v", c.Services.Database)
	}
	if c.Services.Database.Root.Username != "root" || c.Services.Database.Root.Password != "secret" {
		t.Errorf("Database.Root = %+v", c.Services.Database.Root)
	}
	if c.Services.Broker.API.Username != "spryker" || c.Services.Broker.API.Password != "secret" {
		t.Errorf("Broker.API = %+v", c.Services.Broker.API)
	}
	eu, ok := c.Regions["EU"]
	if !ok {
		t.Fatal("region EU missing")
	}
	if eu.Services.Database.Database != "eu-docker" || eu.Services.Database.Username != "spryker" {
		t.Errorf("EU.Database = %+v", eu.Services.Database)
	}
	// namespace: 1 (int in YAML) and eu_search (string) must both parse to text.
	if got := string(eu.Services.KeyValueStore.Namespace); got != "1" {
		t.Errorf("KeyValueStore.Namespace = %q, want 1", got)
	}
	if got := string(eu.Services.Search.Namespace); got != "eu_search" {
		t.Errorf("Search.Namespace = %q, want eu_search", got)
	}
}

func TestParse_NoRegions_Errors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "no-regions.yml")
	content := "environment: docker.dev\nservices:\n  database:\n    engine: mysql\n    version: mariadb-11.8\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(path); err == nil {
		t.Fatal("expected error for deploy file with no regions")
	}
}
