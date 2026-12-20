package service

import (
	"errors"
	"testing"

	"gorm.io/gorm"
)

func TestListsStopOnCountError(t *testing.T) {
	for _, tc := range []struct {
		name string
		list func(*gorm.DB) (int64, error)
	}{
		{"application", func(db *gorm.DB) (int64, error) {
			_, total, err := NewApplicationService(db, nil).List(7, ApplicationListParams{})
			return total, err
		}},
		{"authorization", func(db *gorm.DB) (int64, error) {
			_, total, err := NewAuthorizationService(db).List(7, AuthorizationListParams{})
			return total, err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openGrantFulfillmentTestDB(t)
			if _, err := tc.list(db); err != nil {
				t.Fatalf("healthy list: %v", err)
			}
			countErr := errors.New("count failed")
			if err := db.Callback().Query().Before("gorm:query").Register("test:fail_count", func(tx *gorm.DB) {
				if _, ok := tx.Statement.Dest.(*int64); ok {
					tx.AddError(countErr)
				}
			}); err != nil {
				t.Fatal(err)
			}
			if err := db.Callback().Row().Before("gorm:row").Register("test:unexpected_page", func(*gorm.DB) {
				t.Error("reached page scan after failed count")
			}); err != nil {
				t.Fatal(err)
			}
			total, err := tc.list(db)
			if !errors.Is(err, countErr) || total != 0 {
				t.Fatalf("total=%d error=%v, want original count error and no total", total, err)
			}
		})
	}
}
