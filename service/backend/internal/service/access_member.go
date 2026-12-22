package service

import (
	"context"
	"strings"
	"unicode/utf8"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
)

// Only owners may select recipients. A delegated application manager may not
// appoint another manager or use the tenant member search.
func (s *ApplicationAccess) ManagerCandidates(ctx context.Context, a ApplicationScope, term string) ([]client.ServiceMember, error) {
	r, err := s.responsibility(ctx, a)
	if err != nil {
		return nil, err
	}
	if !r.Owner {
		return nil, commonapi.ErrForbidden
	}
	return searchMembers(ctx, s.system.WithTenantID(a.Tenant), term)
}

func (s *MapService) AccessCandidates(ctx context.Context, tenant, actor, id uint, term string) ([]client.ServiceMember, error) {
	if err := s.mapOwnedBy(ctx, tenant, actor, id); err != nil {
		return nil, err
	}
	return searchMembers(ctx, s.system.WithTenantID(tenant), term)
}

func searchMembers(ctx context.Context, system *client.SystemServiceClient, term string) ([]client.ServiceMember, error) {
	term = strings.TrimSpace(term)
	if term == "" || utf8.RuneCountInString(term) > 128 {
		return nil, commonapi.ErrBadRequest
	}
	return system.ServiceMembers(ctx, client.ServiceMemberLookup{Search: term})
}

// Never drop a grant or prevent revocation when the member is no longer
// active or identity information cannot be read.
func resolveMembers(ctx context.Context, system *client.SystemServiceClient, ids []uint) []client.ServiceMember {
	members := make([]client.ServiceMember, len(ids))
	positions := make(map[uint]int, len(ids))
	for i, id := range ids {
		members[i].MembershipID = id
		positions[id] = i
	}
	for len(ids) > 0 {
		n := min(len(ids), client.ServiceMemberBatchSize)
		rows, err := system.ServiceMembers(ctx, client.ServiceMemberLookup{MembershipIDs: ids[:n]})
		if err != nil {
			break
		}
		for _, row := range rows {
			if i, ok := positions[row.MembershipID]; ok {
				members[i] = row
			}
		}
		ids = ids[n:]
	}
	return members
}
