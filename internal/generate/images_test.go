package generate

import "testing"

func TestDatabaseImage(t *testing.T) {
	cases := []struct {
		engine, version, want string
		wantErr               bool
	}{
		{"mysql", "mariadb-11.8", "mariadb:11.8", false},
		{"mariadb", "mariadb-10.4", "mariadb:10.4", false},
		{"postgres", "", "postgres:17-alpine", false},
		{"oracle", "", "", true},
	}
	for _, c := range cases {
		got, err := DatabaseImage(c.engine, c.version)
		if c.wantErr {
			if err == nil {
				t.Errorf("DatabaseImage(%q,%q): expected error", c.engine, c.version)
			}
			continue
		}
		if err != nil {
			t.Errorf("DatabaseImage(%q,%q): %v", c.engine, c.version, err)
		}
		if got != c.want {
			t.Errorf("DatabaseImage(%q,%q) = %q, want %q", c.engine, c.version, got, c.want)
		}
	}
}

func TestPinnedImages(t *testing.T) {
	if BrokerImage != "cloudamqp/lavinmq:2.0.0" {
		t.Errorf("BrokerImage = %q", BrokerImage)
	}
	if SessionImage != "valkey/valkey:8-alpine" || KeyValueStoreImage != "valkey/valkey:8-alpine" {
		t.Errorf("valkey images wrong: %q / %q", SessionImage, KeyValueStoreImage)
	}
	if SearchImage != "opensearchproject/opensearch:1.3.20" {
		t.Errorf("SearchImage = %q", SearchImage)
	}
}
