package repository

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	commonlogger "github.com/addp/common/logger"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/utils"
)

// Scan can format bindings through GORM's temporary recorder before it
// restores our logger. Restrict the final trace even for preformatted SQL.
type platformTrace struct {
	logger.Interface
	level logger.LogLevel
}

func platformSQLLogger() logger.Interface {
	return platformTrace{commonlogger.RuntimeSQLLogger(), logger.Warn}
}

func (l platformTrace) LogMode(level logger.LogLevel) logger.Interface {
	return platformTrace{l.Interface.LogMode(level), level}
}

func (l platformTrace) ParamsFilter(_ context.Context, sql string, _ ...any) (string, []any) {
	return sql, nil
}

// GORM also sends driver errors through these hooks, outside Trace.
// Preserve its message template, without rendering the driver arguments.
func (l platformTrace) Info(ctx context.Context, msg string, _ ...any)  { l.Interface.Info(ctx, msg) }
func (l platformTrace) Warn(ctx context.Context, msg string, _ ...any)  { l.Interface.Warn(ctx, msg) }
func (l platformTrace) Error(ctx context.Context, msg string, _ ...any) { l.Interface.Error(ctx, msg) }

func (l platformTrace) Trace(ctx context.Context, start time.Time, query func() (string, int64), err error) {
	if l.level == logger.Silent {
		return
	}
	// System has always reported missing rows, unlike the shared polling logger.
	if errors.Is(err, gorm.ErrRecordNotFound) {
		commonlogger.L().ErrorContext(ctx, "数据库记录不存在", "component", "gorm", "source", filepath.Base(utils.FileWithLineNum()), "elapsed_ms", time.Since(start).Milliseconds())
		return
	}
	if err == nil && l.level < logger.Info && (l.level < logger.Warn || time.Since(start) <= 200*time.Millisecond) {
		return
	}
	source := filepath.Base(utils.FileWithLineNum())
	l.Interface.Trace(ctx, start, func() (string, int64) {
		sql, rows := query()
		return statementKind(sql) + " " + source, rows
	}, err)
}

func statementKind(sql string) string {
	word := strings.TrimSpace(sql)
	if i := strings.IndexAny(word, " \t\r\n"); i >= 0 {
		word = word[:i]
	}
	switch op := strings.ToUpper(word); op {
	case "SELECT", "WITH", "INSERT", "UPDATE", "DELETE", "CALL", "CREATE", "ALTER", "DROP", "SET", "SHOW":
		return op
	default:
		return "OTHER"
	}
}
