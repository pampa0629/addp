package plugin

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"net"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"gorm.io/gorm"
)

type poolTestConnector struct{}
type poolTestDriver struct{}
type poolTestConn struct{}

func (poolTestConnector) Connect(context.Context) (driver.Conn, error) { return poolTestConn{}, nil }
func (poolTestConnector) Driver() driver.Driver                        { return poolTestDriver{} }
func (poolTestDriver) Open(string) (driver.Conn, error)                { return poolTestConn{}, nil }
func (poolTestConn) Prepare(string) (driver.Stmt, error)               { return nil, errors.New("unused") }
func (poolTestConn) Close() error                                      { return nil }
func (poolTestConn) Begin() (driver.Tx, error)                         { return nil, errors.New("unused") }

func poolTestDB() (*gorm.DB, *sql.DB) {
	native := sql.OpenDB(poolTestConnector{})
	return &gorm.DB{Config: &gorm.Config{ConnPool: native}}, native
}

type poolLifecyclePlugin struct {
	tabularCatalogTestPlugin
	create func(ConnectionInfo, *PoolConfig) (*gorm.DB, error)
}

func (*poolLifecyclePlugin) Type() string { return "pool_lifecycle_fixture" }
func (p *poolLifecyclePlugin) CreateConnectionPool(info ConnectionInfo, config *PoolConfig) (*gorm.DB, error) {
	return p.create(info, config)
}

func poolFixture(t *testing.T, create func(ConnectionInfo, *PoolConfig) (*gorm.DB, error)) (*PoolManager, *Engine) {
	t.Helper()
	p := &poolLifecyclePlugin{create: create}
	Register(p)
	pm := &PoolManager{pools: make(map[uint]*ManagedPool)}
	t.Cleanup(func() { pm.CloseAll(); Unregister(p.Type()) })
	return pm, &Engine{ID: 8401, EngineType: p.Type(), ConnectionInfo: ConnectionInfo{"host": "first", "password": "fixture-secret"}}
}

type configuredPoolTestPlugin struct{ poolLifecyclePlugin }

func (*configuredPoolTestPlugin) Type() string { return "configured_sql_pool_fixture" }
func (*configuredPoolTestPlugin) ConnectionSpec() ConnectionSpec {
	return WithSharedSQLPoolFields(NewConnectionSpec())
}

func TestSharedSQLPoolConfigValidatesNumbersAndPreservesZero(t *testing.T) {
	p := &configuredPoolTestPlugin{}
	Register(p)
	t.Cleanup(func() { Unregister(p.Type()) })
	for _, info := range []ConnectionInfo{
		{poolMaxOpen: 0}, {poolMaxOpen: 1001}, {poolMaxOpen: 4},
		{poolMaxIdle: -1}, {poolMaxIdle: 1.25},
		{poolIdleSeconds: "0"}, {poolIdleSeconds: nil},
		{poolLifeSeconds: 86401}, {poolLifeSeconds: json.Number("1.5")},
		{poolValidation: "SELECT * FROM t"}, {poolValidation: nil}, {poolInitial: -1}, {poolMaxIdle: 1, poolInitial: 2},
	} {
		if err := ValidateSharedSQLPoolSettings(p.Type(), info); err == nil {
			t.Errorf("accepted invalid settings: %v", info)
		}
	}
	if err := ValidateSharedSQLPoolSettings("missing_driver", ConnectionInfo{poolMaxIdle: 0}); err == nil {
		t.Error("unsupported driver accepted pool settings")
	}
	defaults, err := sharedSQLPoolConfig(nil)
	if err != nil || defaults != (PoolConfig{MaxOpenConns: 10, MaxIdleConns: 5, ConnMaxLifetime: time.Hour}) {
		t.Fatalf("unexpected defaults: %+v (%v)", defaults, err)
	}
	config, err := sharedSQLPoolConfig(ConnectionInfo{
		poolMaxOpen: json.Number("1"), poolMaxIdle: float64(0), poolIdleSeconds: int64(7), poolLifeSeconds: 0,
	})
	if err != nil || config != (PoolConfig{MaxOpenConns: 1, ConnMaxIdleTime: 7 * time.Second}) {
		t.Fatalf("explicit settings lost: %+v (%v)", config, err)
	}
}

func TestSharedSQLPoolPrewarmCreatesDistinctIdleConnections(t *testing.T) {
	var native *sql.DB
	p := &configuredPoolTestPlugin{poolLifecyclePlugin{create: func(_ ConnectionInfo, settings *PoolConfig) (*gorm.DB, error) {
		pool, db := poolTestDB()
		native = db
		db.SetMaxOpenConns(settings.MaxOpenConns)
		db.SetMaxIdleConns(settings.MaxIdleConns)
		return pool, nil
	}}}
	Register(p)
	pm := &PoolManager{}
	t.Cleanup(func() { pm.CloseAll(); Unregister(p.Type()) })
	ctx := t.Context()
	engine := &Engine{ID: 8403, EngineType: p.Type(), Version: 1,
		ConnectionInfo: ConnectionInfo{poolMaxIdle: 2, poolInitial: 2}}
	if _, err := pm.getOrCreatePool(ctx, engine, nil, requirePrewarmedPool); !errors.Is(err, ErrSharedSQLPoolNotPrewarmed) || native != nil {
		t.Fatalf("readiness check opened a cold pool or accepted it: %v", err)
	}
	pool, err := pm.getOrCreatePool(ctx, engine, nil, prewarmPool)
	if err != nil {
		t.Fatal(err)
	}
	if stats := native.Stats(); stats.OpenConnections != 2 || stats.Idle != 2 {
		t.Fatalf("prewarm did not retain two distinct connections: %+v", stats)
	}
	if got, err := pm.getOrCreatePool(ctx, engine, nil, requirePrewarmedPool); err != nil || got != pool {
		t.Fatalf("prewarmed pool is not ready: %v", err)
	}
	if got, err := pm.GetOrCreatePool(engine, nil); err != nil || got != pool {
		t.Fatalf("business lookup bypassed prewarmed pool: %v", err)
	}
	// This fixture's driver accepts Ping but cannot execute SQL. Changing only
	// the validation mode must invalidate Manager readiness without replacing the pool.
	revised := &Engine{ID: engine.ID, EngineType: engine.EngineType, Version: 2,
		ConnectionInfo: ConnectionInfo{poolMaxIdle: 2, poolInitial: 2, poolValidation: "select_1"}}
	if !OnlySharedSQLPoolSettingsChanged(engine.ConnectionInfo, revised.ConnectionInfo) {
		t.Fatal("validation change lost its pool-only identity")
	}
	if _, err := pm.getOrCreatePool(ctx, revised, nil, requirePrewarmedPool); !errors.Is(err, ErrSharedSQLPoolNotPrewarmed) {
		t.Fatalf("new validation reused previous readiness: %v", err)
	}
	if got, err := pm.GetOrCreatePool(revised, nil); err != nil || got != pool {
		t.Fatalf("mode change replaced ordinary consumer pool: %v", err)
	}
	if _, err := pm.getOrCreatePool(ctx, revised, nil, prewarmPool); err == nil {
		t.Fatal("SQL validation silently used Ping")
	}
	if _, err := pm.getOrCreatePool(ctx, revised, nil, requirePrewarmedPool); !errors.Is(err, ErrSharedSQLPoolNotPrewarmed) || native.Stats().InUse != 0 {
		t.Fatalf("failed validation leaked readiness or connections: %v", err)
	}
	changed := &Engine{ID: engine.ID, EngineType: engine.EngineType, Version: 3,
		ConnectionInfo: ConnectionInfo{poolMaxIdle: 2, poolInitial: 1}}
	if _, err := pm.getOrCreatePool(ctx, changed, nil, requirePrewarmedPool); !errors.Is(err, ErrSharedSQLPoolNotPrewarmed) {
		t.Fatalf("different prewarm count used previous readiness: %v", err)
	}
	if got, err := pm.GetOrCreatePool(changed, nil); err != nil || got != pool {
		t.Fatalf("ordinary consumer switched pools for a Manager-only setting: %v", err)
	}
	if _, err := pm.getOrCreatePool(ctx, engine, nil, prewarmPool); !errors.Is(err, ErrStalePoolConfiguration) {
		t.Fatalf("late prewarm bypassed the version fence: %v", err)
	}
	if err := pm.closePool(engine.ID, true); err != nil || native.Stats().OpenConnections != 0 {
		t.Fatalf("prewarmed pool was not retired: %v", err)
	}
}

func TestPoolManagerFencesStaleSharedSQLConfiguration(t *testing.T) {
	var settings []PoolConfig
	var native *sql.DB
	fixtureErr := errors.New("test creation failed")
	p := &configuredPoolTestPlugin{poolLifecyclePlugin{create: func(_ ConnectionInfo, config *PoolConfig) (*gorm.DB, error) {
		settings = append(settings, *config)
		if config.MaxOpenConns == 3 {
			return nil, fixtureErr
		}
		var db *gorm.DB
		db, native = poolTestDB()
		return db, nil
	}}}
	Register(p)
	t.Cleanup(func() { Unregister(p.Type()) })
	pm := &PoolManager{}
	t.Cleanup(pm.CloseAll)
	resource := func(version int64, open, idle int) *Engine {
		return &Engine{ID: 8402, EngineType: p.Type(), Version: version,
			ConnectionInfo: ConnectionInfo{poolMaxOpen: open, poolMaxIdle: idle}}
	}
	first, err := pm.GetOrCreatePool(resource(1, 10, 5), nil)
	if err != nil {
		t.Fatal(err)
	}
	// An omitted setting and an explicit default have the same effective policy.
	unchanged := &Engine{ID: 8402, EngineType: p.Type(), Version: 2}
	unchanged.ConnectionInfo = ConnectionInfo{}
	if same, err := pm.GetOrCreatePool(unchanged, nil); err != nil || same != first {
		t.Fatalf("version-only update replaced the pool: %v", err)
	}
	if same, err := pm.GetOrCreatePool(resource(0, 10, 5), nil); err != nil || same != first {
		t.Fatalf("matching unversioned call failed to reuse pool: %v", err)
	}
	if _, err := pm.GetOrCreatePool(resource(2, 6, 0), nil); !errors.Is(err, ErrStalePoolConfiguration) {
		t.Fatalf("different settings at the same version were accepted: %v", err)
	}
	if _, err := pm.GetOrCreatePool(resource(3, 3, 0), nil); !errors.Is(err, fixtureErr) {
		t.Fatalf("expected failed replacement: %v", err)
	}
	if err := native.Ping(); err == nil {
		t.Fatal("old pool remained open after failed replacement")
	}
	for _, version := range []int64{0, 1, 2} {
		if _, err := pm.GetOrCreatePool(resource(version, 10, 5), nil); !errors.Is(err, ErrStalePoolConfiguration) {
			t.Fatalf("stale version %d could resurrect the old pool: %v", version, err)
		}
	}
	if _, err := pm.GetOrCreatePool(resource(4, 10, 5), nil); err != nil {
		t.Fatalf("a newer version could not restore earlier settings: %v", err)
	}
	if err := pm.ClosePool(8402); err != nil {
		t.Fatal(err)
	}
	if _, err := pm.GetOrCreatePool(resource(2, 10, 5), nil); !errors.Is(err, ErrStalePoolConfiguration) {
		t.Fatalf("close removed the version fence: %v", err)
	}
	if len(settings) != 3 || settings[1].MaxOpenConns != 3 || settings[1].MaxIdleConns != 0 {
		t.Fatalf("unexpected pool creations: %+v", settings)
	}
}

func TestPoolManagerFencesVersionsWithoutConfigurablePolicy(t *testing.T) {
	fixtureErr := errors.New("replacement failed")
	var natives []*sql.DB
	pm, engine := poolFixture(t, func(info ConnectionInfo, config *PoolConfig) (*gorm.DB, error) {
		if *config != *DefaultPoolConfig() {
			t.Fatalf("unconfigured plugin pool settings changed: %+v", config)
		}
		if info["password"] == "broken" {
			return nil, fixtureErr
		}
		db, native := poolTestDB()
		natives = append(natives, native)
		return db, nil
	})
	resource := func(version int64, password string) *Engine {
		return &Engine{ID: engine.ID, EngineType: engine.EngineType, Version: version,
			ConnectionInfo: ConnectionInfo{"host": "same-instance", "password": password}}
	}
	first, err := pm.GetOrCreatePool(resource(1, "first"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if same, err := pm.GetOrCreatePool(resource(2, "first"), nil); err != nil || same != first {
		t.Fatalf("version-only update did not reuse pool: %v", err)
	}
	if same, err := pm.GetOrCreatePool(resource(0, "first"), nil); err != nil || same != first {
		t.Fatalf("matching unversioned read did not reuse current pool: %v", err)
	}
	for _, stale := range []*Engine{resource(1, "first"), resource(0, "other"), resource(2, "other")} {
		if _, err := pm.GetOrCreatePool(stale, nil); !errors.Is(err, ErrStalePoolConfiguration) {
			t.Fatalf("unconfigured plugin accepted stale or conflicting configuration: %v", err)
		}
	}
	if _, err := pm.GetOrCreatePool(resource(3, "broken"), nil); !errors.Is(err, fixtureErr) {
		t.Fatalf("replacement failure changed: %v", err)
	}
	if err := natives[0].Ping(); err == nil {
		t.Fatal("failed replacement retained old pool")
	}
	if _, err := pm.GetOrCreatePool(resource(2, "first"), nil); !errors.Is(err, ErrStalePoolConfiguration) {
		t.Fatalf("failed replacement allowed old configuration to return: %v", err)
	}
	if _, err := pm.GetOrCreatePool(resource(4, "restored"), nil); err != nil {
		t.Fatal(err)
	}
	if err := pm.ClosePool(engine.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pm.GetOrCreatePool(resource(2, "first"), nil); !errors.Is(err, ErrStalePoolConfiguration) {
		t.Fatalf("closing pool removed version protection: %v", err)
	}
	if len(natives) != 2 {
		t.Fatalf("unexpected pool creations: %d", len(natives))
	}
}

func TestPoolManagerCloseReleasesSQLDB(t *testing.T) {
	for _, all := range []bool{false, true} {
		t.Run(map[bool]string{false: "one", true: "all"}[all], func(t *testing.T) {
			db, native := poolTestDB()
			t.Cleanup(func() { native.Close() })
			pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) { return db, nil })
			if _, err := pm.GetOrCreatePool(engine, DefaultPoolConfig()); err != nil {
				t.Fatal(err)
			}
			if err := native.Ping(); err != nil {
				t.Fatal(err)
			}
			if all {
				pm.CloseAll()
			} else if err := pm.ClosePool(engine.ID); err != nil {
				t.Fatal(err)
			}
			if err := native.Ping(); err == nil {
				t.Fatal("closed cache still retains a live sql.DB")
			}
			if len(pm.GetPoolStats()) != 0 {
				t.Fatal("closed pool remains in statistics")
			}
		})
	}
}

func TestPoolManagerRebindsChangedConfiguration(t *testing.T) {
	for _, field := range []string{"host", "port", "username", "password", "tls", "engine_type", "max_open", "max_idle", "lifetime"} {
		t.Run(field, func(t *testing.T) {
			var natives []*sql.DB
			pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) {
				db, native := poolTestDB()
				natives = append(natives, native)
				t.Cleanup(func() { native.Close() })
				return db, nil
			})
			config := DefaultPoolConfig()
			first, err := pm.GetOrCreatePool(engine, config)
			if err != nil {
				t.Fatal(err)
			}
			if same, err := pm.GetOrCreatePool(engine, config); err != nil || same != first {
				t.Fatal("unchanged configuration not reused")
			}
			if field == "engine_type" {
				// A second registered type must never borrow the first type's pool.
				engine.EngineType = "tabular_catalog_test"
				Register(&tabularCatalogTestPlugin{})
				t.Cleanup(func() { Unregister("tabular_catalog_test") })
			} else if field == "max_open" {
				config.MaxOpenConns++
			} else if field == "max_idle" {
				config.MaxIdleConns++
			} else if field == "lifetime" {
				config.ConnMaxLifetime += time.Minute
			} else {
				engine.ConnectionInfo[field] = "changed"
			}
			second, err := pm.GetOrCreatePool(engine, config)
			if err != nil {
				t.Fatal(err)
			}
			if first == second {
				t.Fatal("changed connection configuration reused old pool")
			}
			if err := natives[0].Ping(); err == nil {
				t.Fatal("replaced sql.DB remains open")
			}
		})
	}
}

func TestPoolManagerLifetimeDoesNotExpirePoolCache(t *testing.T) {
	db, native := poolTestDB()
	t.Cleanup(func() { native.Close() })
	var calls int
	pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) { calls++; return db, nil })
	config := DefaultPoolConfig()
	config.ConnMaxLifetime = 0
	if _, err := pm.GetOrCreatePool(engine, config); err != nil {
		t.Fatal(err)
	}
	if _, err := pm.GetOrCreatePool(engine, config); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("physical connection lifetime was used as pool cache expiry")
	}
}

func TestPoolManagerConcurrentCreationAndStats(t *testing.T) {
	var calls atomic.Int32
	started, release, duplicate := make(chan struct{}), make(chan struct{}), make(chan struct{}, 64)
	pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		} else {
			duplicate <- struct{}{}
		}
		db, native := poolTestDB()
		t.Cleanup(func() { native.Close() })
		return db, nil
	})
	var wg sync.WaitGroup
	results := make(chan interface{}, 64)
	failures := make(chan error, 64)
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			db, err := pm.GetOrCreatePool(engine, DefaultPoolConfig())
			if err != nil {
				failures <- err
			}
			results <- db
			for j := 0; j < 20; j++ {
				if _, err := pm.GetOrCreatePool(engine, DefaultPoolConfig()); err != nil {
					t.Error(err)
				}
				pm.GetPoolStats()
			}
		}()
	}
	<-started
	select {
	case <-duplicate:
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	close(results)
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	var first interface{}
	for result := range results {
		if first == nil {
			first = result
		}
		if result != first {
			t.Error("same engine received different pools")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("created %d pools for one engine", calls.Load())
	}
}

func TestPoolManagerCreationFailureCanRetry(t *testing.T) {
	var calls int
	pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("fixture creation failed")
		}
		db, native := poolTestDB()
		t.Cleanup(func() { native.Close() })
		return db, nil
	})
	if _, err := pm.GetOrCreatePool(engine, DefaultPoolConfig()); err == nil {
		t.Fatal("creation failure hidden")
	}
	if len(pm.GetPoolStats()) != 0 {
		t.Fatal("failed creation was cached")
	}
	if _, err := pm.GetOrCreatePool(engine, DefaultPoolConfig()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal("failed creation was not retried")
	}
}

func TestPoolManagerReplacementFailureNeverFallsBack(t *testing.T) {
	var firstNative *sql.DB
	var calls int
	pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) {
		calls++
		if calls == 2 {
			return nil, errors.New("replacement failed")
		}
		db, native := poolTestDB()
		if calls == 1 {
			firstNative = native
		}
		t.Cleanup(func() { native.Close() })
		return db, nil
	})
	if _, err := pm.GetOrCreatePool(engine, nil); err != nil {
		t.Fatal(err)
	}
	engine.ConnectionInfo["password"] = "rotated"
	if db, err := pm.GetOrCreatePool(engine, nil); err == nil || db != nil {
		t.Fatal("failed replacement returned a pool")
	}
	if firstNative.Ping() == nil {
		t.Fatal("old credentials retain a live pool")
	}
	if len(pm.GetPoolStats()) != 0 {
		t.Fatal("failed replacement left a stale cache")
	}
	if _, err := pm.GetOrCreatePool(engine, nil); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatal("replacement could not retry")
	}
}

func TestPoolManagerPartialCreationIsClosed(t *testing.T) {
	db, native := poolTestDB()
	t.Cleanup(func() { native.Close() })
	failure := errors.New("partial initialization failed")
	pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) { return db, failure })
	if _, err := pm.GetOrCreatePool(engine, nil); !errors.Is(err, failure) {
		t.Fatalf("got %v", err)
	}
	if native.Ping() == nil {
		t.Fatal("partial pool leaked")
	}
	if len(pm.GetPoolStats()) != 0 {
		t.Fatal("partial creation cached")
	}
}

func TestPoolManagerIndependentEngineCreation(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	pm, engine := poolFixture(t, func(info ConnectionInfo, _ *PoolConfig) (*gorm.DB, error) {
		if info["host"] == "first" {
			close(started)
			<-release
		}
		db, native := poolTestDB()
		t.Cleanup(func() { native.Close() })
		return db, nil
	})
	firstDone := make(chan error, 1)
	go func() { _, err := pm.GetOrCreatePool(engine, nil); firstDone <- err }()
	<-started
	other := &Engine{ID: engine.ID + 1, EngineType: engine.EngineType, ConnectionInfo: ConnectionInfo{"host": "second"}}
	otherDone := make(chan error, 1)
	go func() { _, err := pm.GetOrCreatePool(other, nil); otherDone <- err }()
	select {
	case err := <-otherDone:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(3 * time.Second):
		once.Do(func() { close(release) })
		<-firstDone
		t.Fatal("unrelated engine blocked behind connection creation")
	}
	once.Do(func() { close(release) })
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
}

func TestPoolManagerCloseDuringCreation(t *testing.T) {
	for _, all := range []bool{false, true} {
		t.Run(map[bool]string{false: "one", true: "all"}[all], func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			t.Cleanup(func() { once.Do(func() { close(release) }) })
			var natives []*sql.DB
			pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) {
				if len(natives) == 0 {
					close(started)
					<-release
				}
				db, native := poolTestDB()
				natives = append(natives, native)
				t.Cleanup(func() { native.Close() })
				return db, nil
			})
			created := make(chan error, 1)
			go func() { _, err := pm.GetOrCreatePool(engine, nil); created <- err }()
			<-started
			closed := make(chan error, 1)
			go func() {
				if all {
					pm.CloseAll()
					closed <- nil
				} else {
					closed <- pm.ClosePool(engine.ID)
				}
			}()
			if all {
				// Wait until CloseAll is accepting no new lifecycle operations.
				deadline := time.NewTimer(3 * time.Second)
				defer deadline.Stop()
				for {
					pm.mu.RLock()
					closing := pm.closing
					pm.mu.RUnlock()
					if closing != nil {
						break
					}
					select {
					case <-deadline.C:
						once.Do(func() { close(release) })
						<-created
						<-closed
						t.Fatal("CloseAll did not start")
					default:
						runtime.Gosched()
					}
				}
			}
			select {
			case <-closed:
				t.Fatal("close returned before creation finished")
			default:
			}
			once.Do(func() { close(release) })
			if err := <-created; err != nil {
				t.Fatal(err)
			}
			if err := <-closed; err != nil {
				t.Fatal(err)
			}
			if len(pm.GetPoolStats()) != 0 || natives[0].Ping() == nil {
				t.Fatal("creation republished a live pool after close")
			}
			if _, err := pm.GetOrCreatePool(engine, nil); err != nil {
				t.Fatal(err)
			}
			if len(natives) != 2 {
				t.Fatal("closed manager cannot create again")
			}
		})
	}
}

func TestPoolManagerInputValidationAndIdentity(t *testing.T) {
	var calls int
	pm, engine := poolFixture(t, func(_ ConnectionInfo, config *PoolConfig) (*gorm.DB, error) {
		calls++
		if *config != *DefaultPoolConfig() {
			t.Error("nil config did not use defaults")
		}
		db, native := poolTestDB()
		t.Cleanup(func() { native.Close() })
		return db, nil
	})
	if _, err := pm.GetOrCreatePool(nil, nil); err == nil {
		t.Fatal("nil engine accepted")
	}
	first, err := pm.GetOrCreatePool(engine, nil)
	if err != nil {
		t.Fatal(err)
	}
	engine.ConnectionInfo = ConnectionInfo{"password": "fixture-secret", "host": "first"}
	same, err := pm.GetOrCreatePool(engine, DefaultPoolConfig())
	if err != nil || same != first || calls != 1 {
		t.Fatal("map insertion order changed identity")
	}
	engine.ConnectionInfo["bad"] = func() {}
	if _, err := pm.GetOrCreatePool(engine, nil); err == nil || strings.Contains(err.Error(), "fixture-secret") {
		t.Fatal("invalid configuration accepted or sensitive configuration exposed")
	}
}

func TestPoolManagerInvalidPoolIsNotCached(t *testing.T) {
	for _, db := range []*gorm.DB{nil, {}, {Config: &gorm.Config{}}} {
		pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) { return db, nil })
		if _, err := pm.GetOrCreatePool(engine, nil); err == nil {
			t.Fatal("invalid pool accepted")
		}
		if len(pm.GetPoolStats()) != 0 {
			t.Fatal("invalid pool cached")
		}
	}
}

type poolCloseErrorConnector struct {
	poolTestConnector
	failure error
}
type poolCloseErrorConn struct {
	poolTestConn
	failure error
}

func (c poolCloseErrorConnector) Connect(context.Context) (driver.Conn, error) {
	return poolCloseErrorConn{failure: c.failure}, nil
}
func (c poolCloseErrorConn) Close() error { return c.failure }

func TestPoolManagerCloseErrorStillDetachesPool(t *testing.T) {
	failure := errors.New("fixture close error")
	native := sql.OpenDB(poolCloseErrorConnector{failure: failure})
	t.Cleanup(func() { native.Close() })
	db := &gorm.DB{Config: &gorm.Config{ConnPool: native}}
	pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) { return db, nil })
	if _, err := pm.GetOrCreatePool(engine, nil); err != nil {
		t.Fatal(err)
	}
	if err := native.Ping(); err != nil {
		t.Fatal(err)
	}
	if err := pm.ClosePool(engine.ID); !errors.Is(err, failure) {
		t.Fatalf("close error lost: %v", err)
	}
	if len(pm.GetPoolStats()) != 0 || native.Ping() == nil {
		t.Fatal("close error retained old pool")
	}
}

func TestPoolManagerCloseAllClosesEveryPoolDespiteError(t *testing.T) {
	failure := errors.New("fixture close error")
	var natives []*sql.DB
	pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) {
		native := sql.OpenDB(poolCloseErrorConnector{failure: failure})
		t.Cleanup(func() { native.Close() })
		natives = append(natives, native)
		if err := native.Ping(); err != nil {
			t.Fatal(err)
		}
		return &gorm.DB{Config: &gorm.Config{ConnPool: native}}, nil
	})
	if _, err := pm.GetOrCreatePool(engine, nil); err != nil {
		t.Fatal(err)
	}
	other := *engine
	other.ID++
	if _, err := pm.GetOrCreatePool(&other, nil); err != nil {
		t.Fatal(err)
	}
	pm.CloseAll()
	if len(pm.GetPoolStats()) != 0 {
		t.Fatal("close error stopped cache removal")
	}
	for _, native := range natives {
		if native.Ping() == nil {
			t.Fatal("close error prevented another pool closing")
		}
	}
}

func TestPoolManagerOldAccessTimeDoesNotExpirePool(t *testing.T) {
	db, native := poolTestDB()
	t.Cleanup(func() { native.Close() })
	var calls int
	pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) { calls++; return db, nil })
	if _, err := pm.GetOrCreatePool(engine, nil); err != nil {
		t.Fatal(err)
	}
	pm.mu.Lock()
	pm.pools[engine.ID].LastAccess = time.Now().Add(-2 * time.Hour)
	pm.mu.Unlock()
	if _, err := pm.GetOrCreatePool(engine, nil); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("idle pool incorrectly expired on physical lifetime")
	}
	if pm.GetPoolStats()[engine.ID].IdleTime >= time.Hour {
		t.Fatal("access time was not refreshed")
	}
}

type poolBlockingCloseConnector struct {
	poolTestConnector
	started chan struct{}
	release chan struct{}
}
type poolBlockingCloseConn struct {
	poolTestConn
	started chan struct{}
	release chan struct{}
}

func (c poolBlockingCloseConnector) Connect(context.Context) (driver.Conn, error) {
	return poolBlockingCloseConn{started: c.started, release: c.release}, nil
}
func (c poolBlockingCloseConn) Close() error { close(c.started); <-c.release; return nil }

func TestPoolManagerCloseAllBlocksNewCreationUntilSQLClose(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var calls atomic.Int32
	recreated := make(chan struct{})
	pm, engine := poolFixture(t, func(ConnectionInfo, *PoolConfig) (*gorm.DB, error) {
		var native *sql.DB
		if calls.Add(1) == 1 {
			native = sql.OpenDB(poolBlockingCloseConnector{started: started, release: release})
		} else {
			native = sql.OpenDB(poolTestConnector{})
			close(recreated)
		}
		t.Cleanup(func() { once.Do(func() { close(release) }); native.Close() })
		if err := native.Ping(); err != nil {
			t.Error(err)
		}
		return &gorm.DB{Config: &gorm.Config{ConnPool: native}}, nil
	})
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	if _, err := pm.GetOrCreatePool(engine, nil); err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() { pm.CloseAll(); close(closed) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("CloseAll never closed the underlying SQL pool")
	}
	result := make(chan error, 1)
	go func() { _, err := pm.GetOrCreatePool(engine, nil); result <- err }()
	select {
	case <-recreated:
		once.Do(func() { close(release) })
		<-closed
		<-result
		t.Fatal("new pool created before old pools finished closing")
	case <-time.After(100 * time.Millisecond):
	}
	once.Do(func() { close(release) })
	<-closed
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || len(pm.GetPoolStats()) != 1 {
		t.Fatal("waiting request did not resume after close")
	}
}

type retiredConnector struct {
	poolTestConnector
	err error
}

func (c retiredConnector) Connect(context.Context) (driver.Conn, error) {
	return retiredConn{err: c.err}, nil
}

type retiredConn struct {
	poolTestConn
	err error
}

func (c retiredConn) Close() error { return c.err }

func TestPoolManagerRotatesAfterDisconnectedIdleConnection(t *testing.T) {
	for _, tc := range []struct {
		name     string
		closeErr error
		proceed  bool
	}{
		{"broken pipe", &net.OpError{Op: "write", Net: "tcp", Err: syscall.EPIPE}, true},
		{"unexpected error", errors.New("driver cleanup failed"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var old *sql.DB
			created := 0
			pm, engine := poolFixture(t, func(info ConnectionInfo, _ *PoolConfig) (*gorm.DB, error) {
				created++
				if created == 1 {
					old = sql.OpenDB(retiredConnector{err: tc.closeErr})
					return &gorm.DB{Config: &gorm.Config{ConnPool: old}}, old.Ping()
				}
				if info["password"] != "rotated" {
					t.Fatal("attempted to reuse previous credentials")
				}
				db, native := poolTestDB()
				return db, native.Ping()
			})
			engine.Version = 1
			first, err := pm.GetOrCreatePool(engine, nil)
			if err != nil || old.Stats().Idle != 1 {
				t.Fatalf("expected one idle connection: %v", err)
			}
			next := *engine
			next.Version++
			next.ConnectionInfo = ConnectionInfo{"host": "first", "password": "rotated"}
			second, err := pm.GetOrCreatePool(&next, nil)
			if old.Stats().OpenConnections != 0 || old.Ping() == nil {
				t.Fatal("previous pool remains open")
			}
			if !tc.proceed {
				if !errors.Is(err, tc.closeErr) || created != 1 || second != nil {
					t.Fatalf("lost unexpected close error: %v", err)
				}
				return
			}
			if err != nil || second == nil || second == first {
				t.Fatalf("first request with rotated credentials failed: %v", err)
			}
			if same, err := pm.GetOrCreatePool(&next, nil); err != nil || same != second || created != 2 {
				t.Fatalf("new pool not reused: %v", err)
			}
			if _, err := pm.GetOrCreatePool(engine, nil); !errors.Is(err, ErrStalePoolConfiguration) {
				t.Fatalf("stale configuration accepted: %v", err)
			}
		})
	}
}
