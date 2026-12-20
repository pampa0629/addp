// Package dbtypes provides persistence types shared by platform database consumers.
package dbtypes

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"

	"github.com/lib/pq"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// StringArray uses native text arrays on PostgreSQL and JSON arrays on MySQL.
type StringArray []string

func (a StringArray) GormValue(_ context.Context, db *gorm.DB) clause.Expr {
	var value driver.Valuer = pq.StringArray(a)
	if db.Dialector.Name() == "mysql" && a != nil {
		data, err := json.Marshal(a)
		if err != nil {
			db.AddError(err)
		}
		return clause.Expr{SQL: "?", Vars: []any{string(data)}}
	}
	return clause.Expr{SQL: "?", Vars: []any{value}}
}

func (a *StringArray) Scan(value any) error {
	if value == nil {
		*a = nil
		return nil
	}
	var data []byte
	switch v := value.(type) {
	case []byte:
		data = v
	case string:
		data = []byte(v)
	default:
		return fmt.Errorf("cannot scan string array from %T", value)
	}
	data = bytes.TrimLeft(data, " \n\r\t")
	if len(data) == 0 || data[0] != '[' {
		return (*pq.StringArray)(a).Scan(data)
	}
	var elements []*string
	if err := json.Unmarshal(data, &elements); err != nil {
		return err
	}
	values := make(StringArray, len(elements))
	for i, s := range elements {
		if s == nil {
			return fmt.Errorf("null element in string array at index %d", i)
		}
		values[i] = *s
	}
	*a = values
	return nil
}

func (StringArray) GormDataType() string {
	return "text[]"
}
