package execution

import (
	"errors"
	"sort"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ReleaseRef identifies a server-issued, immutable production plan. It carries no authority.
type ReleaseRef struct {
	ManualOnly bool   `json:"manual_only,omitempty"`
	Module     string `json:"module"`
	TaskType   string `json:"task_type"`
	TaskID     uint   `json:"task_id,string"`
	Number     int64  `json:"number,string"`
	Revision   int64  `json:"revision,string"`
	Digest     string `json:"digest"`
}

type ProductionPlan struct {
	Batch   *BusinessBatch        `json:"batch,omitempty"`
	Release ReleaseRef            `json:"release"`
	Steps   map[string]ReleaseRef `json:"steps"`
}

var ErrReleaseUnavailable = errors.New("release unavailable or referenced")

type releaseHead struct {
	TenantID         uint
	ReleaseRef       `gorm:"embedded"`
	WithdrawnThrough int64
	Incoming         int64
}

func (releaseHead) TableName() string { return "common.task_release_heads" }

func EnsureReleaseStore(db *gorm.DB) error {
	return db.Exec(`CREATE TABLE IF NOT EXISTS common.task_release_heads (
 tenant_id BIGINT NOT NULL, module VARCHAR(32) NOT NULL, task_id BIGINT NOT NULL,
 task_type VARCHAR(64) NOT NULL, number BIGINT NOT NULL, revision BIGINT NOT NULL,
 manual_only BOOLEAN NOT NULL, digest VARCHAR(64) NOT NULL, withdrawn_through BIGINT NOT NULL, incoming BIGINT NOT NULL,
 PRIMARY KEY(tenant_id,module,task_id))`).Error
}

func releaseQuery(db *gorm.DB, tenant uint, module string, id uint) *gorm.DB {
	return db.Model(&releaseHead{}).Where("tenant_id = ? AND module = ? AND task_id = ?", tenant, module, id)
}

// InspectProduction batches the read-only preflight. A later publication
// still uses locking reads in ChangeProduction.
type ProductionHead struct {
	Latest           ReleaseRef
	WithdrawnThrough int64
}

func (h ProductionHead) Accepts(r ReleaseRef) bool {
	return !r.ManualOnly && r.Module == h.Latest.Module && r.TaskID == h.Latest.TaskID && r.TaskType == h.Latest.TaskType && r.Number > h.WithdrawnThrough && (r.Number < h.Latest.Number || r == h.Latest)
}

func InspectProduction(db *gorm.DB, tenant uint, refs []ReleaseRef) (map[string]map[uint]ProductionHead, error) {
	byModule := map[string][]uint{}
	for _, r := range refs {
		byModule[r.Module] = append(byModule[r.Module], r.TaskID)
	}
	out := map[string]map[uint]ProductionHead{}
	for module, ids := range byModule {
		var rows []releaseHead
		if err := db.Where("tenant_id=? AND module=? AND task_id IN ?", tenant, module, ids).Find(&rows).Error; err != nil {
			return nil, err
		}
		out[module] = map[uint]ProductionHead{}
		for _, row := range rows {
			out[module][row.TaskID] = ProductionHead{Latest: row.ReleaseRef, WithdrawnThrough: row.WithdrawnThrough}
		}
	}
	return out, nil
}

type releaseKey struct {
	module string
	id     uint
}

// ChangeProduction runs in the owner's transaction, under the definition lock.
// Count each incoming online root once, including transitive dependencies. Holding
// every affected projection lock in key order serializes withdrawal with pinning.
func ChangeProduction(tx *gorm.DB, tenant uint, next ReleaseRef, offline bool, previous, current []ReleaseRef) error {
	if tenant == 0 || next.TaskID == 0 || next.Number < 1 || next.Revision < 1 || len(next.Digest) != 64 || (offline && len(current) > 0) {
		return ErrReleaseUnavailable
	}
	owner := releaseKey{next.Module, next.TaskID}
	old := map[releaseKey]bool{}
	refs := map[releaseKey][]ReleaseRef{owner: nil}
	for _, r := range previous {
		k := releaseKey{r.Module, r.TaskID}
		old[k] = true
		refs[k] = nil
	}
	for _, r := range current {
		k := releaseKey{r.Module, r.TaskID}
		if k == owner {
			return ErrReleaseUnavailable
		}
		refs[k] = append(refs[k], r)
	}
	keys := make([]releaseKey, 0, len(refs))
	for k := range refs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.module == b.module {
			return a.id < b.id
		}
		return a.module < b.module
	})
	for _, k := range keys {
		q := releaseQuery(tx, tenant, k.module, k.id)
		var row releaseHead
		if err := q.Session(&gorm.Session{}).Clauses(clause.Locking{Strength: "UPDATE"}).Limit(1).Find(&row).Error; err != nil {
			return err
		}
		if k == owner {
			if row.Number+1 != next.Number || offline && (row.Incoming != 0 || row.Number <= row.WithdrawnThrough) {
				return ErrReleaseUnavailable
			}
			row.ReleaseRef = next
			if offline {
				row.WithdrawnThrough = next.Number
			}
			if row.TenantID == 0 {
				row.TenantID = tenant
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
			} else if err := q.Select("number", "revision", "task_type", "manual_only", "digest", "withdrawn_through").Updates(&row).Error; err != nil {
				return err
			}
			continue
		}
		for _, r := range refs[k] {
			if !(ProductionHead{Latest: row.ReleaseRef, WithdrawnThrough: row.WithdrawnThrough}).Accepts(r) {
				return ErrReleaseUnavailable
			}
		}
		if (len(refs[k]) > 0) != old[k] {
			if old[k] {
				row.Incoming--
			} else {
				row.Incoming++
			}
			if row.Incoming < 0 {
				return ErrReleaseUnavailable
			}
			if err := q.Update("incoming", row.Incoming).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
