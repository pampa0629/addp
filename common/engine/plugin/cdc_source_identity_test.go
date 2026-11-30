package plugin

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestCaptureSourceFingerprintSurvivesCredentialRotation(t *testing.T) {
	for _, tc := range []struct{ provider, key, database, address string }{
		{"postgresql", "database", "business", "capture.example:5432/business"},
		{"mysql", "database", "captured_db", "capture.example:3306/captured_db"},
		{"oracle", "service_name", "PDB1", "capture.example:1521/PDB1"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			info := ConnectionInfo{"host": "CAPTURE.example", tc.key: tc.database, "user": "old", "password": "old"}
			if tc.provider == "mysql" {
				info["database"] = "connection_default"
			}
			for _, credential := range []string{"old", "rotated"} {
				info["user"], info["password"] = credential, credential
				database, hash := CDCSourceIdentity(tc.provider, info, tc.database)
				if database != tc.database || hash != fmt.Sprintf("%x", sha256.Sum256([]byte(tc.address))) {
					t.Fatal("changed capture address identity")
				}
			}
		})
	}
}
