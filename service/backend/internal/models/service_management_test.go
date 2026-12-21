package models

import "testing"

func TestServiceOwnerHistory(t *testing.T) {
	admin := ServiceActor{Tenant: 7, Principal: 31, Membership: 1, Administrator: true}
	if !admin.Owns(7, 0, 0) || admin.Owns(8, 0, 0) || admin.Owns(7, 0, 1) || admin.Owns(7, 31, 31) {
		t.Fatal("tenant admin fallback applies only to unassigned services in this tenant")
	}
	if !admin.Owns(7, 1, 22) || !admin.Owns(7, 0, 31) {
		t.Fatal("explicit transfer must use membership, creator uses principal")
	}
	admin.Administrator = false
	if admin.Owns(7, 0, 0) {
		t.Fatal("unassigned service exposed")
	}
	m := MapService{PublisherID: 31}
	if m.InitialOwner() != 31 {
		t.Fatal("missing legacy publisher")
	}
	m.CreatedBy = 22
	if m.InitialOwner() != 22 {
		t.Fatal("publisher superseded creator")
	}
}
