package iam

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/addp/common/authorization"
	"github.com/addp/common/execution"
	"github.com/addp/common/models"
)

func TestKnowledgeBatchScopeIsNotGeneric(t *testing.T) {
	b := execution.KnowledgeBatch{Version: 1, BatchID: "20000000-0000-4000-8000-000000000001", LibraryID: 17}
	for i, id := range []uint{8, 5, 8} {
		name := string(rune('a'+i)) + ".txt"
		ref := "bucket/" + name
		b.Entries = append(b.Entries, execution.KnowledgeDocument{EngineID: id, ItemID: int64(i + 1), RelativePath: name, SourceDigest: strings.Repeat("b", 64), StorageRef: ref, ItemType: "object", Format: "text", Fingerprint: models.GenerateItemFingerprint(id, ref)})
	}
	raw, _ := json.Marshal(b)
	_, digest, err := execution.ParseKnowledgeBatch(raw)
	if err != nil {
		t.Fatal(err)
	}
	scope := &SourceReadScope{knowledge: &KnowledgeScope{Batch: b, ConfigDigest: digest, Versions: map[uint]int64{8: 4, 5: 2}}}
	expected := []ExecutionAuthorizationEngineAccess{{EngineID: 5, Effects: []string{"read"}}, {EngineID: 8, Effects: []string{"read"}}}
	if !validKnowledgeAccesses(scope, expected) || managerSourceObject.matches(scope) || managerSourceProfile.matches(scope) || !knowledgeBatchIndex.matches(scope) {
		t.Fatal("purpose or engine binding")
	}
	if _, ok := executionAudienceClients[execution.AudienceKnowledge]; ok {
		t.Fatal("generic connection audience")
	}
	expected[0].Effects[0] = "write"
	if validKnowledgeAccesses(scope, expected) || validKnowledgeAccesses(scope, expected[1:]) {
		t.Fatal("unexpected effects")
	}
	wire, err := json.Marshal(scope)
	var decoded SourceReadScope
	if err != nil || json.Unmarshal(wire, &decoded) != nil || !reflect.DeepEqual(scope, &decoded) {
		t.Fatal("scope round trip", err)
	}
	clone := decoded.Knowledge()
	clone.Batch.Entries[0].StorageRef = "other/path"
	clone.Versions[8]++
	if !reflect.DeepEqual(scope, &decoded) {
		t.Fatal("mutable scope")
	}
	for _, change := range []func(*KnowledgeScope){
		func(k *KnowledgeScope) { k.Batch.Entries[0].RelativePath = "other" },
		func(k *KnowledgeScope) { delete(k.Versions, 5) },
		func(k *KnowledgeScope) { k.Versions[9] = 1 },
		func(k *KnowledgeScope) { k.Versions[8] = 0 },
	} {
		k := scope.Knowledge()
		change(k)
		invalid, _ := json.Marshal(k)
		if json.Unmarshal(invalid, new(SourceReadScope)) == nil {
			t.Fatal("invalid scope accepted")
		}
	}
	for _, suffix := range []string{`,"read_set":{}`, `,"engine_versions":{"8":4,"5":2}`, `,"other":true`} {
		if json.Unmarshal([]byte(strings.TrimSuffix(string(wire), "}")+suffix+"}"), new(SourceReadScope)) == nil {
			t.Fatal("ambiguous stored scope")
		}
	}
	audit, _ := json.Marshal(sourceAuditScope(scope, 1, "deliver"))
	if strings.Contains(string(audit), "bucket") || !strings.Contains(string(audit), digest) {
		t.Fatal("unexpected audit scope")
	}
}

func TestKnowledgeBatchFirstPartyOnly(t *testing.T) {
	tenant := "3"
	current := authorization.AuthContext{Principal: authorization.AuthPrincipal{Type: "user"}, Context: authorization.AuthSessionContext{Type: "tenant", TenantID: &tenant}, Token: authorization.TokenFacts{Type: "first_party_access_token"}, Client: authorization.ClientConstraints{Audiences: []string{"addp.api"}, ScopeMode: "unrestricted"}, Authorization: authorization.AuthorizationFacts{RoleAssignments: []authorization.RoleAssignment{{Scope: authorization.AssignmentScope{Type: "tenant", TenantID: &tenant}, Permissions: []string{"knowledge.library.update", "manager.data_item.read", "meta.catalog.read"}}}}}
	if !managerSourceUserCredential(&current, knowledgeBatchIndex) {
		t.Fatal("valid user rejected")
	}
	current.Token.Type = "oauth_access_token"
	current.Client.ScopeMode = "restricted"
	current.Client.Scopes = []string{"addp.api"}
	if managerSourceUserCredential(&current, knowledgeBatchIndex) {
		t.Fatal("OAuth issued a batch")
	}
}
