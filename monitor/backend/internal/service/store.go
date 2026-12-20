package service

import (
	_ "embed"
	"strings"

	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	monitorModels "github.com/addp/monitor/internal/models"
	"gorm.io/gorm"
)

const (
	monitorPostgresVersion = 3
	monitorMySQLVersion    = 6
)

func RequireMonitorStore(db *gorm.DB) error {
	if db.Dialector.Name() == "mysql" {
		return schema.RequireMySQL(db, "monitor", monitorMySQLVersion)
	}
	return schema.Require(db, "monitor", monitorPostgresVersion)
}

//go:embed tables.mysql.sql
var mysqlSchema string

func PrepareMonitorStore(db *gorm.DB) error {
	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		return err
	}
	if db.Dialector.Name() == "mysql" {
		return schema.MigrateMySQL(db, "monitor", monitorMySQLVersion, func(conn *gorm.DB) error {
			ddl, err := database.RenderMySQLDDL(conn, mysqlSchema)
			if err != nil {
				return err
			}
			for _, statement := range strings.Split(ddl, ";") {
				if statement = strings.TrimSpace(statement); statement != "" {
					if err := conn.Exec(statement).Error; err != nil {
						return err
					}
				}
			}
			for _, table := range []string{"platform_alert_incidents", "platform_alert_events"} {
				if !conn.Migrator().HasColumn(table, "credential_expiry_evidence") {
					if err := conn.Exec("ALTER TABLE " + table + " ADD COLUMN credential_expiry_evidence JSON").Error; err != nil {
						return err
					}
				}
			}
			return nil
		})
	}
	return schema.Migrate(db, "monitor", monitorPostgresVersion, EnsureMonitorStore)
}

func EnsureMonitorStore(db *gorm.DB) error {
	if err := schema.EnsureNamespace(db, "monitor"); err != nil {
		return err
	}
	if err := migratePlatformAlertStore(db, "monitor"); err != nil {
		return err
	}
	if err := db.AutoMigrate(
		&monitorModels.AlertIncident{},
		&monitorModels.CDCTargetWriteWindow{},
		&monitorModels.AlertEvent{},
		&monitorModels.AlertRule{},
		&monitorModels.NotificationRoute{},
		&monitorModels.WebhookDestination{},
		&monitorModels.WebhookDelivery{},
		&monitorModels.EmailDestination{},
		&monitorModels.EmailDelivery{},
		&monitorModels.ResourceQueryPolicy{}, &monitorModels.RuntimePolicy{}, &monitorModels.MonitoringTarget{}, &monitorModels.AutomaticCollectionScope{},
		&monitorModels.SMTPRelay{}, &monitorModels.ResourceAlertRule{},
		&monitorModels.HTTPAlertRule{}, &monitorModels.ProcessAlertRule{}, &monitorModels.ServiceAvailabilityRule{},
		&monitorModels.LogPipelinePolicy{}, &monitorModels.LogPipelineNode{}, &monitorModels.LogObserverBoot{},
		&monitorModels.PlatformAlertIncident{}, &monitorModels.PlatformAlertEvent{}, &monitorModels.PlatformAlertDestination{}, &monitorModels.PlatformAlertDelivery{},
	); err != nil {
		return err
	}
	// The old two-column index would reject independent mounts. AutoMigrate has
	// already populated empty dimensions/keys for existing scalar rules.
	if err := db.Exec("DROP INDEX IF EXISTS monitor.uq_resource_rule_subject").Error; err != nil {
		return err
	}
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS uq_monitor_platform_alert_active
 ON monitor.platform_alert_incidents(category, subject_kind, subject_id, signal) WHERE status IN ('open','acknowledged')`).Error; err != nil {
		return err
	}
	if err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_monitor_platform_alert_due
 ON monitor.platform_alert_deliveries(next_attempt_at, id) WHERE status IN ('pending','delivering')`).Error; err != nil {
		return err
	}
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS uq_monitor_active_alert_fingerprint
		ON monitor.alert_incidents (fingerprint)
		WHERE status IN ('open', 'acknowledged')`).Error; err != nil {
		return err
	}
	if err := db.Exec("DROP INDEX IF EXISTS monitor.idx_monitor_webhook_delivery_due").Error; err != nil {
		return err
	}
	if err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_monitor_webhook_delivery_pending
		ON monitor.webhook_deliveries (next_attempt_at, id)
		WHERE status = 'pending'`).Error; err != nil {
		return err
	}
	if err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_monitor_webhook_delivery_expired_lease
		ON monitor.webhook_deliveries (lease_expires_at, id)
		WHERE status = 'delivering'`).Error; err != nil {
		return err
	}
	if err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_monitor_email_delivery_pending
		ON monitor.email_deliveries (next_attempt_at, id)
		WHERE status = 'pending'`).Error; err != nil {
		return err
	}
	if err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_monitor_email_delivery_expired_lease
		ON monitor.email_deliveries (lease_expires_at, id)
		WHERE status = 'delivering'`).Error; err != nil {
		return err
	}
	// Converge platform subscriptions and pending deliveries atomically. Historical
	// events and completed deliveries remain immutable; tenant alerts are separate.
	return db.Exec(`WITH changed AS (
 UPDATE monitor.platform_alert_destinations
 SET event_types = event_types - 'escalated',
     enabled = enabled AND jsonb_array_length(event_types - 'escalated') > 0,
     version = version + 1, updated_at = clock_timestamp()
 WHERE event_types @> '["escalated"]'::jsonb
 RETURNING id, enabled
)
UPDATE monitor.platform_alert_deliveries
 SET status = 'cancelled', secret_ciphertext = '', next_attempt_at = NULL
 WHERE status = 'pending' AND (
   destination_id IN (SELECT id FROM changed WHERE NOT enabled)
   OR event_id IN (SELECT id FROM monitor.platform_alert_events WHERE type = 'escalated')
 )`).Error
}
