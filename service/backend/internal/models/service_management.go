package models

// ServiceManager is separate from the narrower application grant operator.
type ServiceManager ApplicationManager

func (ServiceManager) TableName() string { return "service.service_managers" }

// ServiceActor comes exclusively from the authenticated tenant context.
type ServiceActor struct {
	Tenant, Principal, Membership uint
	Administrator                 bool
	ManageApplications            bool
}

func (a ServiceActor) Valid(tenant uint) bool {
	return tenant != 0 && a.Tenant == tenant && a.Principal != 0 && a.Membership != 0
}

// A transfer supersedes the initial owner permanently. Only unassigned
// historical definitions fall back to the tenant administrator.
func (a ServiceActor) Owns(tenant, ownerMembership, creator uint) bool {
	if !a.Valid(tenant) {
		return false
	}
	if ownerMembership != 0 {
		return ownerMembership == a.Membership
	}
	return a.Principal == creator || (creator == 0 && a.Administrator)
}

func (m MapService) InitialOwner() uint {
	if m.CreatedBy != 0 {
		return m.CreatedBy
	}
	return m.PublisherID
}
