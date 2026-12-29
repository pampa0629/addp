package middleware

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/addp/gateway/pkg/client"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// AccessLoggerMiddleware 访问日志中间件
type AccessLoggerMiddleware struct {
	db    *gorm.DB
	table string
}

// AccessLog 访问日志模型
type AccessLog struct {
	ID               uint      `gorm:"primaryKey;column:id"`
	APIConsumerID    *uint     `gorm:"column:api_consumer_id"`
	ServiceType      string    `gorm:"column:service_type;size:32"`
	ServiceID        *uint     `gorm:"column:service_id"`
	RequestID        string    `gorm:"column:request_id;size:128"`
	Success          bool      `gorm:"column:success;default:false"`
	CredentialPrefix string    `gorm:"column:api_credential_prefix;size:20"`
	ServiceName      string    `gorm:"column:service_name;size:255"`
	RequestMethod    string    `gorm:"column:request_method;size:10"`
	RequestPath      string    `gorm:"column:request_path;type:text"`
	RequestParams    string    `gorm:"column:request_params;type:jsonb"` // JSONB stored as string
	ResponseStatus   int       `gorm:"column:response_status"`
	ResponseTimeMs   int       `gorm:"column:response_time_ms"`
	CacheHit         bool      `gorm:"column:cache_hit;default:false"`
	RateLimited      bool      `gorm:"column:rate_limited;default:false"`
	AccessedAt       time.Time `gorm:"column:accessed_at;default:now()"`
}

// TableName 指定表名
func (AccessLog) TableName() string {
	return postgresAccessLogTable
}

// NewAccessLoggerMiddleware 创建访问日志中间件
func NewAccessLoggerMiddleware(db *gorm.DB) *AccessLoggerMiddleware {
	table := postgresAccessLogTable
	if db != nil && db.Dialector.Name() == "mysql" {
		table = mysqlAccessLogTable
	}
	return &AccessLoggerMiddleware{db: db, table: table}
}

// Handler 中间件处理函数
func (m *AccessLoggerMiddleware) Handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		startTime := time.Now()

		// 使用 ResponseWriter wrapper 捕获响应状态
		writer := &responseWriter{
			ResponseWriter: c.Writer,
			statusCode:     200, // 默认 200
			context:        c,
		}
		c.Writer = writer

		// 执行请求
		c.Next()

		responseTime := time.Since(startTime).Milliseconds()
		accessLog := m.buildAccessLog(c, writer.statusCode, int(responseTime))
		if accessLog != nil {
			go m.writeAccess(accessLog)
		}
	}
}

// responseWriter 自定义 ResponseWriter 用于捕获状态码
type responseWriter struct {
	gin.ResponseWriter
	statusCode  int
	wroteHeader bool
	context     *gin.Context
}

func (w *responseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.statusCode = code
	if serviceID := w.Header().Get("X-ADDP-Service-ID"); serviceID != "" && w.context != nil {
		w.context.Set("external_service_id", serviceID)
	}
	// Service uses this hop-local header to bind the resolved service ID to the
	// usage event. Do not expose that implementation detail to API consumers.
	w.Header().Del("X-ADDP-Service-ID")
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseWriter) Write(data []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (m *AccessLoggerMiddleware) buildAccessLog(
	c *gin.Context,
	statusCode int,
	responseTimeMs int,
) *AccessLog {
	if m.db == nil {
		return nil
	}

	infoRaw, exists := c.Get("api_consumer_info")
	info, ok := infoRaw.(*client.APIConsumerCredentialValidationResponse)
	if !exists || !ok || info == nil {
		return nil
	}

	credentialPrefix := ""
	if prefix, exists := c.Get("api_credential_prefix"); exists {
		if p, ok := prefix.(string); ok {
			credentialPrefix = p
		}
	}

	cacheHit := false
	if hit, exists := c.Get("cache_hit"); exists {
		if h, ok := hit.(bool); ok {
			cacheHit = h
		}
	}

	serviceType, serviceName := externalServiceRoute(c.Request.URL.Path)
	var serviceID *uint
	raw, _ := c.Get("external_service_id")
	serviceIDText, _ := raw.(string)
	if serviceIDText == "" {
		serviceIDText = c.Writer.Header().Get("X-ADDP-Service-ID")
	}
	if serviceIDText != "" {
		if parsed, err := strconv.ParseUint(serviceIDText, 10, 32); err == nil && parsed > 0 {
			id := uint(parsed)
			serviceID = &id
		}
	}
	requestID := c.Writer.Header().Get("X-Request-ID")
	if requestID == "" {
		requestID = c.GetHeader("X-Request-ID")
	}
	return &AccessLog{
		APIConsumerID:    &info.APIConsumerID,
		CredentialPrefix: credentialPrefix,
		ServiceType:      serviceType,
		ServiceID:        serviceID,
		RequestID:        requestID,
		Success:          statusCode >= 200 && statusCode < 400,
		ServiceName:      serviceName,
		RequestMethod:    c.Request.Method,
		RequestPath:      c.Request.URL.Path,
		RequestParams:    safeRequestParams(c.Request.URL.Query()),
		ResponseStatus:   statusCode,
		ResponseTimeMs:   responseTimeMs,
		CacheHit:         cacheHit,
		RateLimited:      statusCode == 429,
		AccessedAt:       time.Now(),
	}
}

func safeRequestParams(query url.Values) string {
	requestParams := make(map[string]any)
	if len(query) > 0 {
		safeQuery := make(url.Values, len(query))
		for key, values := range query {
			if isSensitiveParameterName(key) {
				safeQuery[key] = []string{"[REDACTED]"}
				continue
			}
			safeQuery[key] = append([]string(nil), values...)
		}
		requestParams["query"] = safeQuery
	}
	paramsJSON, _ := json.Marshal(requestParams)
	return string(paramsJSON)
}

func isSensitiveParameterName(name string) bool {
	normalized := strings.NewReplacer("-", "_", ".", "_", "[", "_", "]", "_").Replace(strings.ToLower(name))
	for _, marker := range []string{
		"password", "passwd", "secret", "token", "credential", "authorization", "cookie",
		"challenge", "verifier", "signature", "private_key", "api_key", "nonce", "otp",
	} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return normalized == "code" || normalized == "state" || normalized == "key" ||
		strings.HasSuffix(normalized, "_code") || strings.HasSuffix(normalized, "_state") ||
		strings.HasSuffix(normalized, "_key")
}

func (m *AccessLoggerMiddleware) writeAccess(accessLog *AccessLog) {
	if m == nil || m.db == nil || accessLog == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := m.db.WithContext(ctx).Table(m.table).Create(accessLog).Error; err != nil {
		log.Printf("Failed to write access log: %v", err)
	}
}

// CleanupOldLogs 清理旧日志（建议定期调用，例如每天清理 30 天前的日志）
func (m *AccessLoggerMiddleware) CleanupOldLogs(days int) error {
	if m.db == nil {
		return nil
	}

	cutoffTime := time.Now().AddDate(0, 0, -days)

	result := m.db.Table(m.table).Where("accessed_at < ?", cutoffTime).Delete(&AccessLog{})
	if result.Error != nil {
		return result.Error
	}

	log.Printf("Cleaned up %d old access logs (older than %d days)", result.RowsAffected, days)
	return nil
}
