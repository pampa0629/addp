package repository

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestDeploymentSourceConflict(t *testing.T) {
	for _, key := range []string{"engine_deployments.engine_deployment_source_unique", "engine_deployment_source_unique", "other.engine_deployment_source_unique", "PRIMARY"} {
		err := fmt.Errorf("save: %w", &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'x' for key '" + key + "'\n[10.0.0.1:2882] [timestamp] [query]"})
		want := key == "engine_deployments.engine_deployment_source_unique" || key == "engine_deployment_source_unique"
		if got := deploymentDBError(err); errors.Is(got, ErrDeploymentSourceOccupied) != want || (!want && got != err) {
			t.Errorf("key %s: %v", key, got)
		}
	}
}
