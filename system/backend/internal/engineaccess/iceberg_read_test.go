package engineaccess

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/query/plan"
	"github.com/google/uuid"
)

func TestIcebergReadRequiresExactFieldsAndProtection(t *testing.T) {
	path := plugin.EngineCatalogRootPath(plugin.IcebergCatalogModel(), 8)
	path.Segments = append(path.Segments, plugin.EngineCatalogSegment{Term: "namespace", Kind: "namespace", Name: "a.b"}, plugin.EngineCatalogSegment{Term: "table", Kind: "table", Name: "events"})
	facts := icebergGrantFacts(t, path)
	service := NewService(nil, nil).WithAuthorizationFactsReader(bindingFactsReaderFunc(func(_ context.Context, tenant uint, fp string) (*authorizationfacts.AuthorizationFacts, error) {
		if tenant != 7 || fp != facts.ItemFingerprint {
			t.Fatal("unrelated Meta lookup")
		}
		return &facts, nil
	}))
	req := client.IcebergReadIntent{Target: path, TableUUID: facts.TableUUID, FieldSelection: icebergGrantFields(facts.TableUUID), Protection: client.IcebergProtection{State: client.IcebergUnmanaged, ItemFingerprint: facts.ItemFingerprint}}
	check := func(intent client.IcebergReadIntent, want error, targets ...plugin.EngineCatalogPath) {
		t.Helper()
		bindings, err := service.icebergReadBindings(t.Context(), 7, targets, intent)
		if !errors.Is(err, want) || (want == nil && (len(bindings) != 1 || bindings[0].BoundaryHash != *facts.BoundaryHash)) || (want != nil && len(bindings) != 0) {
			t.Fatalf("got %v (%d bindings), want %v", err, len(bindings), want)
		}
	}
	check(req, nil, path)
	t.Run("Decimal source and protection must agree", func(t *testing.T) {
		original := facts.IcebergFieldDigest
		defer func() { facts.IcebergFieldDigest = original }()
		decimal := req
		decimal.FieldSelection = slices.Clone(req.FieldSelection)
		f := &decimal.FieldSelection[0]
		f.Type, f.Decimal = datatype.FieldTypeDecimal, datatype.IcebergDecimal{Precision: 19}
		facts.IcebergFieldDigest = datatype.IcebergFieldDigest(facts.TableUUID, decimal.FieldSelection)
		hash, err := dataprotection.TableSchemaSnapshotHash([]datatype.FieldInfo{f.SourceInfo(), decimal.FieldSelection[1].SourceInfo()})
		if err != nil {
			t.Fatal(err)
		}
		decimal.Protection.State, decimal.Protection.SourceSnapshotHash = dataprotection.ProjectionStateActive, hash
		check(decimal, nil, path)
		before := facts.IcebergFieldDigest
		for _, d := range []datatype.IcebergDecimal{{Precision: 20}, {Precision: 19, Scale: 1}} {
			f.Decimal = d
			check(decimal, ErrAuthorizationBoundaryChanged, path)
			facts.IcebergFieldDigest = datatype.IcebergFieldDigest(facts.TableUUID, decimal.FieldSelection)
			check(decimal, commonapi.ErrForbidden, path)
			facts.IcebergFieldDigest = before
		}
	})
	direct := req
	direct.Develop = &client.DevelopQueryReadRequest{}
	direct.ExplicitProjection = true
	direct.SourceFields = req.FieldSelection
	direct.FieldSelection = slices.Clone(req.FieldSelection[1:])
	direct.FieldSelection[0].Alias = "site"
	check(direct, nil, path)
	filter := client.IcebergFilterGroup{Field: req.FieldSelection[0], Terms: []client.IcebergTerm{{Op: "eq", Value: &plan.Literal{Type: datatype.FieldTypeString, Text: "fixture"}}}}
	filtered := direct
	filtered.Filter = &client.IcebergFilter{Groups: []client.IcebergFilterGroup{filter}}
	check(filtered, nil, path)
	second := client.IcebergFilterGroup{Field: req.FieldSelection[1], Terms: []client.IcebergTerm{{Op: "not_null"}}}
	filtered.Filter.Groups = append(filtered.Filter.Groups, second)
	check(filtered, nil, path)
	// Put the hidden field last. Every invalid variant must fail even though
	// the first group, the projected field and the full Meta digest match.
	filtered.Filter.Groups = []client.IcebergFilterGroup{second, filter}
	check(filtered, nil, path)
	for _, groups := range [][]client.IcebergFilterGroup{nil, {}, {second, second}, {second, {}}} {
		bad := filtered
		bad.Filter = &client.IcebergFilter{Groups: groups}
		check(bad, ErrAuthorizationBoundaryChanged, path)
	}
	t.Run("aggregate dependencies", func(t *testing.T) {
		a := filtered
		a.ExplicitProjection = false
		a.FieldSelection = nil
		a.Filter = nil
		a.Aggregate = &client.IcebergAggregate{Measures: []client.IcebergMeasure{{Op: "count_rows", Alias: "n"}}}
		check(a, nil, path)
		for _, state := range []string{"", "pending", dataprotection.ProjectionStateActive} {
			protected := a
			protected.Protection.State = state
			check(protected, ErrAuthorizationBoundaryChanged, path)
		}
		expired := a
		past := time.Now().Add(-time.Minute)
		expired.Protection.ExpiresAt = &past
		check(expired, commonapi.ErrForbidden, path)
		missing := a
		missing.SourceFields = nil
		check(missing, ErrAuthorizationBoundaryChanged, path)
		a.Filter = filtered.Filter
		arg := second.Field
		a.Aggregate.Measures = append(a.Aggregate.Measures, client.IcebergMeasure{Op: "min", Field: &arg, Alias: "lo"}, client.IcebergMeasure{Op: "max", Field: &arg, Alias: "hi"})
		check(a, nil, path)
		for _, numeric := range []bool{false, true} {
			if numeric {
				a.Aggregate.Measures = append(a.Aggregate.Measures, client.IcebergMeasure{Op: "sum", Field: &arg, Alias: "s"}, client.IcebergMeasure{Op: "avg", Field: &arg, Alias: "m"})
				for _, rule := range []string{"", "unknown"} {
					a.Aggregate.IntegerStats = rule
					check(a, ErrAuthorizationBoundaryChanged, path)
				}
				a.Aggregate.IntegerStats = client.IcebergIntegerStatsV1
				check(a, nil, path)
			}
			for _, keys := range []client.IcebergGroupKeys{nil, {second.Field}, {filter.Field, second.Field}} {
				a.Aggregate.Keys = keys
				a.GroupLimit = 0
				if keys != nil {
					a.GroupLimit = 10
				}
				check(a, nil, path)
				for _, state := range []string{"", "pending", dataprotection.ProjectionStateActive} {
					protected := a
					protected.Protection.State = state
					check(protected, ErrAuthorizationBoundaryChanged, path)
				}
				for _, change := range []func(*datatype.IcebergReadField){
					func(f *datatype.IcebergReadField) { f.TableUUID = uuid.NewString() },
					func(f *datatype.IcebergReadField) { f.FieldID++ },
					func(f *datatype.IcebergReadField) { f.Name = "other" },
					func(f *datatype.IcebergReadField) { f.Nullable = !f.Nullable },
					func(f *datatype.IcebergReadField) { f.Type = datatype.FieldTypeInt },
				} {
					bad := arg
					change(&bad)
					if n := len(keys); n > 0 {
						a.Aggregate.Keys[n-1] = bad
						check(a, ErrAuthorizationBoundaryChanged, path)
						a.Aggregate.Keys[n-1] = arg
					}
					for i := 2; i < len(a.Aggregate.Measures); i++ {
						a.Aggregate.Measures[i].Field = &bad
						check(a, ErrAuthorizationBoundaryChanged, path)
						a.Aggregate.Measures[i].Field = &arg
					}
					hidden := filter
					change(&hidden.Field)
					a.Filter = &client.IcebergFilter{Groups: []client.IcebergFilterGroup{second, hidden}}
					check(a, ErrAuthorizationBoundaryChanged, path)
					a.Filter = filtered.Filter
				}
				mixed := a
				mixed.FieldSelection = req.FieldSelection
				check(mixed, ErrAuthorizationBoundaryChanged, path)
				mixed = a
				mixed.ExplicitProjection = true
				check(mixed, ErrAuthorizationBoundaryChanged, path)
				missingOwner := a
				missingOwner.Develop = nil
				check(missingOwner, ErrAuthorizationBoundaryChanged, path)
			}
		}
	})
	filtered.ExplicitProjection = false
	filtered.SourceFields = nil
	filtered.FieldSelection = req.FieldSelection
	check(filtered, nil, path)
	filtered.Develop = nil
	check(filtered, ErrAuthorizationBoundaryChanged, path)
	filtered = direct
	for _, change := range []func(*client.IcebergFilterGroup){
		func(f *client.IcebergFilterGroup) { f.Field.FieldID++ },
		func(f *client.IcebergFilterGroup) { f.Field.TableUUID = uuid.NewString() },
		func(f *client.IcebergFilterGroup) { f.Field.Name = "old" },
		func(f *client.IcebergFilterGroup) { f.Field.Alias = "alias" },
		func(f *client.IcebergFilterGroup) { f.Field.Nullable = false },
		func(f *client.IcebergFilterGroup) { f.Terms = nil },
		func(f *client.IcebergFilterGroup) {
			f.Terms = []client.IcebergTerm{{Op: "lt", Value: filter.Terms[0].Value}}
		},
	} {
		bad := filter
		change(&bad)
		filtered.Filter = &client.IcebergFilter{Groups: []client.IcebergFilterGroup{second, bad}}
		check(filtered, ErrAuthorizationBoundaryChanged, path)
	}
	filtered.Filter = &client.IcebergFilter{Groups: []client.IcebergFilterGroup{second, filter}}
	filtered.Protection.State = dataprotection.ProjectionStateActive
	check(filtered, ErrAuthorizationBoundaryChanged, path)
	direct.Protection.State = dataprotection.ProjectionStateActive
	check(direct, commonapi.ErrForbidden, path)
	direct.Protection.State = client.IcebergUnmanaged
	direct.Develop = nil
	check(direct, ErrAuthorizationBoundaryChanged, path)
	direct.Develop = &client.DevelopQueryReadRequest{}
	direct.SourceFields = req.FieldSelection[1:]
	check(direct, ErrAuthorizationBoundaryChanged, path)
	direct.SourceFields = req.FieldSelection
	direct.FieldSelection[0].FieldID++
	check(direct, ErrAuthorizationBoundaryChanged, path)
	check(req, ErrAuthorizationBoundaryChanged, path, path)
	check(req, ErrAuthorizationBoundaryChanged)
	for name, mutate := range map[string]func(*client.IcebergReadIntent){
		"no fields":   func(i *client.IcebergReadIntent) { i.FieldSelection = nil },
		"subset":      func(i *client.IcebergReadIntent) { i.FieldSelection = i.FieldSelection[:1] },
		"reordered":   func(i *client.IcebergReadIntent) { slices.Reverse(i.FieldSelection) },
		"wrong table": func(i *client.IcebergReadIntent) { i.FieldSelection[1].TableUUID = uuid.NewString() },
		"replacement": func(i *client.IcebergReadIntent) { i.FieldSelection[0].FieldID++ },
		"duplicate":   func(i *client.IcebergReadIntent) { i.FieldSelection[0].FieldID = i.FieldSelection[1].FieldID },
		"swapped names": func(i *client.IcebergReadIntent) {
			i.FieldSelection[0].Name, i.FieldSelection[1].Name = i.FieldSelection[1].Name, i.FieldSelection[0].Name
		},
		"type":        func(i *client.IcebergReadIntent) { i.FieldSelection[0].Type = datatype.FieldTypeInt },
		"nullability": func(i *client.IcebergReadIntent) { i.FieldSelection[0].Nullable = false },
		"alias":       func(i *client.IcebergReadIntent) { i.FieldSelection[0].Alias = "other" },
		"wrong item":  func(i *client.IcebergReadIntent) { i.Protection.ItemFingerprint = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			changed := req
			changed.FieldSelection = slices.Clone(req.FieldSelection)
			mutate(&changed)
			if _, err := service.icebergReadBindings(t.Context(), 7, []plugin.EngineCatalogPath{path}, changed); !errors.Is(err, ErrAuthorizationBoundaryChanged) {
				t.Fatalf("unexpected decision: %v", err)
			}
		})
	}
	for _, state := range []string{"", dataprotection.ProjectionStateEnrolling, dataprotection.ProjectionStateActive} {
		req.Protection.State = state
		check(req, commonapi.ErrForbidden, path)
	}
	fields := []datatype.FieldInfo{{Name: "phone", Type: datatype.FieldTypeString, Nullable: true, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: facts.TableUUID, FieldID: 9}}, {Name: "station", Type: datatype.FieldTypeBigInt, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: facts.TableUUID, FieldID: 4}}}
	hash, err := dataprotection.TableSchemaSnapshotHash(fields)
	if err != nil {
		t.Fatal(err)
	}
	req.Protection.SourceSnapshotHash = hash
	check(req, nil, path)
	req.Protection.ExpiresAt = dataprotection.ProjectionDeadline(time.Now().Add(-time.Second))
	check(req, commonapi.ErrForbidden, path)
	req.Protection.ExpiresAt = nil
	req.Protection.State = client.IcebergUnmanaged
	check(req, commonapi.ErrForbidden, path)
	req.Protection.State = dataprotection.ProjectionStateActive
	// A re-scan can agree with the caller but not yet with Security.
	req.FieldSelection[0].FieldID++
	facts.IcebergFieldDigest = datatype.IcebergFieldDigest(facts.TableUUID, req.FieldSelection)
	check(req, commonapi.ErrForbidden, path)
	facts.IcebergFieldDigest = ""
	check(req, ErrAuthorizationBoundaryChanged, path)
}
