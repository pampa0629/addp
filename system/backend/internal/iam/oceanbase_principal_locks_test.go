package iam

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestOceanBasePrincipalAuthorizationLocks(t *testing.T) {
	if os.Getenv("ADDP_TEST_OCEANBASE_IAM") != "1" {
		t.Skip("requires three disposable OceanBase endpoints")
	}
	endpoints := strings.Split(os.Getenv("ADDP_TEST_OCEANBASE_IAM_HOSTS"), ",")
	if len(endpoints) != 3 || endpoints[0] == endpoints[1] || endpoints[1] == endpoints[2] || endpoints[0] == endpoints[2] {
		t.Fatal("expected three distinct OceanBase endpoints")
	}
	var databases [3]*gorm.DB
	for i, endpoint := range endpoints {
		host, port, found := strings.Cut(endpoint, ":")
		if !found {
			t.Fatal("expected an OceanBase host and port")
		}
		dialector, err := platformmysql.Dialector(database.Config{
			Host: host, Port: port, DBName: "system",
			User: os.Getenv("ADDP_DATABASE_RUNTIME_USER"), Password: os.Getenv("ADDP_DATABASE_RUNTIME_PASSWORD"),
		})
		if err != nil {
			t.Fatal(err)
		}
		db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		if !database.IsOceanBase(db) {
			t.Fatal("expected OceanBase")
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
		databases[i] = db.WithContext(t.Context())
	}
	var principal, unrelated Principal
	for _, row := range []*Principal{&principal, &unrelated} {
		row.PrincipalType, row.Status, row.AuthorizationVersion = PrincipalTypeUser, PrincipalStatusActive, 1
		if err := NewRepository(databases[0]).CreatePrincipal(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []bool{false, true} {
		t.Run(fmt.Sprintf("direct_write_%t", raw), func(t *testing.T) {
			base, err := NewRepository(databases[0]).GetPrincipal(t.Context(), principal.ID)
			if err != nil {
				t.Fatal(err)
			}
			var readers [2]*gorm.DB
			for i := range readers {
				reader := databases[i].Begin()
				if reader.Error != nil {
					t.Fatal(reader.Error)
				}
				readers[i] = reader
				t.Cleanup(func() { _ = reader.Rollback() })
			}
			secondRead := make(chan error, 1)
			check := func(db *gorm.DB) error {
				locked, err := NewRepository(db).LockUserAuthorizationPrincipals(t.Context(), principal.ID)
				if err != nil {
					return err
				}
				if locked[principal.ID].AuthorizationVersion != base.AuthorizationVersion {
					return fmt.Errorf("authorization changed before revocation committed")
				}
				return nil
			}
			if err := check(readers[0]); err != nil {
				t.Fatal(err)
			}
			go func() { secondRead <- check(readers[1]) }()
			select {
			case err := <-secondRead:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("second principal read waited for the first transaction")
			}
			started, done := make(chan struct{}), make(chan error, 1)
			go func() {
				done <- NewRepository(databases[2]).Transaction(t.Context(), func(tx *Repository) error {
					close(started)
					if !raw {
						if _, err := tx.LockPrincipal(t.Context(), principal.ID); err != nil {
							return err
						}
					}
					return tx.db.Model(&Principal{}).Where("id = ?", principal.ID).
						Update("authorization_version", gorm.Expr("authorization_version + 1")).Error
				})
			}()
			select {
			case <-started:
			case err := <-done:
				t.Fatalf("revocation did not start its transaction: %v", err)
			}
			stillWaiting := func() {
				t.Helper()
				select {
				case err := <-done:
					t.Fatalf("revocation finished with a principal reader active: %v", err)
				case <-time.After(300 * time.Millisecond):
				}
			}
			stillWaiting()
			if err := databases[2].Model(&Principal{}).Where("id = ?", unrelated.ID).
				Update("authorization_version", gorm.Expr("authorization_version + 1")).Error; err != nil {
				t.Fatalf("unrelated principal mutation: %v", err)
			}
			if err := readers[0].Commit().Error; err != nil {
				t.Fatal(err)
			}
			stillWaiting()
			if err := readers[1].Commit().Error; err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("revocation did not finish after both readers released")
			}
			for _, db := range databases[:2] {
				err := NewRepository(db).Transaction(t.Context(), func(tx *Repository) error {
					locked, err := tx.LockUserAuthorizationPrincipals(t.Context(), principal.ID)
					if err == nil && locked[principal.ID].AuthorizationVersion != base.AuthorizationVersion+1 {
						return fmt.Errorf("principal read did not observe exactly one committed version increment")
					}
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
