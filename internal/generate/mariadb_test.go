package generate

import (
	"os"
	"strings"
	"testing"
)

func TestMariaDBCnf_Golden(t *testing.T) {
	got := MariaDBCnf()
	golden := "testdata/mariadb.cnf.golden"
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
		t.Errorf("mariadb.cnf mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// TestMariaDBCnf_SchemaCompatSettings proves the emitted file carries the
// exact schema-compatibility settings DockerSDK's proven config uses
// (~/www/suite/docker/context/mysql/mariadb-11.8/my.cnf) — without these,
// MariaDB's stock utf8mb4 default breaks Spryker's long-VARCHAR foreign keys
// (e.g. spy_oauth_access_token -> spy_oauth_client) with InnoDB errno 150.
func TestMariaDBCnf_SchemaCompatSettings(t *testing.T) {
	got := MariaDBCnf()
	for _, want := range []string{
		"[mysqld]",
		"character-set-server=utf8",
		"collation-server=utf8_general_ci",
		"sql-mode=STRICT_ALL_TABLES",
		"max_allowed_packet=64M",
		"innodb_flush_log_at_trx_commit=2",
		"innodb_log_file_size=256M",
		"[mysqldump]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("MariaDBCnf() missing %q:\n%s", want, got)
		}
	}
}

// TestMariaDBCnf_NoUtf8mb4 proves the emitted config never reintroduces the
// stock utf8mb4 default this file exists to override.
func TestMariaDBCnf_NoUtf8mb4(t *testing.T) {
	got := MariaDBCnf()
	if strings.Contains(got, "utf8mb4") {
		t.Errorf("MariaDBCnf() must not reference utf8mb4:\n%s", got)
	}
}
