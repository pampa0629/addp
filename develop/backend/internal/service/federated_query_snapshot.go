package service

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/datatype"
	commonExecution "github.com/addp/common/execution"
	commoni18n "github.com/addp/common/middleware/i18n"
	developi18n "github.com/addp/develop/backend/i18n"
	"github.com/addp/develop/backend/internal/models"
	"github.com/google/uuid"
)

const federatedBindingSchema = "addp.federated_query_binding/v1"

var errFederatedBindingInvalid = errors.New("invalid federated query execution binding")

func federatedBindingError(ctx context.Context) error {
	return fmt.Errorf("%s", commoni18n.ForLanguage(commoni18n.Language(ctx), developi18n.MsgFederatedBindingInvalid))
}

func validateFederatedBinding(binding *models.FederatedQueryBinding, selectedID uint) error {
	if binding == nil || binding.SchemaVersion != federatedBindingSchema || selectedID == 0 ||
		binding.SelectedEngineID != selectedID || binding.RuntimeEngineID == 0 ||
		binding.Audience == "" || strings.TrimSpace(binding.Audience) != binding.Audience || len(binding.SourceEngineIDs) == 0 {
		return errFederatedBindingInvalid
	}
	if (binding.Trino != nil) != (binding.Audience == commonExecution.AudienceTrino) {
		return errFederatedBindingInvalid
	}
	if t := binding.Trino; t != nil {
		digest, err := hex.DecodeString(t.ApprovalDigest)
		if err != nil || len(digest) != 32 || t.EngineVersion <= 0 || binding.SelectedEngineID != binding.RuntimeEngineID || binding.Iceberg != nil {
			return errFederatedBindingInvalid
		}
	}
	if table := binding.Iceberg; table != nil {
		id, err := uuid.Parse(table.TableUUID)
		if err != nil || id == uuid.Nil || id.String() != table.TableUUID || table.Alias == "" || table.EngineVersion <= 0 || len(binding.SourceEngineIDs) != 1 || binding.SourceEngineIDs[0] != table.Target.EngineID || !authorizationfacts.IsIcebergTarget(table.Target) {
			return errFederatedBindingInvalid
		}
		if (table.Fields != nil || table.ExplicitProjection) && !datatype.ValidIcebergFields(table.TableUUID, table.Fields, table.ExplicitProjection) {
			return errFederatedBindingInvalid
		}
		if f := table.Filter; f != nil {
			if len(table.Fields) == 0 || !f.Valid(table.TableUUID) {
				return errFederatedBindingInvalid
			}
			found := false
			for _, out := range table.Fields {
				if strings.EqualFold(out.Alias, f.Field.Name) {
					return errFederatedBindingInvalid
				}
				if out.FieldID == f.Field.FieldID || strings.EqualFold(out.Name, f.Field.Name) {
					out.Alias = ""
					if out != f.Field {
						return errFederatedBindingInvalid
					}
					found = true
				}
			}
			if !found && !table.ExplicitProjection {
				return errFederatedBindingInvalid
			}
		}
		if _, _, err := authorizationfacts.MetadataTargetIdentity(table.Target); err != nil {
			return errFederatedBindingInvalid
		}
	}
	seen := map[uint]bool{}
	for _, id := range binding.SourceEngineIDs {
		if id == 0 || id == selectedID || id == binding.RuntimeEngineID || seen[id] {
			return errFederatedBindingInvalid
		}
		seen[id] = true
	}
	return nil
}

func cloneFederatedBinding(binding *models.FederatedQueryBinding) *models.FederatedQueryBinding {
	if binding == nil {
		return nil
	}
	copy := *binding
	copy.SourceEngineIDs = append([]uint(nil), binding.SourceEngineIDs...)
	if binding.Trino != nil {
		trino := *binding.Trino
		copy.Trino = &trino
	}
	if table := binding.Iceberg; table != nil {
		native := *table
		native.Target.Segments = slices.Clone(table.Target.Segments)
		native.Fields = slices.Clone(table.Fields)
		if table.Filter != nil {
			f := *table.Filter
			f.Terms = slices.Clone(f.Terms)
			for i, t := range f.Terms {
				if t.Value != nil {
					v := *t.Value
					f.Terms[i].Value = &v
				}
			}
			native.Filter = &f
		}
		copy.Iceberg = &native
	}
	return &copy
}

func decodeFederatedBinding(value interface{}, selectedID uint) (*models.FederatedQueryBinding, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return nil, errFederatedBindingInvalid
	}
	var binding models.FederatedQueryBinding
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&binding) != nil {
		return nil, errFederatedBindingInvalid
	}
	if err := validateFederatedBinding(&binding, selectedID); err != nil {
		return nil, err
	}
	return &binding, nil
}

func (e *DevExecutor) freezeFederatedExecution(ctx context.Context, task *models.DevTask, tenantID uint) error {
	if !e.isFederatedQuery(ctx, task, tenantID) {
		return nil
	}
	if task.GetEngineID() == nil {
		return federatedBindingError(ctx)
	}
	binding := task.FederatedBinding
	if binding == nil {
		query, _ := task.Content["query"].(string)
		effect, err := ClassifySQLExecutionEffect(query)
		if err != nil || effect != SQLExecutionEffectRead {
			return ErrSQLExecutionUnclassifiable
		}
		binding, err = e.federatedQuery.FreezeBinding(ctx, tenantID, *task.GetEngineID(), query)
		if err != nil {
			return err
		}
	}
	if err := validateFederatedBinding(binding, *task.GetEngineID()); err != nil {
		return federatedBindingError(ctx)
	}
	if table := binding.Iceberg; table != nil {
		query, _ := task.Content["query"].(string)
		if _, err := validateIcebergRead(query, binding.Audience, table); err != nil {
			return err
		}
	}
	task.FederatedBinding = cloneFederatedBinding(binding)
	return nil
}

func federatedAuthorizationEngineIDs(binding *models.FederatedQueryBinding) ([]uint, error) {
	if binding == nil {
		return nil, errFederatedBindingInvalid
	}
	if err := validateFederatedBinding(binding, binding.SelectedEngineID); err != nil {
		return nil, err
	}
	ids := append([]uint(nil), binding.SourceEngineIDs...)
	if binding.SelectedEngineID != binding.RuntimeEngineID || binding.Trino != nil {
		ids = append(ids, binding.SelectedEngineID)
	}
	return ids, nil
}

func restoreFederatedExecution(execution *commonExecution.TaskExecution, task *models.DevTask) error {
	value, exists := execution.ExecutionConfig["federated_query_binding"]
	if !exists {
		return nil
	}
	binding, err := decodeFederatedBinding(value, *task.GetEngineID())
	if err != nil {
		return err
	}
	if table := binding.Iceberg; table != nil {
		query, _ := task.Content["query"].(string)
		if _, err := validateIcebergRead(query, binding.Audience, table); err != nil {
			return err
		}
	}
	task.FederatedBinding = binding
	return nil
}
