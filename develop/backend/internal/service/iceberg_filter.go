package service

import (
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/federatedquery"
	"github.com/addp/common/query/plan"
	"github.com/addp/develop/backend/internal/models"
)

// Consume quoted values before interpreting AND. No free-form SQL fragment is
// part of the frozen read.
var icebergCondition = regexp.MustCompile(`(?i)^(` + icebergQuotedIdentifier + `)(?:\s+is\s+(not\s+)?null|\s*(<>|<=|>=|=|<|>)\s*('(?:[^'\\\x00]|'')*'|-?[0-9]+|true|false))(\s+and\s+|$)`)

type icebergComparison struct {
	op, token string
}

type icebergConditionGroup struct {
	name        string
	comparisons []icebergComparison
}

func parseIcebergFilter(text, quote string) ([]icebergConditionGroup, error) {
	if text == "" {
		return nil, nil
	}
	var groups []icebergConditionGroup
	index := make(map[string]int)
	for {
		m := icebergCondition.FindStringSubmatch(text)
		if m == nil || m[1][:1] != quote {
			return nil, errIcebergQueryUnsupported
		}
		op := map[string]string{"=": "eq", "<>": "ne", "<": "lt", "<=": "le", ">": "gt", ">=": "ge"}[m[3]]
		if m[3] == "" {
			op = "is_null"
			if m[2] != "" {
				op = "not_null"
			}
		}
		name := unquoteIceberg(m[1], quote)
		i, exists := index[name]
		if !exists {
			i = len(groups)
			index[name] = i
			groups = append(groups, icebergConditionGroup{name: name})
		}
		group := &groups[i]
		if len(group.comparisons) == 2 {
			return nil, errIcebergQueryUnsupported
		}
		group.comparisons = append(group.comparisons, icebergComparison{op, m[4]})
		if m[5] == "" {
			return groups, nil
		}
		text = text[len(m[0]):]
	}
}

func (s *icebergStatement) freeze(table *federatedquery.TableRef, version int64) (*models.IcebergQueryTable, error) {
	fields, err := freezeIcebergFields(table, s.projections)
	if err != nil {
		return nil, err
	}
	target := table.NativeTarget
	target.Segments = slices.Clone(target.Segments)
	read := &models.IcebergQueryTable{
		Target: target, TableUUID: table.TableUUID, EngineVersion: version,
		Alias: s.names[0], Fields: fields, ExplicitProjection: len(s.projections) != 0,
	}
	if s.measures != nil {
		read.Aggregate, err = s.bindAggregate(table.TableUUID, fields)
		if err != nil {
			return nil, err
		}
		read.SourceFields, read.Fields = fields, nil
	}
	if len(s.filter) == 0 {
		return read, nil
	}
	refs := make([]icebergProjection, len(s.filter))
	for i, g := range s.filter {
		refs[i].Name = g.name
	}
	source, err := freezeIcebergFields(table, refs)
	if err != nil {
		return nil, err
	}
	read.Filter, err = s.bindFilter(table.TableUUID, source)
	if err != nil {
		return nil, err
	}
	return read, nil
}

// Rebuild every typed condition from the original SQL on replay. Resolve
// the frozen source identities separately against Meta and the pinned table.
func (s *icebergStatement) bindFilter(id string, fields []datatype.IcebergReadField) (*client.IcebergFilter, error) {
	if len(s.filter) != len(fields) {
		return nil, errIcebergQueryUnsupported
	}
	filter := &client.IcebergFilter{Groups: make([]client.IcebergFilterGroup, len(fields))}
	for i, group := range s.filter {
		field := fields[i]
		if field.Name != group.name {
			return nil, errIcebergQueryUnsupported
		}
		for _, p := range s.projections {
			if strings.EqualFold(p.Alias, field.Name) {
				return nil, errIcebergQueryUnsupported
			}
		}
		bound := &filter.Groups[i]
		bound.Field = field
		for _, c := range group.comparisons {
			term, err := c.bind(field.Type)
			if err != nil {
				return nil, err
			}
			bound.Terms = append(bound.Terms, term)
		}
	}
	if !filter.Valid(id) {
		return nil, errIcebergQueryUnsupported
	}
	return filter, nil
}

func (s *icebergStatement) matchesFilter(table *models.IcebergQueryTable) bool {
	f := table.Filter
	if f == nil {
		return len(s.filter) == 0
	}
	// Aggregates freeze the entire source. Rebind hidden conditions by
	// SQL name against it, never against the predicate's own claimed ID.
	fields := make([]datatype.IcebergReadField, len(s.filter))
	if table.Aggregate != nil {
		byName := make(map[string]datatype.IcebergReadField, len(table.SourceFields))
		for _, field := range table.SourceFields {
			byName[field.Name] = field
		}
		for i, group := range s.filter {
			fields[i] = byName[group.name]
		}
	} else {
		if len(fields) != len(f.Groups) {
			return false
		}
		for i, g := range f.Groups {
			fields[i] = g.Field
		}
	}
	rebound, err := s.bindFilter(table.TableUUID, fields)
	return err == nil && reflect.DeepEqual(f, rebound)
}

func (c icebergComparison) bind(kind datatype.FieldType) (client.IcebergTerm, error) {
	// NULL predicates do not compare or coerce a value, so they are safe for
	// every frozen native field, including Decimal. Value comparisons retain
	// the narrower integer/string/bool contract below.
	if c.op == "is_null" || c.op == "not_null" {
		return client.IcebergTerm{Op: c.op}, nil
	}
	numeric := kind == datatype.FieldTypeInt || kind == datatype.FieldTypeBigInt
	if !numeric && kind != datatype.FieldTypeBool && kind != datatype.FieldTypeString {
		return client.IcebergTerm{}, errIcebergQueryUnsupported
	}
	if !numeric && c.op != "eq" && c.op != "ne" {
		return client.IcebergTerm{}, errIcebergQueryUnsupported
	}
	text := c.token
	switch kind {
	case datatype.FieldTypeString:
		if !strings.HasPrefix(text, "'") {
			return client.IcebergTerm{}, errIcebergQueryUnsupported
		}
		text = unquoteIceberg(text, "'")
	case datatype.FieldTypeBool:
		text = strings.ToLower(text)
	}
	value, err := (plan.Literal{Type: kind, Text: text}).Canonical()
	if err != nil {
		return client.IcebergTerm{}, errIcebergQueryUnsupported
	}
	return client.IcebergTerm{Op: c.op, Value: &value}, nil
}
