package engineaccess

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/resourcetree"
	"github.com/addp/system/internal/iam"
	"github.com/google/uuid"
)

type transferTableConfig struct {
	Source struct {
		Locator, Representation string
		Query                   *struct{ Inputs []struct{ Locator string } }
		Protection              []json.RawMessage `json:"protection_choices"`
	}
	Target struct {
		Parent               string `json:"parent_locator"`
		Name, Representation string
		Override             string `json:"override_policy"`
		Policy               struct {
			Mode string `json:"apply_mode"`
		}
	}
	Load struct {
		Mode   string
		Change *struct{ Type string } `json:"change_detection"`
	}
}

func (cfg transferTableConfig) applicable() bool {
	return cfg.Target.Override == "existing_table_append" && cfg.Target.Representation == "native" && cfg.Source.Representation == "native" && len(cfg.Source.Protection) == 0
}

// The worker requests one row per engine. Never extend a table decision to
// another engine, a reversed effect, or a partial combined scope.
func exactTransferEffects(src, dst int64, scopes []iam.ExecutionEngineAccessScope, consuming bool) bool {
	expected := map[int64][]string{src: {"read"}}
	expected[dst] = append(expected[dst], "write")
	if consuming && len(scopes) != 1 || !consuming && len(scopes) != len(expected) {
		return false
	}
	for _, a := range scopes {
		if len(a.Effects) == 0 || !slices.Equal(expected[a.EngineID], a.Effects) {
			return false
		}
		delete(expected, a.EngineID)
	}
	return true
}

// TransferTableCheck is used at both issuance and redemption. The caller
// supplies no locator. The leased execution already contains the resolved
// target, whether or not an override was supplied.
func (s *Service) TransferTableCheck(actor Actor) iam.TransferTableCheck {
	return func(ctx context.Context, id uuid.UUID, attempt int, token uuid.UUID, authorizationID int64, scopes []iam.ExecutionEngineAccessScope) (bool, error) {
		var run struct {
			ExecutionConfig, Source, ParentExecutionID string
			ExecutionAuthorizationID                   *int64
		}
		err := s.repository.db.WithContext(ctx).Table((execution.TaskExecution{}).TableName()).Select("execution_config", "execution_authorization_id", "source", "parent_execution_id").
			Where("tenant_id=? AND execution_id=? AND module=? AND status='running'", actor.TenantID, id.String(), execution.ModuleTransfer).Take(&run).Error
		if err != nil {
			return false, mapError(err)
		}
		var cfg transferTableConfig
		if json.Unmarshal([]byte(run.ExecutionConfig), &cfg) != nil {
			return false, commonapi.ErrForbidden
		}
		if !cfg.applicable() {
			return false, nil
		}
		if run.Source != execution.ModuleOrchestrator || run.ParentExecutionID == "" || authorizationID != 0 && (run.ExecutionAuthorizationID == nil || *run.ExecutionAuthorizationID != authorizationID) {
			return false, commonapi.ErrForbidden
		}
		dst, err := resourcetree.ParseURI(cfg.Target.Parent)
		if err != nil || dst.EngineID == 0 || len(dst.Path) != 1 {
			return false, commonapi.ErrForbidden
		}
		engine, err := s.repository.engine(ctx, actor.TenantID, int64(dst.EngineID), false)
		if err != nil {
			return false, err
		}
		var term string
		switch engine.EngineType {
		case "postgresql":
			term = "schema"
		case "mysql":
			term = "database"
		default:
			return false, nil
		}
		src, err := resourcetree.ParseURI(cfg.Source.Locator)
		if err != nil || src.EngineID == 0 || !exactTransferEffects(int64(src.EngineID), int64(dst.EngineID), scopes, authorizationID != 0) {
			return false, commonapi.ErrForbidden
		}
		req := client.TransferTableWriteRequest{
			ExecutionID: id.String(), Attempt: attempt, LeaseToken: token.String(), EngineVersion: engine.Version,
			Target: plugin.TabularItemPath(dst.EngineID, term, strings.TrimSpace(dst.LastSegment()), strings.TrimSpace(cfg.Target.Name)),
		}
		decision, err := s.CheckTransferTableWrite(ctx, actor, req)
		if err != nil {
			return false, err
		}
		if decision.Plan.Mode != "existing" {
			return false, commonapi.ErrForbidden
		}
		return true, nil
	}
}

// Only a standalone table run whose complete read and write scopes are
// rechecked can continue across a principal-wide version change. A parent
// execution or execution authorization remains pinned to its issued version.
func (run transferExecution) revalidatesActor(cfg transferTableConfig) bool {
	return run.Source == execution.ModuleTransfer && run.ParentExecutionID == "" &&
		(run.TriggerType == execution.TriggerTypeManual || run.TriggerType == execution.TriggerTypeScheduled) &&
		run.ExecutionAuthorizationID == nil && run.AuthorizationExpiresAt == nil &&
		cfg.Source.Representation == "native" && len(cfg.Source.Protection) == 0
}

// Resolve owner facts outside the IAM transaction, using the frozen source
// set for both the initial decision and every renewal.
func (s *Service) transferTableRead(ctx context.Context, tenant int64, user userProvenance, cfg transferTableConfig) (*sourceReadRequest, error) {
	src, err := resourcetree.ParseURI(cfg.Source.Locator)
	if err != nil || src.EngineID == 0 {
		return nil, commonapi.ErrForbidden
	}
	engine, err := s.repository.engine(ctx, tenant, int64(src.EngineID), false)
	if err != nil {
		return nil, err
	}
	model, err := dbbridge.EngineCatalogModel(engine.EngineType)
	if err != nil || engine.DeletedAt != nil || engine.LifecycleState != "active" {
		return nil, commonapi.ErrForbidden
	}
	locators := []string{cfg.Source.Locator}
	if cfg.Source.Query != nil && len(cfg.Source.Query.Inputs) > 0 {
		locators = nil
		for _, item := range cfg.Source.Query.Inputs {
			locators = append(locators, item.Locator)
		}
	}
	var targets []plugin.EngineCatalogPath
	for _, uri := range locators {
		loc, err := resourcetree.ParseURI(strings.TrimSpace(uri))
		if err != nil || loc.EngineID != src.EngineID {
			return nil, commonapi.ErrForbidden
		}
		path, err := resourcetree.EngineCatalogPathFromLocator(model, loc)
		if err != nil {
			return nil, commonapi.ErrForbidden
		}
		targets = append(targets, path)
	}
	set, err := plugin.NewQueryReadSet(targets...)
	if err != nil || len(set.Paths) != len(locators) {
		return nil, commonapi.ErrForbidden
	}
	bindings, err := s.resolveReadBindings(ctx, tenant, set.Paths)
	if err != nil {
		return nil, err
	}
	return &sourceReadRequest{TenantID: tenant, Source: user, Action: "read", Targets: set.Paths, Bindings: bindings}, nil
}
