package engineaccess

import (
	"context"
	"log/slog"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/system/internal/iam"
)

type metaLineageTimingKey struct{}

type metaLineageAuthTiming struct {
	iam                    slog.Value
	wall, transactionBegin time.Duration
}

type metaLineageTiming struct {
	activeAuth                *metaLineageAuthTiming
	routeAuth, preMeta, final metaLineageAuthTiming
	facts, factsHTTP, ruleSQL time.Duration
	factsCalls, ruleQueries   int
}

// ObserveMetaLineageTiming is installed only on the synchronous lineage route.
func ObserveMetaLineageTiming(ctx context.Context) (context.Context, func() slog.Attr) {
	timing := &metaLineageTiming{}
	timing.activeAuth = &timing.routeAuth
	ctx = context.WithValue(ctx, metaLineageTimingKey{}, timing)
	ctx = iam.WithAuthContextStageTiming(ctx, func(value slog.Value) {
		timing.activeAuth.iam = value
	})
	ctx = client.WithMetaAuthorizationFactsTiming(ctx, func(value client.MetaAuthorizationFactsTiming) {
		timing.factsCalls++
		timing.factsHTTP += value.HTTP
	})
	return ctx, timing.logGroup
}

func lineageTiming(ctx context.Context) *metaLineageTiming {
	timing, _ := ctx.Value(metaLineageTimingKey{}).(*metaLineageTiming)
	return timing
}

func (timing *metaLineageTiming) logGroup() slog.Attr {
	fields := []slog.Attr{
		slog.Int64("meta_facts_ns", timing.facts.Nanoseconds()),
		slog.Int("meta_client_call_count", timing.factsCalls),
		slog.Int64("meta_client_http_ns", timing.factsHTTP.Nanoseconds()),
		slog.Int("rule_query_count", timing.ruleQueries),
		slog.Int64("rule_sql_ns", timing.ruleSQL.Nanoseconds()),
	}
	if timing.routeAuth.iam.Kind() == slog.KindGroup {
		fields = append(fields, slog.Group("route_auth", slog.Attr{Key: "iam_ns", Value: timing.routeAuth.iam}))
	}
	for _, phase := range []struct {
		name string
		auth metaLineageAuthTiming
	}{{"pre_meta_auth", timing.preMeta}, {"final_auth", timing.final}} {
		if phase.auth.wall == 0 {
			continue
		}
		details := []slog.Attr{
			slog.Int64("wall_ns", phase.auth.wall.Nanoseconds()),
			slog.Int64("outer_transaction_begin_ns", phase.auth.transactionBegin.Nanoseconds()),
		}
		if phase.auth.iam.Kind() == slog.KindGroup {
			details = append(details, slog.Attr{Key: "iam_ns", Value: phase.auth.iam})
		}
		fields = append(fields, slog.Attr{Key: phase.name, Value: slog.GroupValue(details...)})
	}
	return slog.Attr{Key: "meta_lineage", Value: slog.GroupValue(fields...)}
}
