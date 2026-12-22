package resourcequery

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"
)

type MetricsCollectionHealth struct {
	Discovered     int   `json:"discovered"`
	Online         *int  `json:"online"`
	Failed         *int  `json:"failed"`
	DiscoveryError *bool `json:"discovery_error"`
	TSDBBytes      int64 `json:"tsdb_bytes"`
	RetentionBytes int64 `json:"retention_bytes"`
}

// CollectionPulse is internal to the periodic evaluator. Use refresh counters,
// not the five-minute overview flag: one failed refresh is not a sustained fault.
type CollectionPulse struct {
	SampledAt                            time.Time
	Refreshes, Failures                  int64
	Discovered, Online, Failed, TimedOut int
}

func (c *Client) collectionSignals(ctx context.Context, at time.Time, budget Budget, pulse bool) (map[string]float64, error) {
	if c == nil {
		return nil, ErrUnavailable
	}
	self := `up{job="prometheus"}`
	stamp := `max(timestamp(` + self + `))`
	selfGuard := ` and (count(` + self + `)==1) and (max(` + self + `)==1) and (` + stamp + `>=time()-16)`
	selfMetric := func(metric string) string {
		guard := `(max(` + metric + `)` + snapshotFieldGuard(metric, self)
		return guard + ")"
	}
	external := `up{job="addp_nodes"}`
	current := ` and (timestamp(` + external + `)>=time()-16)`
	failures := `prometheus_sd_http_failures_total{job="prometheus"}`
	type signal struct{ key, expression string }
	fields := []signal{
		{"discovered", selfMetric(`prometheus_sd_discovered_targets{job="prometheus",config="addp_nodes",name="scrape"}`)},
		{"online", `(count((` + external + `==1)` + current + `) or vector(0))`},
		{"failed", `(count((` + external + `==0)` + current + `) or vector(0))`},
	}
	if pulse {
		duration := `scrape_duration_seconds{job="addp_nodes"}`
		fields = append(fields, []signal{
			{"sampled_at", stamp},
			{"refreshes", selfMetric(`prometheus_sd_refresh_duration_seconds_count{job="prometheus",config="addp_nodes",mechanism="http"}`)},
			{"failures", selfMetric(`prometheus_sd_refresh_failures_total{job="prometheus",config="addp_nodes",mechanism="http"}`)},
			// Five seconds is the fixed scrape budget for addp_nodes.
			{"timeout", `(count((` + external + `==0)` + current + ` and (` + duration + `>=5) and (timestamp(` + duration + `)==timestamp(` + external + `))) or vector(0))`},
		}...)
	} else {
		fields = append(fields, []signal{
			{"discovery_error", `((max(increase(` + failures + `[5m])) > bool 0)` + snapshotFieldGuard(failures, self) + `)`},
			{"tsdb_bytes", selfMetric(`prometheus_tsdb_storage_blocks_bytes{job="prometheus"}`) +
				`+` + selfMetric(`prometheus_tsdb_head_chunks_storage_size_bytes{job="prometheus"}`) +
				`+` + selfMetric(`prometheus_tsdb_wal_storage_size_bytes{job="prometheus"}`)},
			{"retention_bytes", selfMetric(`prometheus_tsdb_retention_limit_bytes{job="prometheus"}`)},
		}...)
	}
	if budget.MaxMetrics < len(fields) || budget.MaxSeries < len(fields) || budget.MaxTotalPoints < len(fields) {
		return nil, ErrBudget
	}
	parts, allowed := make([]string, 0, len(fields)), make(map[string]bool, len(fields))
	for _, s := range fields {
		parts = append(parts, `label_replace(((`+s.expression+`)`+selfGuard+`),"signal",`+strconv.Quote(s.key)+`,"","")`)
		allowed[s.key] = true
	}
	endpoint, args := planExpressionQuery(Plan{End: at}, strings.Join(parts, " or "), budget)
	data, err := c.readForm(ctx, endpoint, args)
	if err != nil {
		return nil, err
	}
	return normalizeSignals(data, at, allowed)
}

func (c *Client) CollectionPulse(ctx context.Context, at time.Time, budget Budget) (CollectionPulse, error) {
	values, err := c.collectionSignals(ctx, at, budget, true)
	if err != nil {
		return CollectionPulse{}, err
	}
	return parseCollectionPulse(values, at)
}

func parseCollectionPulse(values map[string]float64, at time.Time) (CollectionPulse, error) {
	for _, key := range []string{"discovered", "online", "failed", "refreshes", "failures", "timeout"} {
		v, ok := values[key]
		if !ok || v >= 1<<53 || v != math.Trunc(v) {
			return CollectionPulse{}, ErrUnavailable
		}
	}
	stamp := values["sampled_at"]
	if stamp < float64(at.Unix()-16) || stamp > float64(at.Unix()) || values["online"]+values["failed"] > values["discovered"] || values["timeout"] > values["failed"] || values["failures"] > values["refreshes"] {
		return CollectionPulse{}, ErrUnavailable
	}
	return CollectionPulse{SampledAt: time.UnixMilli(int64(math.Round(stamp * 1000))).UTC(), Refreshes: int64(values["refreshes"]), Failures: int64(values["failures"]), Discovered: int(values["discovered"]), Online: int(values["online"]), Failed: int(values["failed"]), TimedOut: int(values["timeout"])}, nil
}

func (c *Client) CollectionHealth(ctx context.Context, at time.Time, budget Budget) (MetricsCollectionHealth, error) {
	var health MetricsCollectionHealth
	values, err := c.collectionSignals(ctx, at, budget, false)
	if err != nil {
		return health, err
	}
	for _, key := range []string{"discovered", "online", "failed", "tsdb_bytes", "retention_bytes"} {
		v, ok := values[key]
		if !ok || v >= 1<<53 || v != math.Trunc(v) {
			return health, ErrUnavailable
		}
	}
	health.Discovered = int(values["discovered"])
	online, failed := int(values["online"]), int(values["failed"])
	if online+failed <= health.Discovered {
		health.Online, health.Failed = &online, &failed
	}
	if failure, ok := values["discovery_error"]; ok {
		if failure != 0 && failure != 1 {
			return health, ErrUnavailable
		}
		flag := failure == 1
		health.DiscoveryError = &flag
	}
	health.TSDBBytes, health.RetentionBytes = int64(values["tsdb_bytes"]), int64(values["retention_bytes"])
	return health, nil
}
