package generate

import (
	"fmt"
	"strings"
)

// Pinned sidecar images (Phase-0 decisions). Broker substitutes LavinMQ for the
// deploy file's declared RabbitMQ, on the same AMQP 0-9-1 + management-API contract.
const (
	BrokerImage        = "cloudamqp/lavinmq:2.0.0"
	SessionImage       = "valkey/valkey:8-alpine"
	KeyValueStoreImage = "valkey/valkey:8-alpine"
	SearchImage        = "opensearchproject/opensearch:1.3.20"
	MailImage          = "axllent/mailpit:latest" // non-persistent sink; pin in a later slice
)

// DatabaseImage maps the deploy file's database engine/version to a pinned image.
func DatabaseImage(engine, version string) (string, error) {
	switch engine {
	case "mysql", "mariadb":
		v := strings.TrimPrefix(version, "mariadb-")
		if v == "" {
			v = "11.8"
		}
		return "mariadb:" + v, nil
	case "postgres":
		return "postgres:17-alpine", nil
	default:
		return "", fmt.Errorf("unsupported database engine %q", engine)
	}
}
