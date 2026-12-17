package plugin

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"syscall"
	"time"

	"gorm.io/gorm"
)

// PoolManager 按引擎配置缓存 SQL 连接池，拥有底层连接池的关闭责任。
// 同一引擎的创建、替换与关闭串行执行，不阻塞其他引擎的连接建立。
type PoolManager struct {
	mu       sync.RWMutex
	pools    map[uint]*ManagedPool
	pending  map[uint]chan struct{}
	versions map[uint]poolSnapshot
	closing  chan struct{}
}

type poolSnapshot struct {
	version   int64
	signature [sha256.Size]byte
}

// ManagedPool 托管的连接池。字段仅在 PoolManager 锁下访问。
type ManagedPool struct {
	DB         interface{} // *gorm.DB
	EngineID   uint
	LastAccess time.Time
	CreateTime time.Time
	signature  [sha256.Size]byte
	prewarmed  poolPrewarmPolicy
}

var globalPoolManager = &PoolManager{}

var ErrSharedSQLPoolNotPrewarmed = errors.New("shared SQL pool prewarm is not ready")

type poolOperation uint8

const (
	usePool poolOperation = iota
	prewarmPool
	requirePrewarmedPool
)

// acquire 串行化单个引擎的生命周期操作；CloseAll 期间不接纳新操作。
func (pm *PoolManager) acquire(ctx context.Context, id uint) (func(), error) {
	for {
		pm.mu.Lock()
		wait := pm.closing
		if wait == nil {
			wait = pm.pending[id]
		}
		if wait != nil {
			pm.mu.Unlock()
			select {
			case <-wait:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			continue
		}
		if pm.pending == nil {
			pm.pending = make(map[uint]chan struct{})
		}
		done := make(chan struct{})
		pm.pending[id] = done
		pm.mu.Unlock()
		return func() {
			pm.mu.Lock()
			delete(pm.pending, id)
			close(done)
			pm.mu.Unlock()
		}, nil
	}
}

// GetOrCreatePool 仅复用类型、完整连接配置和池参数都一致的连接池。
// ConnMaxLifetime 由 database/sql 管理，不用于连接池缓存淘汰。
func (pm *PoolManager) GetOrCreatePool(resource *Engine, config *PoolConfig) (interface{}, error) {
	return pm.getOrCreatePool(context.Background(), resource, config, usePool)
}

func (pm *PoolManager) getOrCreatePool(ctx context.Context, resource *Engine, config *PoolConfig, operation poolOperation) (interface{}, error) {
	if resource == nil {
		return nil, errors.New("engine cannot be nil")
	}
	if config == nil {
		config = DefaultPoolConfig()
	}
	settings := *config
	connection := resource.ConnectionInfo
	registered, _ := Get(resource.EngineType)
	configurable := SupportsSharedSQLPoolPolicy(registered)
	if configurable {
		var err error
		settings, err = sharedSQLPoolConfig(connection)
		if err != nil {
			return nil, err
		}
		connection = make(ConnectionInfo, len(resource.ConnectionInfo))
		for key, value := range resource.ConnectionInfo {
			connection[key] = value
		}
		delete(connection, poolValidation)
		for _, field := range sharedSQLPoolFields {
			delete(connection, field.key)
		}
	}
	if operation != usePool && (!configurable || settings.prewarm.count == 0) {
		return nil, nil
	}
	encoded, err := json.Marshal(struct {
		EngineType     string
		ConnectionInfo ConnectionInfo
		Config         PoolConfig
	}{resource.EngineType, connection, settings})
	if err != nil {
		return nil, errors.New("cannot encode connection pool configuration")
	}
	signature := sha256.Sum256(encoded)
	if operation == requirePrewarmedPool {
		pm.mu.RLock()
		defer pm.mu.RUnlock()
		pool := pm.pools[resource.ID]
		if pool == nil || pool.signature != signature || pool.prewarmed != settings.prewarm ||
			resource.Version < pm.versions[resource.ID].version {
			return nil, ErrSharedSQLPoolNotPrewarmed
		}
		return pool.DB, nil
	}
	release, err := pm.acquire(ctx, resource.ID)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	pm.mu.Lock()
	pool := pm.pools[resource.ID]
	latest := pm.versions[resource.ID]
	version := resource.Version
	if latest.version > 0 {
		reusesCurrent := version == 0 && pool != nil && pool.signature == signature
		if (version < latest.version && !reusesCurrent) ||
			(version == latest.version && signature != latest.signature) {
			pm.mu.Unlock()
			return nil, ErrStalePoolConfiguration
		}
	}
	if version > latest.version {
		if pm.versions == nil {
			pm.versions = make(map[uint]poolSnapshot)
		}
		pm.versions[resource.ID] = poolSnapshot{version: version, signature: signature}
	}
	if pool != nil && pool.signature == signature {
		pool.LastAccess = time.Now()
		needsWarm := operation == prewarmPool && pool.prewarmed != settings.prewarm
		pm.mu.Unlock()
		if needsWarm {
			native, err := pool.DB.(*gorm.DB).DB()
			if err != nil {
				return nil, err
			}
			if err := warmSQLConnections(ctx, native, settings.prewarm); err != nil {
				return nil, err
			}
			pm.mu.Lock()
			pool.prewarmed = settings.prewarm
			pm.mu.Unlock()
		}
		return pool.DB, nil
	}
	delete(pm.pools, resource.ID)
	pm.mu.Unlock()
	if pool != nil {
		if err := closeManagedPool(pool.DB); err != nil {
			// sql.DB 已关闭。旧驱动向断开的连接发送终止报文时可能收到 EPIPE。
			if !errors.Is(err, syscall.EPIPE) {
				return nil, fmt.Errorf("close replaced connection pool: %w", err)
			}
			slog.Warn("retired SQL pool disconnected during close", "engine_id", resource.ID)
		}
	}

	if operation == prewarmPool {
		settings.initialization = ctx
	}
	db, err := CreateConnectionPoolDirect(resource, &settings)
	if err != nil {
		if db != nil {
			err = errors.Join(err, closeManagedPool(db))
		}
		return nil, err
	}
	if db == nil || db.Config == nil {
		return nil, gorm.ErrInvalidDB
	}
	native, err := db.DB()
	if err != nil || native == nil {
		if err != nil {
			return nil, err
		}
		return nil, gorm.ErrInvalidDB
	}
	var warmed poolPrewarmPolicy
	if operation == prewarmPool {
		if err := warmSQLConnections(ctx, native, settings.prewarm); err != nil {
			return nil, errors.Join(err, native.Close())
		}
		warmed = settings.prewarm
	}
	now := time.Now()
	pm.mu.Lock()
	if pm.pools == nil {
		pm.pools = make(map[uint]*ManagedPool)
	}
	pm.pools[resource.ID] = &ManagedPool{
		DB:         db,
		EngineID:   resource.ID,
		LastAccess: now,
		CreateTime: now,
		signature:  signature,
		prewarmed:  warmed,
	}
	pm.mu.Unlock()
	return db, nil
}

func warmSQLConnections(ctx context.Context, db *sql.DB, policy poolPrewarmPolicy) (err error) {
	connections := make([]*sql.Conn, 0, policy.count)
	defer func() {
		for _, conn := range connections {
			err = errors.Join(err, conn.Close())
		}
	}()
	for range policy.count {
		conn, err := db.Conn(ctx)
		if err != nil {
			return err
		}
		connections = append(connections, conn)
		if policy.verifySQL {
			var result int
			if err := conn.QueryRowContext(ctx, "SELECT 1").Scan(&result); err != nil {
				return err
			}
			if result != 1 {
				return errors.New("SQL pool validation query returned an unexpected value")
			}
		} else if err := conn.PingContext(ctx); err != nil {
			return err
		}
	}
	return nil
}

func closeManagedPool(value interface{}) error {
	db, ok := value.(*gorm.DB)
	if !ok || db == nil || db.Config == nil {
		return gorm.ErrInvalidDB
	}
	native, err := db.DB()
	if err != nil {
		return err
	}
	if native == nil {
		return gorm.ErrInvalidDB
	}
	return native.Close()
}

// ClosePool 等待该引擎的创建或替换完成，移除缓存并关闭底层 sql.DB。
func (pm *PoolManager) ClosePool(engineID uint) error {
	return pm.closePool(engineID, false)
}

func (pm *PoolManager) closePool(engineID uint, prewarmedOnly bool) error {
	release, _ := pm.acquire(context.Background(), engineID)
	defer release()
	pm.mu.Lock()
	pool := pm.pools[engineID]
	if pool == nil || prewarmedOnly && pool.prewarmed.count == 0 {
		pm.mu.Unlock()
		return nil
	}
	delete(pm.pools, engineID)
	pm.mu.Unlock()
	return closeManagedPool(pool.DB)
}

// CloseAll 阻止新建池，等待已开始的生命周期操作，然后关闭全部底层池。
// 返回后新请求可以重新创建连接池。
func (pm *PoolManager) CloseAll() {
	pm.mu.Lock()
	if pm.closing != nil {
		done := pm.closing
		pm.mu.Unlock()
		<-done
		return
	}
	done := make(chan struct{})
	pm.closing = done
	pending := make([]chan struct{}, 0, len(pm.pending))
	for _, wait := range pm.pending {
		pending = append(pending, wait)
	}
	pm.mu.Unlock()
	for _, wait := range pending {
		<-wait
	}
	pm.mu.Lock()
	pools := pm.pools
	pm.pools = nil
	pm.mu.Unlock()
	for _, pool := range pools {
		_ = closeManagedPool(pool.DB)
	}
	pm.mu.Lock()
	pm.closing = nil
	close(done)
	pm.mu.Unlock()
}

// GetPoolStats 获取连接池统计信息（用于监控）
func (pm *PoolManager) GetPoolStats() map[uint]PoolStats {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	stats := make(map[uint]PoolStats)
	for id, pool := range pm.pools {
		stats[id] = PoolStats{
			EngineID:   pool.EngineID,
			CreateTime: pool.CreateTime,
			LastAccess: pool.LastAccess,
			Age:        time.Since(pool.CreateTime),
			IdleTime:   time.Since(pool.LastAccess),
		}
	}
	return stats
}

// PoolStats 连接池统计信息
type PoolStats struct {
	EngineID   uint
	CreateTime time.Time
	LastAccess time.Time
	Age        time.Duration // 连接池存在时长
	IdleTime   time.Duration // 空闲时长
}

// === 公开的API ===

// GetOrCreatePool 全局函数：获取或创建连接池
// 这是推荐的获取连接池的方式，会自动管理连接池的生命周期
func GetOrCreatePool(resource *Engine, config *PoolConfig) (interface{}, error) {
	if config == nil {
		config = DefaultPoolConfig()
	}
	return globalPoolManager.GetOrCreatePool(resource, config)
}

// PrewarmSharedSQLPool prepares the same pool the registered engine's business reads use.
func PrewarmSharedSQLPool(ctx context.Context, resource *Engine) error {
	_, err := globalPoolManager.getOrCreatePool(ctx, resource, nil, prewarmPool)
	return err
}

// RequirePrewarmedSharedSQLPool checks an enabled prewarm policy without opening a connection.
func RequirePrewarmedSharedSQLPool(resource *Engine) error {
	if _, configured := resource.ConnectionInfo[poolInitial]; !configured {
		return nil
	}
	_, err := globalPoolManager.getOrCreatePool(context.Background(), resource, nil, requirePrewarmedPool)
	return err
}

// ClosePrewarmedSharedSQLPool removes a pool that Manager previously prewarmed.
func ClosePrewarmedSharedSQLPool(engineID uint) error {
	return globalPoolManager.closePool(engineID, true)
}

// ClosePool 全局函数：关闭指定引擎的连接池
// 通常在引擎被删除或更新时调用
func ClosePool(engineID uint) error {
	return globalPoolManager.ClosePool(engineID)
}

// CloseAllPools 全局函数：关闭所有连接池
// 在应用关闭时调用，确保优雅关闭
func CloseAllPools() {
	globalPoolManager.CloseAll()
}

// GetPoolStats 全局函数：获取所有连接池的统计信息
func GetPoolStats() map[uint]PoolStats {
	return globalPoolManager.GetPoolStats()
}

// CreateConnectionPool 直接创建连接池，不加入缓存，由调用方负责关闭。
// 需要托管和复用时使用 GetOrCreatePool。
func CreateConnectionPool(resource *Engine, config *PoolConfig) (interface{}, error) {
	return CreateConnectionPoolDirect(resource, config)
}
