package service

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"gorm.io/gorm"
)

func TestAPIConsumerServiceEnforcesTenantOwnershipAndExactGrant(t *testing.T) {
	db := newServiceTestDB(t)
	if err := db.Exec("ATTACH DATABASE ':memory:' AS system").Error; err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE system.api_consumers (
			id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, name TEXT NOT NULL,
			description TEXT NOT NULL, rate_limit_per_minute INTEGER NOT NULL, status TEXT NOT NULL,
			created_by_principal_id INTEGER NOT NULL, created_at DATETIME, updated_at DATETIME
		)`,
		`CREATE TABLE system.api_consumer_service_grants (
			id INTEGER PRIMARY KEY AUTOINCREMENT, api_consumer_id INTEGER NOT NULL,
			service_type TEXT NOT NULL, service_id INTEGER NOT NULL, created_at DATETIME, UNIQUE(api_consumer_id,service_type,service_id)
		)`,
		`CREATE TABLE system.api_consumer_credentials (
			id INTEGER PRIMARY KEY AUTOINCREMENT, api_consumer_id INTEGER NOT NULL,
			key_prefix TEXT NOT NULL, key_hash TEXT NOT NULL UNIQUE, name TEXT NOT NULL,
			last_used_at DATETIME, expires_at DATETIME, status TEXT NOT NULL,
			created_by_principal_id INTEGER NOT NULL, created_at DATETIME,
			revoked_at DATETIME, revoked_by_principal_id INTEGER,
			allowed_source_cidrs TEXT NOT NULL DEFAULT '[]'
		)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	service := NewAPIConsumerService(repository.NewAPIConsumerRepository(db))
	app, err := service.Create(&models.CreateAPIConsumerRequest{Name: "maps-only"}, 1, 11)
	if err != nil || len(app.ServiceGrants) != 0 {
		t.Fatalf("consumer without query grants: %v", err)
	}

	created, err := service.Create(&models.CreateAPIConsumerRequest{Name: "warehouse-client"}, 1, 11)
	if err != nil {
		t.Fatal(err)
	}
	query := client.APIConsumerServiceReference{ServiceType: "query", ServiceID: 71}
	wms := client.APIConsumerServiceReference{ServiceType: "map", ServiceID: 71}
	if err := service.SetApplicationGrant(t.Context(), 2, wms, created.ID, true); err == nil {
		t.Fatal("cross-tenant grant")
	}
	for _, ref := range []client.APIConsumerServiceReference{query, wms, wms} {
		if err := service.SetApplicationGrant(t.Context(), 1, ref, created.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.Update(created.ID, 1, &models.UpdateAPIConsumerRequest{Name: "renamed", Status: "suspended"}); err != nil {
		t.Fatal(err)
	}
	if err := service.SetApplicationGrant(t.Context(), 1, wms, created.ID, true); err == nil {
		t.Fatal("grant to suspended consumer")
	}
	rows, err := service.ServiceApplications(t.Context(), 1, wms)
	if err != nil || len(rows) != 2 || !rows[1].Granted || rows[1].Active {
		t.Fatalf("suspended app must remain revocable: %v %v", rows, err)
	}
	if err := service.SetApplicationGrant(t.Context(), 1, wms, created.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Update(created.ID, 1, &models.UpdateAPIConsumerRequest{Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get(created.ID, 2); err == nil {
		t.Fatal("cross-tenant API consumer read succeeded")
	}
	if _, err := service.Update(created.ID, 2, &models.UpdateAPIConsumerRequest{Name: "changed"}); err == nil {
		t.Fatal("cross-tenant API consumer update succeeded")
	}
	if _, err := service.CreateCredential(created.ID, 2, 22, &models.CreateAPIConsumerCredentialRequest{}); err == nil {
		t.Fatal("cross-tenant API consumer credential creation succeeded")
	}

	credential, err := service.CreateCredential(created.ID, 1, 11, &models.CreateAPIConsumerCredentialRequest{
		Name: "ci", AllowedSourceCIDRs: []string{"192.0.2.18/32", "2001:db8::/32"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if credential.PlainTextCredential == "" || credential.KeyHash == "" ||
		credential.KeyPrefix != credential.PlainTextCredential[:12] {
		t.Fatalf("credential = %#v", credential)
	}
	digest := sha256.Sum256([]byte(credential.PlainTextCredential))
	waitForLastUsed := observeBackgroundUpdate(t, db, "credential_last_used", func(tx *gorm.DB) bool {
		values, ok := tx.Statement.Dest.(map[string]interface{})
		return tx.Statement.Table == "api_consumer_credentials" && ok && values["last_used_at"] != nil
	})
	validation, err := service.ValidateCredential(hex.EncodeToString(digest[:]), "192.0.2.18")
	if err != nil {
		t.Fatal(err)
	}
	if !validation.Valid || validation.TenantID != 1 || validation.APIConsumerID != created.ID ||
		len(validation.ServiceGrants) != 1 || validation.ServiceGrants[0].ServiceID != 71 || validation.ServiceGrants[0].ServiceType != "query" {
		t.Fatalf("validation = %#v", validation)
	}
	validation, err = service.ValidateCredential(hex.EncodeToString(digest[:]), "198.51.100.9")
	if err != nil || validation.Valid {
		t.Fatalf("source CIDR rejection = %#v, %v", validation, err)
	}
	newName := "ci-updated"
	newCIDRs := []string{"198.51.100.0/24"}
	newExpiry := time.Now().Add(time.Hour)
	updated, err := service.UpdateCredential(created.ID, credential.ID, 1, &models.UpdateAPIConsumerCredentialRequest{
		Name: &newName, ExpiresAt: &newExpiry, AllowedSourceCIDRs: &newCIDRs,
	})
	if err != nil || updated.Name != newName || len(updated.AllowedSourceCIDRs) != 1 || updated.AllowedSourceCIDRs[0] != "198.51.100.0/24" {
		t.Fatalf("updated credential = %#v, err=%v", updated, err)
	}
	if _, err := service.UpdateCredential(created.ID, credential.ID, 1, &models.UpdateAPIConsumerCredentialRequest{}); err == nil {
		t.Fatal("empty credential policy update succeeded")
	}
	validation, err = service.ValidateCredential(hex.EncodeToString(digest[:]), "192.0.2.18")
	if err != nil || validation.Valid {
		t.Fatalf("updated source CIDR should reject old source = %#v, %v", validation, err)
	}
	validation, err = service.ValidateCredential(hex.EncodeToString(digest[:]), "198.51.100.9")
	if err != nil || !validation.Valid {
		t.Fatalf("updated source CIDR should allow new source = %#v, %v", validation, err)
	}
	cleared := []string{}
	if _, err := service.UpdateCredential(created.ID, credential.ID, 1, &models.UpdateAPIConsumerCredentialRequest{AllowedSourceCIDRs: &cleared}); err != nil {
		t.Fatal(err)
	}
	validation, err = service.ValidateCredential(hex.EncodeToString(digest[:]), "192.0.2.18")
	if err != nil || !validation.Valid {
		t.Fatalf("cleared source CIDR should allow source = %#v, %v", validation, err)
	}
	waitForLastUsed()
	credentials, err := service.ListCredentials(created.ID, 1)
	if err != nil || len(credentials) != 1 || credentials[0].LastUsedAt == nil {
		t.Fatalf("credential usage was not persisted: credentials=%#v err=%v", credentials, err)
	}
	if err := service.RevokeCredential(created.ID, credential.ID, 1, 11); err != nil {
		t.Fatal(err)
	}
	validation, err = service.ValidateCredential(hex.EncodeToString(digest[:]), "192.0.2.18")
	if err != nil || validation.Valid {
		t.Fatalf("revoked validation = %#v, %v", validation, err)
	}
}

func TestCredentialPolicyAuditDetailsExcludeAuthenticationMaterial(t *testing.T) {
	credential := &models.APIConsumerCredential{
		ID: 7, Name: "ci", KeyHash: "secret-hash", PlainTextCredential: "addp_api_plaintext",
		AllowedSourceCIDRs: []string{"192.0.2.0/24"}, Status: "active",
	}
	details := credentialPolicyAuditDetails(credential)
	if _, exists := details["key_hash"]; exists {
		t.Fatal("credential audit details contain key hash")
	}
	if _, exists := details["plain_text_credential"]; exists {
		t.Fatal("credential audit details contain plaintext credential")
	}
	if details["name"] != "ci" || details["status"] != "active" {
		t.Fatalf("credential audit details = %#v", details)
	}
}
