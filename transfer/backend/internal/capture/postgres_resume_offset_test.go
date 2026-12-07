package capture

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/addp/transfer/internal/models"
)

func TestPostgresResumeRequiresOriginalOffsetAfterApply(t *testing.T) {
	const valid = `{"offsets":[{"partition":{"server":"capture"},"offset":{"lsn":42}}]}`
	const empty = `{"offsets":[]}`
	committed, zero := int64(6), int64(0)
	for _, test := range []struct {
		name          string
		committed     *int64
		completed     bool
		positionErr   error
		response      string
		connectStatus int
		want          error
	}{
		{name: "uncommitted initial capture", response: ""},
		{name: "initial zero position", committed: &zero, response: ""},
		{name: "committed original offset", committed: &committed, response: valid},
		{name: "snapshot completed at stored offset", completed: true, response: `{"offsets":[{"partition":{"server":"capture"},"offset":{"lsn":42,"snapshot":"INITIAL","snapshot_completed":true}}]}`},
		{name: "last snapshot record", completed: true, response: `{"offsets":[{"partition":{"server":"capture"},"offset":{"lsn":42,"snapshot":"INITIAL","last_snapshot_record":true}}]}`},
		{name: "missing offset after apply", committed: &committed, response: empty, want: ErrPostgresResumeOffsetInvalid},
		{name: "missing offset after snapshot completion", completed: true, response: empty, want: ErrPostgresResumeOffsetInvalid},
		{name: "different partition", committed: &committed, response: `{"offsets":[{"partition":{"server":"capture-g2"},"offset":{"lsn":42}}]}`, want: ErrPostgresResumeOffsetInvalid},
		{name: "different partition shape", committed: &committed, response: `{"offsets":[{"partition":{"server":"capture","database":"other"},"offset":{"lsn":42}}]}`, want: ErrPostgresResumeOffsetInvalid},
		{name: "missing lsn", completed: true, response: `{"offsets":[{"partition":{"server":"capture"},"offset":{}}]}`, want: ErrPostgresResumeOffsetInvalid},
		{name: "zero lsn", completed: true, response: `{"offsets":[{"partition":{"server":"capture"},"offset":{"lsn":0}}]}`, want: ErrPostgresResumeOffsetInvalid},
		{name: "unfinished snapshot", completed: true, response: `{"offsets":[{"partition":{"server":"capture"},"offset":{"lsn":42,"snapshot":"INITIAL","last_snapshot_record":false}}]}`, want: ErrPostgresResumeOffsetInvalid},
		{name: "Connect unavailable", completed: true, connectStatus: http.StatusServiceUnavailable, want: ErrPostgresResumeOffsetUnavailable},
		{name: "Connect response unreadable", completed: true, response: `{`, want: ErrPostgresResumeOffsetUnavailable},
		{name: "target progress unavailable", positionErr: errors.New("owner unavailable"), want: ErrPostgresResumeOffsetUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Successful verification reaches the target check, which stops this test
			// before normal source probing. Refused requests must stop before that check.
			targetCheck := errors.New("reached target check")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/connectors/capture/offsets" ||
					(test.response == "" && test.connectStatus == 0) {
					t.Errorf("unexpected Connect request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if test.connectStatus != 0 {
					w.WriteHeader(test.connectStatus)
					return
				}
				fmt.Fprint(w, test.response)
			}))
			defer server.Close()
			connect, err := NewConnectClient(server.URL, "", "", "", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			store := &fakeCaptureStore{
				committed: test.committed, committedErr: test.positionErr, snapshotCompleted: test.completed,
				resource: &models.CaptureResource{ID: 9, TaskID: 3, TenantID: 2, SourceType: models.CaptureSourcePostgreSQL,
					Status: models.CaptureStatusFailed, ConnectorName: "capture"},
			}
			s := &Supervisor{store: store, connect: connect, plans: fakePlanResolver{ledgerErr: targetCheck}}
			want := test.want
			if want == nil {
				want = targetCheck
			}
			if err := s.Resume(t.Context(), &models.TransferTask{ID: 3, TenantID: 2}); !errors.Is(err, want) {
				t.Fatalf("Resume error = %v, want %v", err, want)
			}
		})
	}
}
