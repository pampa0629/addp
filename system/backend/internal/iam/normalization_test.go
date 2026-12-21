package iam

import (
	"context"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/go-sql-driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestNormalizeUsernameUsesTrimNFKCAndCaseFolding(t *testing.T) {
	tests := map[string]string{
		"  Alice  ": "alice",
		"ＡＬＩＣＥ":     "alice",
		"Straße":    "strasse",
	}
	for input, want := range tests {
		got, err := NormalizeUsername(input)
		if err != nil {
			t.Fatalf("NormalizeUsername(%q) error = %v", input, err)
		}
		if got != want {
			t.Fatalf("NormalizeUsername(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNormalizeUsernameRejectsEmptyValue(t *testing.T) {
	if _, err := NormalizeUsername("　 "); err == nil {
		t.Fatal("NormalizeUsername() accepted an empty username")
	}
}

func TestNormalizeTenantCode(t *testing.T) {
	got, err := NormalizeTenantCode("  Research-Lab ")
	if err != nil {
		t.Fatal(err)
	}
	if got != "research-lab" {
		t.Fatalf("NormalizeTenantCode() = %q", got)
	}
}

// Inject the driver error at the final account insert. The preceding principal
// and user writes are real and must both be rolled back by IdentityService.
func TestIAMDuplicateAccountRollsBack(t *testing.T) {
	db := newIdentityTransactionDB(t)
	if err := db.AutoMigrate(&Principal{}, &User{}); err != nil {
		t.Fatal(err)
	}
	hit := false
	if err := db.Callback().Create().Before("gorm:create").Register("test:account-conflict", func(tx *gorm.DB) {
		account, ok := tx.Statement.Dest.(*LocalAccount)
		if !ok {
			return
		}
		if account.NormalizedUsername != "strasse" || account.UserID == 0 {
			t.Fatal("account was not normalized or linked")
		}
		var count int
		if err := tx.Session(&gorm.Session{NewDB: true}).Raw("SELECT COUNT(*) FROM system.principals p JOIN system.users u ON p.id=u.id WHERE u.id=?", account.UserID).Row().Scan(&count); err != nil || count != 1 {
			t.Fatalf("before account conflict: %d %v", count, err)
		}
		hit = true
		tx.AddError(&mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'digest' for key 'uq_local_accounts_username_digest'\n[10.0.0.1:2882] [timestamp]"})
	}); err != nil {
		t.Fatal(err)
	}
	svc := NewIdentityService(NewRepository(db), func(context.Context, *Repository) (time.Time, error) { return time.Now(), nil })
	user, err := svc.CreateLocalUser(t.Context(), CreateLocalUserInput{Username: " Ｓtraße ", Password: "Fixture-account-only!", DisplayName: "Fixture"})
	if !hit || user != nil || !errors.Is(err, commonapi.ErrConflict) {
		t.Errorf("duplicate account reached=%t conflict=%v", hit, err)
	}
	var count int
	if err := db.Raw("SELECT (SELECT COUNT(*) FROM system.principals)+(SELECT COUNT(*) FROM system.users)").Row().Scan(&count); err != nil || count != 0 {
		t.Fatalf("after rollback: %d %v", count, err)
	}
}

func newIdentityTransactionDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	if err := db.Exec("ATTACH DATABASE ':memory:' AS system").Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func TestIdentityComparisonKeys(t *testing.T) {
	for _, tc := range []struct {
		raw, username, tenantCode string
	}{
		{"　ＡＤＤＰ数据　", "addp数据", "ａｄｄｐ数据"},
		{"Straße", "strasse", "straße"},
		{" E\u0301🧭 ", "é🧭", "e\u0301🧭"},
		{"É🧭", "é🧭", "é🧭"},
		{"E🧭", "e🧭", "e🧭"},
		{"数 据", "数 据", "数 据"},
		{"数据", "数据", "数据"},
	} {
		if got, err := NormalizeUsername(tc.raw); err != nil || got != tc.username {
			t.Fatalf("username %q = %q, %v", tc.raw, got, err)
		}
		if got, err := NormalizeTenantCode(tc.raw); err != nil || got != tc.tenantCode {
			t.Fatalf("tenant %q = %q, %v", tc.raw, got, err)
		}
	}
}

func openStringComparisonDB(t *testing.T, model any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true, Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	if err := db.Exec("ATTACH DATABASE ':memory:' AS system").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().CreateTable(model); err != nil {
		t.Fatal(err)
	}
	return db
}

// Exercise the repository's normalized key offline. The generated SHA-256
// column and physical index belong to the platform database gates.
func TestLocalAccountComparisonOffline(t *testing.T) {
	db := openStringComparisonDB(t, &LocalAccount{})
	repo := NewRepository(db)
	for i, tc := range []struct {
		raw, key string
		owner    int64
	}{
		{"　ＡStraße🧭　", "astrasse🧭", 1},
		{"ASTRASSE🧭", "astrasse🧭", 1},
		{" É中文", "é中文", 3},
		{"E\u0301中文", "é中文", 3},
		{"E中文", "e中文", 5},
		{"E 中文", "e 中文", 6},
	} {
		account := LocalAccount{UserID: int64(i + 1), Username: tc.raw, PasswordHash: "unused", PasswordChangedAt: time.Now()}
		err := repo.CreateLocalAccount(t.Context(), &account)
		if account.UserID == tc.owner {
			if err != nil {
				t.Fatalf("create %q: %v", tc.raw, err)
			}
		} else if !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("duplicate %q: %v", tc.raw, err)
		}
		got, err := repo.GetLocalAccountByNormalizedUsername(t.Context(), tc.key)
		if err != nil || got.UserID != tc.owner || got.NormalizedUsername != tc.key {
			t.Fatalf("lookup %q expected owner %d: %v", tc.key, tc.owner, err)
		}
	}
}

func TestCatalogChinesePagesOffline(t *testing.T) {
	db := openStringComparisonDB(t, &Department{})
	departments := []Department{
		{ID: 9, TenantID: 7, Code: "a", Name: "阿坝", Status: DepartmentStatusActive},
		{ID: 8, TenantID: 7, Code: "b", Name: "北京", Status: DepartmentStatusActive},
		{ID: 1, TenantID: 7, Code: "c", Name: "重庆", Status: DepartmentStatusActive},
		{ID: 2, TenantID: 7, Code: "d", Name: "北京", Status: DepartmentStatusActive},
		{ID: 6, TenantID: 7, Code: "e", Name: "上海", Status: DepartmentStatusActive},
		{ID: 5, TenantID: 8, Code: "f", Name: "北京", Status: DepartmentStatusActive},
		{ID: 4, TenantID: 7, Code: "g", Name: "北京", Status: DepartmentStatusDisabled},
	}
	if err := db.Create(&departments).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(db)
	// The two active 北京 departments straddle the first page boundary.
	for page, want := range [][]int64{{6, 2}, {8, 1}, {9}, {}} {
		got, total, err := repo.ListCatalogDepartmentCandidates(t.Context(), 7, "", page+1, 2)
		if err != nil || total != 5 || len(got) != len(want) {
			t.Fatalf("page %d: total=%d rows=%d err=%v", page+1, total, len(got), err)
		}
		for i, id := range want {
			if got[i].ID != id {
				t.Fatalf("page %d row %d: id=%d expected=%d", page+1, i, got[i].ID, id)
			}
		}
	}
}
