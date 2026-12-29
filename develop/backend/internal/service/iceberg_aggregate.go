package service

import (
	"regexp"
	"strings"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
)

type icebergMeasure struct {
	op, name, alias string
}

var icebergMeasurePattern = regexp.MustCompile(`(?i)^(count|min|max|sum|avg)\s*\(\s*(\*|` + icebergQuotedIdentifier + `)\s*\)\s+as\s+(` + icebergQuotedIdentifier + `)\s*(,|$)`)

func parseIcebergMeasures(text, quote string) ([]icebergMeasure, error) {
	var items []icebergMeasure
	for {
		m := icebergMeasurePattern.FindStringSubmatch(text)
		if m == nil || m[3][:1] != quote {
			return nil, errIcebergQueryUnsupported
		}
		item := icebergMeasure{op: strings.ToLower(m[1]), alias: unquoteIceberg(m[3], quote)}
		if m[2] == "*" {
			if item.op != "count" {
				return nil, errIcebergQueryUnsupported
			}
			item.op = "count_rows"
		} else {
			if m[2][:1] != quote {
				return nil, errIcebergQueryUnsupported
			}
			item.name = unquoteIceberg(m[2], quote)
			if item.op == "count" {
				item.op = "count_value"
			}
		}
		items = append(items, item)
		if m[4] == "" {
			return items, nil
		}
		text = strings.TrimSpace(text[len(m[0]):])
	}
}

// Keep repeated arguments in SELECT order. The source schema proves
// membership even for COUNT(*) without a predicate.
func (s *icebergStatement) bindAggregate(id string, fields []datatype.IcebergReadField) (*client.IcebergAggregate, error) {
	byName := make(map[string]datatype.IcebergReadField, len(fields))
	for _, f := range fields {
		byName[f.Name] = f
	}
	a := &client.IcebergAggregate{Measures: make([]client.IcebergMeasure, len(s.measures))}
	for _, name := range s.keys {
		f, ok := byName[name]
		if !ok {
			return nil, errIcebergQueryUnsupported
		}
		a.Keys = append(a.Keys, f)
	}
	for i, item := range s.measures {
		m := client.IcebergMeasure{Op: item.op, Alias: item.alias}
		if item.op != "count_rows" {
			f, ok := byName[item.name]
			if !ok {
				return nil, errIcebergQueryUnsupported
			}
			m.Field = &f
		}
		if m.IsIntegerStat() {
			if m.Field.Type == datatype.FieldTypeDecimal {
				if a.IntegerStats != "" {
					return nil, errIcebergQueryUnsupported
				}
				a.DecimalStats = client.IcebergDecimalStatsV1
			} else {
				if a.DecimalStats != "" {
					return nil, errIcebergQueryUnsupported
				}
				a.IntegerStats = client.IcebergIntegerStatsV1
			}
		}
		a.Measures[i] = m
	}
	if !a.Valid(id, fields) {
		return nil, errIcebergQueryUnsupported
	}
	return a, nil
}
