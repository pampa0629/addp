package middleware

import (
	"context"
	"time"
)

// UsageCount 返回已落库的 API Consumer 使用事件数量。
// 该统计只覆盖经过 API Key 认证的 Query/WMS 请求，不能推导匿名或第一方调用量。
func (m *AccessLoggerMiddleware) UsageCount(ctx context.Context, consumerID uint, serviceType, serviceName string, from, to time.Time) (int64, error) {
	if m == nil || m.db == nil || consumerID == 0 {
		return 0, nil
	}
	query := m.db.WithContext(ctx).Table(m.table).
		Where("api_consumer_id = ? AND service_type = ? AND service_name = ?", consumerID, serviceType, serviceName)
	if !from.IsZero() {
		query = query.Where("accessed_at >= ?", from)
	}
	if !to.IsZero() {
		query = query.Where("accessed_at < ?", to)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}
