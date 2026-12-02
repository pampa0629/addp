package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/addp/common/datatype"
	commoni18n "github.com/addp/common/middleware/i18n"
)

type federatedQueryHTTPResponse struct {
	Columns []string                 `json:"columns"`
	Fields  []datatype.FieldInfo     `json:"fields"`
	Rows    []map[string]interface{} `json:"rows"`
	Error   string                   `json:"error,omitempty"`
}

func HTTPExecuteFederatedQuery(
	ctx context.Context,
	connInfo ConnectionInfo,
	req FederatedQueryRequest,
) (*QueryResult, error) {
	prepared, err := HTTPPrepareFederatedQuery(ctx, connInfo, req)
	if err != nil {
		return nil, err
	}
	defer prepared.Close(ctx)
	return prepared.Execute(ctx)
}

func decodeFederatedQueryResult(status int, respBody []byte) (*QueryResult, error) {
	var payload federatedQueryHTTPResponse
	decoder := json.NewDecoder(bytes.NewReader(respBody))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode federated query response: %w", err)
	}
	if decoder.Decode(new(interface{})) != io.EOF {
		return nil, commoni18n.NewMessageError("engine.query_runtime.output_invalid")
	}
	if status < 200 || status >= 300 {
		if payload.Error == "" {
			payload.Error = string(respBody)
		}
		return nil, fmt.Errorf("federated query runtime returned HTTP %d: %s", status, payload.Error)
	}
	if len(payload.Columns) != len(payload.Fields) {
		return nil, commoni18n.NewMessageError("engine.query_runtime.output_invalid")
	}
	seen := make(map[string]bool, len(payload.Columns))
	for i, name := range payload.Columns {
		if seen[name] || payload.Fields[i].Name != name || !datatype.IsKnownFieldType(payload.Fields[i].Type) {
			return nil, commoni18n.NewMessageError("engine.query_runtime.output_invalid")
		}
		seen[name] = true
	}
	return &QueryResult{Columns: payload.Columns, Fields: payload.Fields, Rows: payload.Rows}, nil
}
