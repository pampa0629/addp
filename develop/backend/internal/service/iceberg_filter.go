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
	name, op, token string
}

func parseIcebergFilter(text, quote string) ([]icebergComparison, error) {
	if text == "" {
		return nil, nil
	}
	var terms []icebergComparison
	for {
		m := icebergCondition.FindStringSubmatch(text)
		if m == nil || m[1][:1] != quote || len(terms) == 2 {
			return nil, errIcebergQueryUnsupported
		}
		op := map[string]string{"=": "eq", "<>": "ne", "<": "lt", "<=": "le", ">": "gt", ">=": "ge"}[m[3]]
		if m[3] == "" {
			op = "is_null"
			if m[2] != "" {
				op = "not_null"
			}
		}
		term := icebergComparison{unquoteIceberg(m[1], quote), op, m[4]}
		if len(terms) == 1 {
			lower := func(op string) bool { return op == "gt" || op == "ge" }
			upper := func(op string) bool { return op == "lt" || op == "le" }
			first := terms[0]
			if first.name != term.name || !(lower(first.op) && upper(op) || upper(first.op) && lower(op)) {
				return nil, errIcebergQueryUnsupported
			}
		}
		terms = append(terms, term)
		if m[5] == "" {
			return terms, nil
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
	if len(s.filter) == 0 {
		return read, nil
	}
	name := s.filter[0].name
	// Resolve the unaliased source, including when it is absent from output.
	source, err := freezeIcebergFields(table, []icebergProjection{{Name: name}})
	if err != nil {
		return nil, err
	}
	read.Filter, err = s.bindFilter(table.TableUUID, source[0])
	if err != nil {
		return nil, err
	}
	return read, nil
}

// Rebuild comparison values from the original SQL on every replay. The
// source identity is checked separately against current Meta and pinned data.
func (s *icebergStatement) bindFilter(id string, field datatype.IcebergReadField) (*client.IcebergFilter, error) {
	if len(s.filter) == 0 || field.Name != s.filter[0].name {
		return nil, errIcebergQueryUnsupported
	}
	for _, p := range s.projections {
		if strings.EqualFold(p.Alias, field.Name) {
			return nil, errIcebergQueryUnsupported
		}
	}
	filter := &client.IcebergFilter{Field: field}
	for _, c := range s.filter {
		term, err := c.bind(field.Type)
		if err != nil {
			return nil, err
		}
		filter.Terms = append(filter.Terms, term)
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
	rebound, err := s.bindFilter(table.TableUUID, f.Field)
	return err == nil && reflect.DeepEqual(f, rebound)
}

func (c icebergComparison) bind(kind datatype.FieldType) (client.IcebergTerm, error) {
	numeric := kind == datatype.FieldTypeInt || kind == datatype.FieldTypeBigInt
	if !numeric && kind != datatype.FieldTypeBool && kind != datatype.FieldTypeString {
		return client.IcebergTerm{}, errIcebergQueryUnsupported
	}
	if c.op == "is_null" || c.op == "not_null" {
		return client.IcebergTerm{Op: c.op}, nil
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
