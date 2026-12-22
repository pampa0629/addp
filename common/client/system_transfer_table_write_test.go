package client

import (
	"context"
	"github.com/addp/common/authorization/authtest"
	"net/http"
	"testing"
)

type tableCheckTokens struct{ invalidated bool }

func (*tableCheckTokens) Token(context.Context, uint) (string, error) {
	return "addp_at_table_check", nil
}
func (*tableCheckTokens) PlatformToken(context.Context) (string, error) {
	panic("unexpected platform credential")
}
func (s *tableCheckTokens) InvalidateToken(tenant uint, token string) {
	s.invalidated = tenant == 7 && token == "addp_at_table_check"
}

func TestTransferTableWriteSinglePost(t *testing.T) {
	for _, status := range []int{307, 401, 403, 429} {
		tokens := &tableCheckTokens{}
		calls := 0
		server := authtest.NewExecutionServiceServer(t, "7", "addp-transfer", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if r.Method != "POST" || r.URL.Path != "/api/v1/system/engine-access/write-checks/transfer-table" {
				t.Error("unexpected request")
			}
			w.Header().Set("Location", "/unexpected")
			w.WriteHeader(status)
		}), "addp_at_table_check")
		_, err := NewSystemServiceClient(server.URL, tokens, server.Client()).WithTenantID(7).CheckTransferTableWrite(t.Context(), TransferTableWriteRequest{})
		server.Close()
		if err == nil || calls != 1 || tokens.invalidated != (status == 401) {
			t.Fatalf("status=%d calls=%d invalidated=%v err=%v", status, calls, tokens.invalidated, err)
		}
	}
}
