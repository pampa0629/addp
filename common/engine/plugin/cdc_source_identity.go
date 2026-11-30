package plugin

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

// CDCSourceIdentity computes the non-secret address identity stored with a capture generation.
// MySQL connectors select the captured database from the table locator.
func CDCSourceIdentity(provider string, info ConnectionInfo, mysqlDatabase string) (database, fingerprint string) {
	port := GetInt(info, "port")
	var defaultPort int
	switch provider {
	case "postgresql":
		database, defaultPort = GetString(info, "database"), 5432
	case "mysql":
		database, defaultPort = mysqlDatabase, 3306
	case "oracle":
		database, defaultPort = GetString(info, "service_name"), 1521
	default:
		return "", ""
	}
	if port == 0 {
		port = defaultPort
	}
	database = strings.TrimSpace(database)
	host := strings.ToLower(strings.TrimSpace(NormalizeHost(GetString(info, "host"))))
	identity := fmt.Sprintf("%s:%d/%s", host, port, database)
	return database, fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
}
