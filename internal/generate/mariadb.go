package generate

// MariaDBCnf is the extra config mounted read-only into the database
// sidecar's /etc/mysql/mariadb.conf.d/ (Generate(); the database service's
// volume mount lives in sidecarServices, compose.go). Spryker's schema is
// written for DockerSDK's MariaDB configuration, not the stock mariadb image
// default: utf8mb4's 4 bytes per character shrinks InnoDB's usable index
// width below what several Spryker tables need for a foreign key over a
// long VARCHAR column (e.g. spy_oauth_access_token referencing
// spy_oauth_client.identifier) — InnoDB refuses to create that constraint at
// all ("Foreign key constraint is incorrectly formed", errno 150).
// Reproducing DockerSDK's charset/collation/sql-mode makes the unmodified
// schema installable again. max_allowed_packet /
// innodb_flush_log_at_trx_commit / innodb_log_file_size are DockerSDK's
// proven settings for importing a large SQL dump quickly — Phase 1d's
// snapshot restore is exactly that workload.
func MariaDBCnf() string {
	return `[mysqld]
character-set-server=utf8
collation-server=utf8_general_ci
sql-mode=STRICT_ALL_TABLES
max_allowed_packet=64M
innodb_flush_log_at_trx_commit=2
innodb_log_file_size=256M

[mysqldump]
max_allowed_packet=64M
`
}
