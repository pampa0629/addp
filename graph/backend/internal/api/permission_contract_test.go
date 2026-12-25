package api

import (
	"testing"

	"github.com/addp/graph/internal/authorization"
)

func TestGraphWritePermissionMatrixUsesDedicatedActions(t *testing.T) {
	tests := []struct {
		name       string
		permission string
	}{
		{name: "ontology definition overwrite", permission: authorization.PermissionGraphOntologyUpdate},
		{name: "build rerun", permission: authorization.PermissionGraphBuildTaskExecute},
		{name: "graph reconcile", permission: authorization.PermissionGraphGraphReconcile},
	}
	keys := make(map[string]struct{}, len(authorization.PermissionKeys()))
	for _, key := range authorization.PermissionKeys() {
		keys[key] = struct{}{}
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, ok := keys[test.permission]; !ok {
				t.Fatalf("permission %q is missing from the active Graph manifest", test.permission)
			}
		})
	}
	for _, forbidden := range []string{"graph.write", "graph.overwrite", "graph.ontology.overwrite", "graph.build_task.overwrite"} {
		if _, ok := keys[forbidden]; ok {
			t.Fatalf("unexpected unscoped Graph permission %q", forbidden)
		}
	}
}
