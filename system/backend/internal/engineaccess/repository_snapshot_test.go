package engineaccess

import (
	"strings"
	"testing"

	"github.com/addp/system/internal/iam"
	"gorm.io/gorm"
)

func TestSourceObservationSharesReadOnlySnapshotWithIAM(t *testing.T) {
	ctx := t.Context()
	db := productionBindingDB(t)
	savepoint := false
	err := db.Callback().Raw().Before("gorm:raw").Register("fixture:observe_savepoint", func(tx *gorm.DB) {
		if strings.HasPrefix(tx.Statement.SQL.String(), "SAVEPOINT ") {
			savepoint = true
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	entered := false
	err = NewRepository(db).readCommitted(ctx, func(tx *Repository) error {
		return tx.identity().ReadOnlyRepeatableReadTransaction(ctx, func(*iam.Repository) error {
			entered = true
			return nil
		})
	})
	if err != nil || !entered {
		t.Fatalf("nested IAM read did not reuse the source observation snapshot: entered=%t, err=%v", entered, err)
	}
	if savepoint {
		t.Fatal("nested IAM read attempted a savepoint inside the read-only observation")
	}
}
