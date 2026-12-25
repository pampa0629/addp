package api

import (
	"testing"

	"github.com/addp/model/internal/authorization"
)

func TestModelMaterializationAndDefinitionPermissionMatrix(t *testing.T) {
	keys := make(map[string]struct{}, len(authorization.PermissionKeys()))
	for _, key := range authorization.PermissionKeys() {
		keys[key] = struct{}{}
	}
	for _, permission := range []string{
		authorization.PermissionModelMaterializationExecute,
		authorization.PermissionModelMaterializedTargetDelete,
		authorization.PermissionModelLogicalModelUpdate,
	} {
		if _, ok := keys[permission]; !ok {
			t.Fatalf("permission %q is missing from the active Model manifest", permission)
		}
	}
	for _, forbidden := range []string{"model.write", "model.overwrite", "model.materialization.overwrite"} {
		if _, ok := keys[forbidden]; ok {
			t.Fatalf("unexpected physical overwrite permission %q", forbidden)
		}
	}
}
