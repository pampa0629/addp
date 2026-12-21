package engineaccess

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/addp/common/production"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func mysqlSourceGrantRepository(t *testing.T) *Repository {
	t.Helper()
	if os.Getenv("ADDP_TEST_MYSQL_SOURCE_GRANT") != "1" {
		t.Skip("run the disposable platform-source-grant-boundary gate")
	}
	dialect, err := platformmysql.Dialector(database.Config{
		Host: "127.0.0.1", Port: os.Getenv("ADDP_TEST_MYSQL_PORT"), DBName: "system",
		User: "system_gate", Password: os.Getenv("ADDP_TEST_MYSQL_PASSWORD"), ConnectTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(dialect, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	return NewRepository(db)
}

func TestSourceGrantWriterAgainstMySQL(t *testing.T) {
	repo := mysqlSourceGrantRepository(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	request := testFulfillmentRequest()
	catalogPath, _, err := request.encode()
	if err != nil {
		t.Fatal(err)
	}
	prior, err := repo.findSourceGrant(ctx, uuid.MustParse("00000000-0000-4000-8000-000000000011"))
	if err != nil || prior.IssuerPrincipalID == nil || prior.IssuerMembershipID == nil {
		t.Fatalf("production source fixture: %v", err)
	}
	t.Run("table write grants on MySQL", func(t *testing.T) {
		path := plugin.TabularItemPath(84, "database", "sales", "orders")
		b, err := authorizationfacts.NativeCandidateBinding(path)
		if err != nil {
			t.Fatal(err)
		}
		var version int64
		if err := repo.db.Raw("SELECT authorization_version FROM principals WHERE id=40001").Row().Scan(&version); err != nil {
			t.Fatal(err)
		}
		reason := "write fixture"
		cmd := sourceGrant{RequestID: uuid.New(), ApprovalMode: "independent", TenantID: 7, EngineID: 84, RecipientType: "user", RecipientID: 40001, Action: "insert", ExpiryMode: "until_revoked", OperatorPrincipalID: 40001, OperatorMembershipID: 50001, OperatorAuthorizationVersion: version, Reason: &reason}
		recursive := true
		hash := strings.Repeat("a", 64)
		var ids []uuid.UUID
		for depth := 1; depth <= 3; depth++ {
			target := path
			target.Segments = target.Segments[:depth]
			cmd.RequestID = uuid.New()
			cmd.CatalogPath, _ = json.Marshal(target)
			cmd.NodeRecursive = &recursive
			if depth == 3 {
				cmd.NodeRecursive = nil
				cmd.ItemFingerprint = b.ItemFingerprint
				cmd.BoundaryHash = hash
			}
			if err := repo.transaction(ctx, func(tx *Repository) error { return tx.insertSourceGrant(ctx, &cmd) }); err != nil {
				t.Fatalf("depth %d: %v", depth, err)
			}
			ids = append(ids, cmd.RequestID)
		}
		observe := func(hash string, want int) {
			rows, err := repo.currentTableWrites(ctx, 7, 40001, path, b.ItemFingerprint, hash)
			if err != nil || (want == 0 && len(rows) > 0) || (want > 0 && (len(rows) != 1 || len(rows[0].Inspection.Sources) != want)) {
				t.Fatalf("want %d sources: %+v %v", want, rows, err)
			}
		}
		observe(hash, 3)
		observe(strings.Repeat("b", 64), 2)
		for i, id := range ids {
			rev := GrantRevocation{RequestID: id, RevokedByPrincipalID: 40001, RevokedByMembershipID: 50001, Reason: "withdraw one", RevokedRequestIDs: []uuid.UUID{id}}
			if err := repo.insertGrantRevocation(ctx, &rev); err != nil {
				t.Fatal(err)
			}
			observe(hash, 2-i)
		}
		// Only the department includes the test user. The project group
		// must not contribute a second source, even for the same scope.
		for _, kind := range []string{"department", "project_group"} {
			for _, action := range []string{"delete", "overwrite", "create", "alter_schema", "drop"} {
				grant := cmd
				grant.RequestID = uuid.New()
				grant.RecipientType, grant.Action = kind, action
				grant.RecipientID = 41001
				if kind == "project_group" {
					grant.RecipientID = 42001
				}
				grant.ItemFingerprint, grant.BoundaryHash = "", ""
				grant.NodeRecursive = &recursive
				grant.CatalogPath, _ = json.Marshal(plugin.TabularNamespacePath(84, "database", "sales"))
				if err := repo.transaction(ctx, func(tx *Repository) error { return tx.insertSourceGrant(ctx, &grant) }); err != nil {
					t.Fatalf("%s %s: %v", kind, action, err)
				}
			}
		}
		rows, err := repo.currentTableWrites(ctx, 7, 40001, path, b.ItemFingerprint, hash)
		if err != nil || len(rows) != 4 {
			t.Fatalf("effective organization table grants: %+v %v", rows, err)
		}
		for i, want := range []string{"alter_schema", "delete", "drop", "overwrite"} {
			row := rows[i]
			if row.Action != want || len(row.Inspection.Sources) != 1 || row.Inspection.Sources[0].RecipientType != "department" {
				t.Fatalf("wrong source for %s: %+v", want, row)
			}
		}
		adjacent := plugin.TabularItemPath(84, "database", "sales2", "orders")
		if rows, err := repo.currentTableWrites(ctx, 7, 40001, adjacent, b.ItemFingerprint, hash); err != nil || len(rows) != 0 {
			t.Fatalf("adjacent database: %+v %v", rows, err)
		}
	})
	actor := Actor{TenantID: prior.TenantID, PrincipalID: *prior.IssuerPrincipalID, MembershipID: *prior.IssuerMembershipID}
	executionID, resultID := uuid.New(), uuid.New()
	ref := production.Reference{Owner: "transfer", ExecutionID: executionID.String(), ResultID: resultID.String()}
	id := productionGrantCommand(actor.TenantID, ref)
	grant := &sourceGrant{
		RequestID: id, ApprovalMode: productionApprovalMode, TenantID: actor.TenantID, EngineID: int64(request.Path.EngineID),
		CatalogPath: catalogPath, ItemFingerprint: request.ItemFingerprint, BoundaryHash: request.BoundaryHash,
		RecipientID: prior.OperatorPrincipalID, RecipientType: "user", Action: "read", ExpiryMode: "until_revoked",
		OperatorPrincipalID: prior.OperatorPrincipalID, OperatorMembershipID: prior.OperatorMembershipID, OperatorAuthorizationVersion: prior.OperatorAuthorizationVersion,
		ProducerOwner: &ref.Owner, ProductionExecutionID: &executionID, ProductionResultID: &resultID,
		IssuerPrincipalID: &actor.PrincipalID, IssuerMembershipID: &actor.MembershipID,
	}
	// Exercise the production audit writer after both rows were written in the outer transaction.
	failedRef := ref
	failedRef.ResultID = "00000000-0000-4000-8000-000000000501"
	failedID := uuid.MustParse(failedRef.ResultID)
	failedGrant := *grant
	failedGrant.ProductionResultID = &failedID
	failedGrant.RequestID = productionGrantCommand(actor.TenantID, failedRef)
	err = repo.transaction(ctx, func(tx *Repository) error {
		if _, err := tx.insertInitialProductionOutcome(ctx, actor, failedRef, &failedGrant, ""); err != nil {
			return err
		}
		return tx.auditInitialProduction(ctx, ProductionRuntimeActor{Actor: actor, ClientID: "addp-transfer"}, failedRef, "issued", "")
	})
	if err == nil || !strings.Contains(err.Error(), "gate rejected initial grant audit") {
		t.Fatalf("expected audit rejection after issuance: %v", err)
	}
	var remaining int
	if err := repo.db.Raw("SELECT (SELECT COUNT(*) FROM engine_access_grants WHERE request_id=?) + (SELECT COUNT(*) FROM engine_access_initial_grant_outcomes WHERE result_id=?) + (SELECT COUNT(*) FROM audit_logs WHERE entity_id=?)", failedGrant.RequestID, failedID, failedRef.ResultID).Row().Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("failed audit left %d rows: %v", remaining, err)
	}
	t.Log("audit rejected after both writes; persisted Grant, initial outcome and audit counts are zero")

	filter := SourceGrantFilter{CatalogPath: &request.Path, RecipientType: "user", RecipientID: grant.RecipientID}
	baseline, baselineTotal, err := repo.listSourceGrants(ctx, actor.TenantID, grant.EngineID, 1, 100, filter)
	if err != nil || baselineTotal != 0 || len(baseline) != 0 {
		t.Fatalf("MySQL history before issuance: total=%d rows=%d err=%v", baselineTotal, len(baseline), err)
	}
	var issueErr error
	readContext, writerRan := afterFirstGrantHistoryQuery(t, repo.db, ctx, func(writeContext context.Context) {
		issueErr = repo.transaction(writeContext, func(tx *Repository) error {
			if _, err := tx.insertInitialProductionOutcome(writeContext, actor, ref, grant, ""); err != nil {
				return err
			}
			return tx.auditInitialProduction(writeContext, ProductionRuntimeActor{Actor: actor, ClientID: "addp-transfer"}, ref, "issued", "")
		})
	})
	var concurrent []SourceGrantView
	var concurrentTotal int64
	err = repo.transaction(readContext, func(tx *Repository) error {
		var queryErr error
		concurrent, concurrentTotal, queryErr = tx.listSourceGrants(readContext, actor.TenantID, grant.EngineID, 1, 100, filter)
		return queryErr
	})
	if err != nil || issueErr != nil || !*writerRan {
		t.Fatalf("issuance did not commit during pagination: query=%v issuer=%v ran=%v", err, issueErr, *writerRan)
	}
	if concurrentTotal != 0 || len(concurrent) != 0 {
		t.Errorf("MySQL before commit snapshot: total=%d rows=%d, want 0/0", concurrentTotal, len(concurrent))
	}
	subsequent, subsequentTotal, err := repo.listSourceGrants(ctx, actor.TenantID, grant.EngineID, 1, 1, filter)
	if err != nil || subsequentTotal != 1 || len(subsequent) != 1 {
		t.Fatalf("MySQL history after issuance: total=%d rows=%d err=%v", subsequentTotal, len(subsequent), err)
	}
	committed := subsequent[0]
	if committed.RequestID != id || committed.ProductionExecutionID == nil || *committed.ProductionExecutionID != executionID ||
		committed.ApprovalMode != productionApprovalMode || committed.Revocation != nil {
		t.Fatalf("MySQL issued Grant identity differs: request=%s execution=%v mode=%q revocation=%+v",
			committed.RequestID, committed.ProductionExecutionID, committed.ApprovalMode, committed.Revocation)
	}
	empty, emptyTotal, err := repo.listSourceGrants(ctx, actor.TenantID, grant.EngineID, 2, 1, filter)
	if err != nil || emptyTotal != 1 || empty == nil || len(empty) != 0 {
		t.Fatalf("MySQL out-of-range page: total=%d rows=%v err=%v", emptyTotal, empty, err)
	}
	t.Logf("MySQL concurrent issuance total=%d rows=%d, subsequent total=%d rows=%d, empty page total=%d",
		concurrentTotal, len(concurrent), subsequentTotal, len(subsequent), emptyTotal)

	outcome, err := repo.findInitialProductionOutcome(ctx, actor.TenantID, ref)
	if err != nil || outcome.GrantRequestID == nil || *outcome.GrantRequestID != id || outcome.Outcome != "issued" || outcome.RecordedAt.IsZero() {
		t.Fatalf("committed production result: %+v, %v", outcome, err)
	}
	if grant.GrantedAt.IsZero() || !json.Valid(grant.CatalogPath) || !strings.Contains(string(grant.CatalogPath), "业务.域") {
		t.Fatalf("Grant readback lost database time or target: %+v", grant)
	}
	managerGrant, err := repo.findSourceGrant(ctx, uuid.MustParse("00000000-0000-4000-8000-000000000012"))
	if err != nil || managerGrant.IssuerPrincipalID == nil || managerGrant.IssuerMembershipID == nil {
		t.Fatalf("upload source fixture: %v", err)
	}
	uploadID := uuid.New()
	denial := "not_new"
	upload := &uploadGrantOutcome{
		TenantID: actor.TenantID, UploadID: uploadID, ItemFingerprint: request.ItemFingerprint,
		IssuerPrincipalID: *managerGrant.IssuerPrincipalID, IssuerMembershipID: *managerGrant.IssuerMembershipID,
		Outcome: "denied", RecordedAt: outcome.RecordedAt, DenialCode: &denial,
	}
	if err := repo.transaction(ctx, func(tx *Repository) error {
		return tx.persistSourceGrant(ctx, nil, upload)
	}); err != nil {
		t.Fatal(err)
	}
	stored, err := repo.uploadOutcome(ctx, actor.TenantID, uploadID, request.ItemFingerprint)
	if err != nil || stored.GrantRequestID != nil || stored.DenialCode == nil || *stored.DenialCode != denial {
		t.Fatalf("committed upload denial: %+v, %v", stored, err)
	}
}

func TestFulfillmentReceiptAgainstMySQL(t *testing.T) {
	repo := mysqlSourceGrantRepository(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	request := testFulfillmentRequest()
	callerID, err := strconv.ParseInt(os.Getenv("ADDP_TEST_CATALOG_PRINCIPAL_ID"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	request.CallerPrincipalID = callerID
	closeRequest := func(tx *Repository) error {
		_, err := tx.settleFulfillment(ctx, request, false, userProvenance{}, nil)
		return err
	}
	rollback := errors.New("roll back the caller transaction")
	err = repo.transaction(ctx, func(tx *Repository) error {
		if err := closeRequest(tx); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("close before outer rollback: %v", err)
	}
	if _, err := repo.readFulfillment(ctx, request); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("observed rolled-back receipt: %v", err)
	}
	if err := repo.transaction(ctx, closeRequest); err != nil {
		t.Fatal(err)
	}
	stored, err := repo.readFulfillment(ctx, request)
	if err != nil || stored.Outcome != "closed" || stored.Deadline != nil || stored.RecordedAt.IsZero() {
		t.Fatalf("committed receipt: %+v, %v", stored, err)
	}
	if err := repo.transaction(ctx, closeRequest); err != nil {
		t.Fatalf("repeat close: %v", err)
	}
	if _, err := repo.readFulfillmentGrant(ctx, request); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("closed receipt Grant lookup: %v", err)
	}
	request.DecisionID = uuid.New()
	if _, err := repo.readFulfillment(ctx, request); !errors.Is(err, errFulfillmentBinding) {
		t.Fatalf("same request with changed decision: %v", err)
	}
}

// PostgreSQL is the business target. Both the origin and its independently
// revocable maintenance actions must use the restricted MySQL IAM writer.
func TestCreatorMaintenanceAgainstMySQL(t *testing.T) {
	repo := mysqlSourceGrantRepository(t)
	ctx := t.Context()
	actor := ProductionRuntimeActor{Actor: Actor{TenantID: 7, MembershipID: 31001, TokenExpiresAt: time.Now().Add(time.Minute)}, ClientID: "addp-transfer"}
	if err := repo.db.Raw(`SELECT p.id,p.authorization_version FROM system.tenant_memberships m JOIN system.principals p ON m.principal_id=p.id WHERE m.id=31001`).Row().Scan(&actor.PrincipalID, &actor.AuthorizationVersion); err != nil {
		t.Fatal(err)
	}
	receipt := productionBindingReceipt(7, 184)
	receipt.Target = plugin.TabularItemPath(184, "database", "creator", "new_table")
	receipt.UserOrigin.PrincipalID, receipt.UserOrigin.TenantMembershipID = 40001, 50001
	if err := repo.db.Raw("SELECT authorization_version FROM principals WHERE id=40001").Row().Scan(&receipt.UserOrigin.AuthorizationVersion); err != nil {
		t.Fatal(err)
	}
	receipt.ManagerImport = &production.PrivateUploadProof{UploadID: uuid.NewString(), UploaderID: 40001, TaskID: 23, ManifestSHA256: strings.Repeat("a", 64)}
	proof := &writeProof{independentVerifierFunc: func(context.Context, int64, plugin.EngineCatalogPath) (int64, error) {
		return receipt.TargetEngineVersion, nil
	}, hash: strings.Repeat("b", 64)}
	service := NewService(repo, nil).withTestProductionReader(productionReceiptReaderFunc(func(context.Context, uint, string) (*client.TransferProductionReceipt, error) { return &receipt, nil })).
		WithAuthorizationFactsReader(testMetaFacts{paths: []plugin.EngineCatalogPath{receipt.Target}}).WithIndependentTargetVerifier(proof)
	receipt.CreatedTableDigest = strings.Repeat("c", 64)
	denied, err := service.IssueInitialProductionGrant(ctx, actor, transferProductionRef(receipt.ExecutionID))
	if err != nil || denied == nil || denied.Outcome != "denied" || denied.DenialCode != "production_ineligible" || denied.Grant != nil {
		t.Fatalf("replaced table received a grant: %+v %v", denied, err)
	}
	receipt.ExecutionID = uuid.NewString()
	receipt.CreatedTableDigest = strings.Repeat("a", 64)
	result, err := service.IssueInitialProductionGrant(ctx, actor, transferProductionRef(receipt.ExecutionID))
	if err != nil || result == nil || result.Grant == nil {
		t.Fatalf("creator issuance: %+v %v", result, err)
	}
	origin, err := repo.findSourceGrant(ctx, result.Grant.RequestID)
	if err != nil {
		t.Fatal(err)
	}
	revoke := func(id uuid.UUID) {
		t.Helper()
		row, err := repo.findSourceGrant(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		grants, err := repo.activeRelationGrants(ctx, *row)
		if err != nil || len(grants) != 1 || grants[0].RequestID != id {
			t.Fatalf("wrong revocation set for %s: %+v %v", row.ApprovalMode, grants, err)
		}
		rev := GrantRevocation{RequestID: id, RevokedByPrincipalID: 40001, RevokedByMembershipID: 50001, Reason: "creator fixture", RevokedRequestIDs: []uuid.UUID{id}}
		if err := repo.insertGrantRevocation(ctx, &rev); err != nil {
			t.Fatal(err)
		}
	}
	exerciseCreatorRights(t, ctx, repo.db, service, actor, *origin, receipt, proof, revoke)
	revoke(origin.RequestID)
	rows, err := repo.currentTableWrites(ctx, 7, 40001, receipt.Target, origin.ItemFingerprint, proof.hash)
	if err != nil || len(rows) != 5 {
		t.Fatalf("read withdrawal changed maintenance: %d %v", len(rows), err)
	}
	original, err := repo.findSourceGrant(ctx, uuid.NewSHA1(origin.RequestID, []byte("insert")))
	if err != nil {
		t.Fatal(err)
	}
	original.RequestID = uuid.New()
	if err := repo.transaction(ctx, func(tx *Repository) error { return tx.insertSourceGrant(ctx, original) }); err == nil {
		t.Fatal("reissued revoked action")
	}
	wrong := uuid.New()
	original.CreatorOriginID = &wrong
	if err := repo.transaction(ctx, func(tx *Repository) error { return tx.insertSourceGrant(ctx, original) }); err == nil || !strings.Contains(err.Error(), "original production") {
		t.Fatalf("forged origin: %v", err)
	}
}
