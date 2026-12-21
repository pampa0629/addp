package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/addp/common/execution"
	commonrepo "github.com/addp/common/repository"
	"github.com/addp/common/scheduler"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	healthJob   = "health-check"
	metadataJob = "metadata-refresh"
)

type periodicJob struct {
	name, cron string
	location   *time.Location
	registered func() bool
	service    *RegisteredServiceService
	db         *gorm.DB
}

// The common scheduler wakes both replicas every minute, including between
// sparse cron ticks so an incomplete run can be resumed after session loss.
func (s *RegisteredServiceService) ScheduleMaintenance(ctx context.Context, runner scheduler.Scheduler, db *gorm.DB, location *time.Location, registered func() bool, health, metadata string) error {
	for _, job := range []periodicJob{
		{healthJob, health, location, registered, s, db},
		{metadataJob, metadata, location, registered, s, db},
	} {
		if err := runner.Schedule(ctx, job.name, "* * * * *", job.run); err != nil {
			return err
		}
	}
	return nil
}

func (j periodicJob) run(ctx context.Context, _ string) error {
	if ctx.Err() != nil || !j.registered() {
		return nil
	}
	return commonrepo.WithSessionLock(ctx, j.db, "service.maintenance/"+j.name, func(conn *sql.Conn) error {
		// Never fall back to the pool after a lost session, even for the progress write.
		db := j.db.WithContext(ctx)
		db.Statement.ConnPool = conn
		now, err := execution.DatabaseNow(db)
		if err != nil {
			return err
		}
		return j.resume(ctx, db, now)
	})
}

func (j periodicJob) resume(ctx context.Context, db *gorm.DB, now time.Time) error {
	minute := now.In(j.location).Truncate(time.Minute)
	next, err := scheduler.NewExpressionBuilder().NextRunTime(j.cron, minute.Add(-time.Minute))
	if err != nil {
		return err
	}
	var progress models.MaintenanceProgress
	if err := db.Where("job = ?", j.name).Limit(1).Find(&progress).Error; err != nil {
		return err
	}
	if progress.LastID < progress.UpperID {
		return j.process(ctx, db, &progress)
	}
	if !next.Equal(minute) || progress.Slot >= minute.Unix()/60 || ctx.Err() != nil || !j.registered() {
		return nil
	}
	progress = models.MaintenanceProgress{Job: j.name, Slot: minute.Unix() / 60}
	if err := j.candidates(db).Select("COALESCE(MAX(id), 0)").Scan(&progress.UpperID).Error; err != nil {
		return err
	}
	if err := db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&progress).Error; err != nil {
		return err
	}
	return j.process(ctx, db, &progress)
}

func (j periodicJob) candidates(db *gorm.DB) *gorm.DB {
	q := db.Model(&models.RegisteredService{}).Where("status = ?", "active")
	if j.name == metadataJob {
		q = q.Where("service_type IN ?", []string{"wms", "wfs", "wmts", "ogc_api"})
	}
	return q
}

func (j periodicJob) process(ctx context.Context, db *gorm.DB, p *models.MaintenanceProgress) error {
	for p.LastID < p.UpperID && ctx.Err() == nil && j.registered() {
		var item models.RegisteredService
		err := j.candidates(db).Select("id", "tenant_id", "service_name", "service_type", "endpoint_url", "health_check_url", "auth_type", "auth_config").Where("id > ? AND id <= ?", p.LastID, p.UpperID).Order("id").Take(&item).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return advance(db, p, p.UpperID)
		}
		if err != nil {
			return err
		}
		if !j.registered() || ctx.Err() != nil {
			return nil
		}
		var metadata *upstreamMetadata
		updates := map[string]any{"status": "active"}
		if j.name == healthJob {
			result := j.service.performHealthCheck(ctx, &item)
			updates["last_checked_at"] = gorm.Expr("CURRENT_TIMESTAMP")
			if result.Status != "healthy" {
				updates["status"] = "error"
				updates["error_message"] = result.Message
			}
		} else {
			metadata, err = j.service.fetchMetadata(ctx, &item)
			if err == nil {
				err = metadata.validateLayers()
			}
			if err != nil {
				metadata = nil
				updates["status"] = "error"
				updates["error_message"] = err.Error()
			}
		}
		if !j.registered() || ctx.Err() != nil {
			return nil
		}
		err = db.Transaction(func(tx *gorm.DB) error {
			var current models.RegisteredService
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "status", "service_type", "endpoint_url", "auth_type", "auth_config", "health_check_url").Where("id = ? AND tenant_id = ?", item.ID, item.TenantID).Take(&current).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if err == nil && sameTarget(&current, &item) {
				repo := repository.NewRegisteredServiceRepository(tx)
				if metadata != nil {
					if err := saveMetadata(repo, &item, metadata, true); err != nil {
						return err
					}
				}
				if err := repo.Update(item.ID, item.TenantID, updates); err != nil {
					return err
				}
			}
			if ctx.Err() != nil || !j.registered() {
				return errors.New("maintenance eligibility lost")
			}
			return advance(tx, p, int64(item.ID))
		})
		if err != nil {
			return fmt.Errorf("%s service %d: %w", j.name, item.ID, err)
		}
		p.LastID = int64(item.ID)
	}
	return nil
}

func advance(db *gorm.DB, p *models.MaintenanceProgress, last int64) error {
	result := db.Model(&models.MaintenanceProgress{}).Where("job = ? AND slot = ? AND last_id = ?", p.Job, p.Slot, p.LastID).Update("last_id", last)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("maintenance progress changed")
	}
	return nil
}

// At 02:00 both tasks may legitimately update the same record. Compare the
// actual upstream configuration, not updated_at (also changed by the other job).
func sameTarget(current, original *models.RegisteredService) bool {
	return current.Status == "active" && current.ServiceType == original.ServiceType &&
		current.EndpointURL == original.EndpointURL && current.HealthCheckURL == original.HealthCheckURL &&
		current.AuthType == original.AuthType && reflect.DeepEqual(current.AuthConfig, original.AuthConfig)
}
