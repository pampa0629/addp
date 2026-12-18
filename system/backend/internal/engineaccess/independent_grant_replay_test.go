package engineaccess

import (
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/engine/plugin"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Exercise history lookup only. Eligibility and the physical request lock are
// covered by the engine-access integration tests.
func TestIndependentGrantReplay(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	for _, sql := range []string{
		"ATTACH DATABASE ':memory:' AS system",
		`CREATE TABLE system.engine_access_grants (
    request_id TEXT PRIMARY KEY, granted_at DATETIME, approval_mode TEXT,
    tenant_id INTEGER, engine_id INTEGER, catalog_path BLOB, node_recursive BOOLEAN,
    recipient_type TEXT,recipient_id INTEGER,action TEXT,expiry_mode TEXT,
    operator_principal_id INTEGER,operator_membership_id INTEGER, reason TEXT)`,
		"CREATE TABLE system.engine_access_grant_revocations (request_id TEXT PRIMARY KEY, revoked_at DATETIME, reason TEXT)",
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	recursive := false
	request := CreateIndependentGrantInput{
		Actor:     Actor{TenantID: 1, PrincipalID: 2, MembershipID: 3, AuthorizationVersion: 4},
		RequestID: uuid.New(), EngineID: 8, CatalogPath: plugin.TabularNamespacePath(8, "schema", "public"),
		NodeRecursive: &recursive, RecipientType: "user", RecipientID: 7, Action: shared.SourceAccessRead,
		ExpiryMode: shared.SharingExpiryUntilRevoked, Reason: "accepted",
	}
	grant, err := prepareIndependentGrant(request)
	if err != nil {
		t.Fatal(err)
	}
	grant.GrantedAt = time.Now().UTC().Truncate(time.Second)
	if err := db.Select("RequestID", "GrantedAt", "ApprovalMode", "TenantID", "EngineID", "CatalogPath", "NodeRecursive", "RecipientType", "RecipientID", "Action", "ExpiryMode", "OperatorPrincipalID", "OperatorMembershipID", "Reason").Create(grant).Error; err != nil {
		t.Fatal(err)
	}
	r := NewRepository(db)
	replay := func(revoked bool) {
		t.Helper()
		got, err := r.matchIndependentGrant(t.Context(), grant)
		if err != nil || got == nil || got.RequestID != request.RequestID || !got.GrantedAt.Equal(grant.GrantedAt) || (got.Revocation != nil) != revoked {
			t.Fatalf("replay revoked=%t: %+v %v", revoked, got, err)
		}
	}
	replay(false)
	for _, change := range []struct {
		mutate func(*sourceGrant)
		want   error
	}{
		{func(g *sourceGrant) { g.TenantID++ }, commonapi.ErrNotFound},
		{func(g *sourceGrant) { g.EngineID++ }, commonapi.ErrNotFound},
		{func(g *sourceGrant) { g.RecipientID++ }, ErrIndependentGrantConflict},
		{func(g *sourceGrant) { g.OperatorMembershipID++ }, ErrIndependentGrantConflict},
		{func(g *sourceGrant) { g.Action = shared.SourceAccessMetadataRead }, ErrIndependentGrantConflict},
		{func(g *sourceGrant) { v := true; g.NodeRecursive = &v }, ErrIndependentGrantConflict},
	} {
		changed := *grant
		change.mutate(&changed)
		if got, err := r.matchIndependentGrant(t.Context(), &changed); got != nil || !errors.Is(err, change.want) {
			t.Fatalf("unexpected history or error: %+v %v", got, err)
		}
	}
	if err := db.Exec("INSERT INTO system.engine_access_grant_revocations VALUES (?,?,?)", grant.RequestID, grant.GrantedAt.Add(time.Second), "withdrawn").Error; err != nil {
		t.Fatal(err)
	}
	replay(true)
	var changes int
	if err := db.Raw("SELECT total_changes()").Row().Scan(&changes); err != nil || changes != 2 {
		t.Fatalf("expected only the original grant and revocation writes, got %d: %v", changes, err)
	}
	var n int64
	if err := db.Model(&sourceGrant{}).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("history changed: %d, %v", n, err)
	}
}
