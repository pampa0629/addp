package doris

import (
	"context"
	"errors"
	"testing"

	"github.com/addp/common/engine/plugin"
)

func TestReplicaDeniesMutationBeforeDial(t *testing.T) {
	p := &DorisPlugin{}
	ctx := context.Background()
	path := plugin.EngineCatalogPath{}
	for _, source := range []any{"0", "4", nil} {
		info := plugin.ConnectionInfo{ReplicaSourceKey: source}
		_, session := p.OpenTableWriteSession(ctx, info, path, plugin.TableWriteSessionOptions{})
		_, query := p.PrepareQuery(ctx, info, plugin.QueryRequest{Query: "DELETE FROM t"})
		_, exec := p.ExecuteSQL(ctx, info, "DELETE FROM t", plugin.QueryOptions{})
		for _, err := range []error{session, query, exec, p.DeleteResource(ctx, info, path), p.PrepareTableWrite(ctx, info, path, plugin.TableWriteOptions{}), p.WriteBatch(ctx, info, path, nil, plugin.BatchWriteOptions{})} {
			if !errors.Is(err, ErrReadOnlyReplica) {
				t.Fatalf("unexpected result %v", err)
			}
		}
	}
}
