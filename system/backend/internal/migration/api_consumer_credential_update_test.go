package migration

import (
	"io/fs"
	"strings"
	"testing"
)

func TestAPIConsumerCredentialUpdateMigrationAddsPermissionAndAdministratorBinding(t *testing.T) {
	data, err := fs.ReadFile(EmbeddedSQL, "sql/000366_iam_api_consumer_credential_update.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(data)
	for _, fragment := range []string{
		"iam.api_consumer_credential.update",
		"tenant.administrator",
		"authorization_version = principal.authorization_version + 1",
	} {
		if !strings.Contains(sql, fragment) {
			t.Fatalf("migration missing %q", fragment)
		}
	}
}
