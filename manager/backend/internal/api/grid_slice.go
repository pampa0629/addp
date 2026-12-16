package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/addp/common/format"
	commonJSON "github.com/addp/common/jsonmap"
	commoni18n "github.com/addp/common/middleware/i18n"
	manageri18n "github.com/addp/manager/i18n"
	"github.com/gin-gonic/gin"
)

func gridSliceFromQuery(c *gin.Context) ([]format.GridSliceSelection, error) {
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		return nil, format.ErrGridSliceSelection
	}
	values, present := query["grid_slice"]
	if !present {
		return nil, nil
	}
	for k, v := range query {
		if (k != "locator" && k != "grid_slice") || len(v) != 1 {
			return nil, format.ErrGridSliceSelection
		}
	}
	if len(values) != 1 || len(values[0]) > 4096 {
		return nil, format.ErrGridSliceSelection
	}
	fields, strictErr := commonJSON.DecodeObjectStrict([]byte(values[0]), 4096, 6)
	if strictErr != nil {
		return nil, format.ErrGridSliceSelection
	}

	decoder := json.NewDecoder(strings.NewReader(values[0]))
	decoder.DisallowUnknownFields()
	if raw, exists := fields["batch"]; exists {
		windows, ok := raw.([]interface{})
		if !ok || len(fields) != 1 {
			return nil, format.ErrGridSliceSelection
		}
		for _, window := range windows {
			member, ok := window.(map[string]interface{})
			if !ok || !validWindowJSON(member) {
				return nil, format.ErrGridSliceSelection
			}
		}
		var batch format.GridSliceBatch
		if decoder.Decode(&batch) != nil || batch.Validate() != nil {
			return nil, format.ErrGridSliceSelection
		}
		return batch.Batch, nil
	}
	var selection format.GridSliceSelection
	if !validWindowJSON(fields) || decoder.Decode(&selection) != nil || selection.Validate() != nil {
		return nil, format.ErrGridSliceSelection
	}
	return []format.GridSliceSelection{selection}, nil
}

func validWindowJSON(fields map[string]interface{}) bool {
	if _, ok := fields["variable"].(string); !ok {
		return false
	}
	if curtain, exists := fields["curtain"]; exists {
		return len(fields) == 2 && validCurtainJSON(curtain)
	}
	return validRectangleJSON(fields)
}

func validRectangleJSON(fields map[string]interface{}) bool {
	expected := 6
	for _, key := range []string{"axes", "strides"} {
		if value, present := fields[key]; present {
			if value == nil {
				return false
			}
			expected++
		}
	}
	indices, ok := fields["indices"].([]interface{})
	if !ok || len(fields) != expected {
		return false
	}
	for _, index := range indices {
		if _, ok := index.(json.Number); !ok {
			return false
		}
	}
	for _, key := range []string{"x", "y", "width", "height"} {
		if _, ok := fields[key].(json.Number); !ok {
			return false
		}
	}
	return true
}

func validCurtainJSON(value interface{}) bool {
	fields, ok := value.(map[string]interface{})
	if !ok || len(fields) != 2 {
		return false
	}
	depths, ok := fields["depth_indices"].([]interface{})
	if !ok {
		return false
	}
	for _, index := range depths {
		if _, ok := index.(json.Number); !ok {
			return false
		}
	}
	columns, ok := fields["columns"].([]interface{})
	if !ok {
		return false
	}
	for _, column := range columns {
		pair, ok := column.([]interface{})
		if !ok || len(pair) != 2 {
			return false
		}
		for _, index := range pair {
			if _, ok := index.(json.Number); !ok {
				return false
			}
		}
	}
	return true
}

func writeGridSliceError(c *gin.Context, err error) bool {
	if !errors.Is(err, format.ErrGridSliceSelection) {
		return false
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, manageri18n.MsgGridSliceInvalid), "error_code": "grid_slice_selection_invalid"})
	return true
}
