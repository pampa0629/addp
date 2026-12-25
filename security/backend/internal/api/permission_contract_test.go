package api

import (
	"testing"

	"github.com/addp/security/internal/authorization"
)

func TestSecurityUserAndServiceWritePermissionMatrix(t *testing.T) {
	keys := make(map[string]struct{}, len(authorization.PermissionKeys()))
	for _, key := range authorization.PermissionKeys() {
		keys[key] = struct{}{}
	}
	for _, permission := range []string{
		authorization.PermissionSecurityFindingUpdate,
		authorization.PermissionSecurityProtectionProjectionUpdate,
		authorization.PermissionSecurityAssessmentUpdate,
	} {
		if _, ok := keys[permission]; !ok {
			t.Fatalf("permission %q is missing from the active Security manifest", permission)
		}
	}
	for _, forbidden := range []string{
		"security.sensitive_data_discovery.execute",
		"security.sensitive_data_discovery.overwrite",
		"security.protection_projection.overwrite",
	} {
		if _, ok := keys[forbidden]; ok {
			t.Fatalf("unexpected user discovery or projection overwrite permission %q", forbidden)
		}
	}
}
