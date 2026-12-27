package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/doris"
	"github.com/addp/common/events"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"gorm.io/gorm"
)

var ErrDorisReplica = errors.New("invalid Doris replica registration")

func isDorisReplica(kind string, info models.ConnectionInfo) bool {
	return strings.EqualFold(strings.TrimSpace(kind), "doris") && doris.IsReplica(plugin.ConnectionInfo(info))
}

func IsDorisReplica(e *models.Engine) bool {
	return e != nil && isDorisReplica(e.EngineType, e.ConnectionInfo)
}

func preserveReplica(kind string, src, dst models.ConnectionInfo) {
	if isDorisReplica(kind, src) && dst != nil {
		dst[doris.ReplicaSourceKey] = src[doris.ReplicaSourceKey]
	}
}

func setReplicaSource(e *models.Engine, id uint) {
	e.ConnectionInfo[doris.ReplicaSourceKey] = strconv.FormatUint(uint64(id), 10)
}

// DorisSourceID returns zero only for a replica registered without a source.
func DorisSourceID(e *models.Engine) *uint {
	if !isDorisReplica(e.EngineType, e.ConnectionInfo) {
		return nil
	}
	raw, _ := e.ConnectionInfo[doris.ReplicaSourceKey].(string)
	id, err := strconv.ParseUint(raw, 10, strconv.IntSize)
	if err != nil || strconv.FormatUint(id, 10) != raw {
		return nil
	}
	v := uint(id)
	return &v
}

func matchesReplica(e *models.Engine, source *uint) bool {
	if source == nil {
		return !isDorisReplica(e.EngineType, e.ConnectionInfo)
	}
	id := DorisSourceID(e)
	return id != nil && *id == *source
}

func validateDorisEndpoint(info models.ConnectionInfo) error {
	if err := plugin.ValidateConnectionInfo("doris", plugin.ConnectionInfo(info)); err != nil {
		return ErrDorisReplica
	}
	for _, key := range []string{"host", "database", "user"} {
		value, _ := info[key].(string)
		if strings.TrimSpace(value) == "" || strings.TrimSpace(value) != value {
			return ErrDorisReplica
		}
	}
	for _, key := range []string{"port", "http_port"} {
		if port, ok := info[key]; ok {
			n, err := strconv.ParseUint(fmt.Sprint(port), 10, 16)
			if err != nil || n == 0 {
				return ErrDorisReplica
			}
		}
	}
	return nil
}

func validateReplicaAccount(info models.ConnectionInfo) error {
	if err := validateDorisEndpoint(info); err != nil {
		return err
	}
	user := strings.ToLower(strings.TrimSpace(info["user"].(string)))
	if user == "root" || user == "admin" {
		return ErrDorisReplica
	}
	return nil
}

func (s *EngineService) UpdateWithReplica(id, tenant, actor uint, req *models.EngineUpdateRequest) (*models.Engine, error) {
	if req == nil || req.DorisReplica == nil {
		return s.Update(id, tenant, req)
	}
	engine, _, err := s.registerDoris(nil, req, id, actor, tenant)
	return engine, err
}

// Suppress notifications inside the transaction. Consumers must never observe
// a partial registration, even when the second insert fails.
func (s *EngineService) registerDoris(create *models.EngineCreateRequest, update *models.EngineUpdateRequest, id, actor, tenant uint) (*models.Engine, bool, error) {
	if tenant == 0 || actor == 0 {
		return nil, false, ErrResourceForbidden
	}
	var source *models.Engine
	var created bool
	var replicaID uint
	var action string
	err := s.repo.RegistrationTransaction(func(repo *repository.EngineRepository) error {
		tx := *s
		tx.repo = repo
		tx.eventPublisher = nil
		var binding *models.DorisReplicaRegistration
		var err error
		if create != nil {
			if create.EngineType != "doris" || (create.EngineOrigin != "" && create.EngineOrigin != "general") || validateDorisEndpoint(create.ConnectionInfo) != nil {
				return ErrDorisReplica
			}
			binding = create.DorisReplica
			if create.DorisReadOnly {
				if binding != nil || validateReplicaAccount(create.ConnectionInfo) != nil {
					return ErrDorisReplica
				}
				source, created, err = tx.create(create, actor, tenant, new(uint))
				return err
			}
			source, created, err = tx.create(create, actor, tenant, nil)
		} else {
			locked, lockErr := repo.LockTenantDoris(id, tenant)
			if lockErr != nil || isDorisReplica(locked.EngineType, locked.ConnectionInfo) {
				return ErrDorisReplica
			}
			copy := *update
			binding, copy.DorisReplica = copy.DorisReplica, nil
			source, err = tx.Update(id, tenant, &copy)
		}
		if err != nil {
			return err
		}
		if validateDorisEndpoint(source.ConnectionInfo) != nil || source.IsBuiltin || source.LifecycleState != models.EngineLifecycleActive || source.EngineOrigin != "general" || binding == nil {
			return ErrDorisReplica
		}
		// POST may replay an existing pair but must never edit an existing source.
		replicaID, action, err = tx.bindReplica(source, binding, actor, tenant, create != nil && !created)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	if s.eventPublisher != nil {
		if created {
			_ = s.eventPublisher.PublishEngineChange(context.Background(), source.ID, events.ActionCreate)
		} else if update != nil {
			_ = s.eventPublisher.PublishEngineChange(context.Background(), source.ID, events.ActionUpdate)
		}
		if action != "" {
			_ = s.eventPublisher.PublishEngineChange(context.Background(), replicaID, action)
		}
	}
	return source, created, nil
}

func (s *EngineService) bindReplica(source *models.Engine, b *models.DorisReplicaRegistration, actor, tenant uint, replay bool) (uint, string, error) {
	var replica *models.Engine
	var action string
	if b.EngineID != 0 {
		if b.Version < 1 || b.Name != "" || b.Description != "" || b.ConnectionInfo != nil || b.EngineID == source.ID {
			return 0, "", ErrDorisReplica
		}
		var err error
		replica, err = s.repo.LockTenantDoris(b.EngineID, tenant)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return 0, "", ErrDorisReplica
			}
			return 0, "", err
		}
		current := DorisSourceID(replica)
		if current == nil || (*current != 0 && *current != source.ID) {
			return 0, "", ErrDorisReplica
		}
		if *current == 0 {
			if replay {
				return 0, "", ErrDorisReplica
			}
			if b.Version != replica.Version {
				return 0, "", ErrEngineVersionConflict
			}
			setReplicaSource(replica, source.ID)
			if err := s.persistEngine(replica); err != nil {
				return 0, "", err
			}
			action = events.ActionUpdate
		}
	} else {
		if b.Version != 0 || strings.TrimSpace(b.Name) == "" || validateReplicaAccount(b.ConnectionInfo) != nil {
			return 0, "", ErrDorisReplica
		}
		var err error
		var added bool
		replica, added, err = s.create(&models.EngineCreateRequest{EngineType: "doris", Name: b.Name, Description: b.Description, ConnectionInfo: b.ConnectionInfo, CreatedByMembershipID: source.CreatedByMembershipID}, actor, tenant, &source.ID)
		if err != nil {
			return 0, "", err
		}
		if added {
			if replay {
				return 0, "", ErrDorisReplica
			}
			action = events.ActionCreate
		}
	}
	if validateReplicaAccount(replica.ConnectionInfo) != nil || replica.LifecycleState != models.EngineLifecycleActive || replica.ID == source.ID || replica.ConnectionInfo["database"] != source.ConnectionInfo["database"] {
		return 0, "", ErrDorisReplica
	}
	return replica.ID, action, nil
}
