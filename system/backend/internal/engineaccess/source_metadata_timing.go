package engineaccess

import (
	"context"
	"log/slog"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/system/internal/iam"
)

type metadataCheckTimingKey struct{}

type metadataAuthTiming struct {
	iam                    slog.Value
	wall, transactionBegin time.Duration
}

type metadataCheckTiming struct {
	group                                 string
	binding, actionCheck, observation     time.Duration
	activeAuth                            *metadataAuthTiming
	routeAuth, preMeta, final             metadataAuthTiming
	facts, factsHTTP, ruleSQL             time.Duration
	factsCalls, ruleQueries               int
	nodeCalls                             int
	nodes, initialSnapshot, finalSnapshot time.Duration
}

// Only synchronous metadata checks may use the request-local phase pointer.
func ObserveMetaLineageTiming(ctx context.Context) (context.Context, func() slog.Attr) {
	return observeMetadataTiming(ctx, "meta_lineage")
}

func ObserveManagerObjectPreviewTiming(ctx context.Context) (context.Context, func() slog.Attr) {
	return observeMetadataTiming(ctx, "manager_object_preview")
}

func ObserveMetaQueryTiming(ctx context.Context) (context.Context, func() slog.Attr) {
	return observeMetadataTiming(ctx, "meta_query")
}

func ObserveManagerNavigationTiming(ctx context.Context) (context.Context, func() slog.Attr) {
	return observeMetadataTiming(ctx, "manager_navigation")
}

func observeMetadataTiming(ctx context.Context, group string) (context.Context, func() slog.Attr) {
	timing := &metadataCheckTiming{group: group}
	timing.activeAuth = &timing.routeAuth
	ctx = context.WithValue(ctx, metadataCheckTimingKey{}, timing)
	ctx = iam.WithAuthContextStageTiming(ctx, func(value slog.Value) {
		timing.activeAuth.iam = value
	})
	ctx = client.WithMetaAuthorizationFactsTiming(ctx, func(value client.MetaAuthorizationFactsTiming) {
		timing.factsCalls++
		timing.factsHTTP += value.HTTP
	})
	return ctx, timing.logGroup
}

func metadataTiming(ctx context.Context) *metadataCheckTiming {
	timing, _ := ctx.Value(metadataCheckTimingKey{}).(*metadataCheckTiming)
	return timing
}

func (timing *metadataCheckTiming) logGroup() slog.Attr {
	fields := []slog.Attr{
		slog.Int64("meta_facts_ns", timing.facts.Nanoseconds()),
		slog.Int("meta_client_call_count", timing.factsCalls),
		slog.Int64("meta_client_http_ns", timing.factsHTTP.Nanoseconds()),
		slog.Int("rule_query_count", timing.ruleQueries),
		slog.Int64("rule_sql_ns", timing.ruleSQL.Nanoseconds()),
	}
	if timing.initialSnapshot > 0 {
		fields = append(fields, slog.Int64("initial_snapshot_ns", timing.initialSnapshot.Nanoseconds()), slog.Int("node_resolve_count", timing.nodeCalls), slog.Int64("node_resolve_ns", timing.nodes.Nanoseconds()))
	}
	if timing.finalSnapshot > 0 {
		fields = append(fields, slog.Int64("final_snapshot_ns", timing.finalSnapshot.Nanoseconds()))
	}
	if timing.actionCheck > 0 {
		fields = append(fields, slog.Int64("engine_action_ns", timing.actionCheck.Nanoseconds()))
	}
	if timing.binding > 0 {
		fields = append(fields, slog.Int64("metadata_binding_ns", timing.binding.Nanoseconds()))
	}
	if timing.observation > 0 {
		fields = append(fields, slog.Int64("rule_observation_ns", timing.observation.Nanoseconds()))
	}
	if timing.routeAuth.iam.Kind() == slog.KindGroup {
		fields = append(fields, slog.Group("route_auth", slog.Attr{Key: "iam_ns", Value: timing.routeAuth.iam}))
	}
	for _, phase := range []struct {
		name string
		auth metadataAuthTiming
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
	return slog.Attr{Key: timing.group, Value: slog.GroupValue(fields...)}
}
