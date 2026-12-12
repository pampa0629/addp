package logger

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"gorm.io/gorm"
	gormLogger "gorm.io/gorm/logger"
)

// RuntimeSQLLogger keeps polling queries quiet unless the caller opts into DB.Debug().
func RuntimeSQLLogger() gormLogger.Interface {
	return WithoutSQLValues(&gormSlogLogger{logger: With("component", "gorm"), logLevel: gormLogger.Warn})
}

type gormSlogLogger struct {
	logger   *slog.Logger
	logLevel gormLogger.LogLevel
}

func (l *gormSlogLogger) LogMode(level gormLogger.LogLevel) gormLogger.Interface {
	clone := *l
	clone.logLevel = level
	return &clone
}

func (l *gormSlogLogger) Info(ctx context.Context, msg string, data ...interface{}) {
	if l.logLevel < gormLogger.Info {
		return
	}
	l.logger.Info(msg, "data", data)
}

func (l *gormSlogLogger) Warn(ctx context.Context, msg string, data ...interface{}) {
	if l.logLevel < gormLogger.Warn {
		return
	}
	l.logger.Warn(msg, "data", data)
}

func (l *gormSlogLogger) Error(ctx context.Context, msg string, data ...interface{}) {
	if l.logLevel < gormLogger.Error {
		return
	}
	l.logger.Error(msg, "data", data)
}

func (l *gormSlogLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	const slow = 200 * time.Millisecond
	elapsed := time.Since(begin)
	var level slog.Level
	var msg string
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return
	case err != nil && l.logLevel >= gormLogger.Error:
		level, msg = slog.LevelError, "数据库执行失败"
	case elapsed > slow && l.logLevel >= gormLogger.Warn:
		level, msg = slog.LevelWarn, "数据库执行耗时较长"
	case l.logLevel >= gormLogger.Info:
		level, msg = slog.LevelInfo, "数据库执行完成"
	default:
		return
	}
	sql, rows := fc()
	fields := []any{"sql", sql, "rows", rows, "elapsed_ms", elapsed.Milliseconds()}
	if err != nil {
		fields = append(fields, "error", err)
	} else if level == slog.LevelWarn {
		fields = append(fields, "slow_threshold_ms", slow.Milliseconds())
	}
	l.logger.Log(ctx, level, msg, fields...)
}
