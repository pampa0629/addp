package resourcequery

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestHighGoCredentialExpiriesRequireFreshCompleteSingleSource(t *testing.T) {
	at := time.Unix(1_800_000_000, 0).UTC()
	type sampleRow struct {
		Metric map[string]string `json:"metric"`
		Value  []any             `json:"value"`
	}
	for _, mode := range []string{"valid", "missing", "partial", "stale", "duplicate", "different-source", "negative"} {
		t.Run(mode, func(t *testing.T) {
			rows := []sampleRow{}
			for _, role := range []string{"business", "syssso"} {
				for _, name := range []string{highGoExpiryMetric, highGoObservedMetric} {
					value := at.Unix()
					if name == highGoExpiryMetric {
						value += int64((48 * time.Hour) / time.Second)
					} else if mode == "stale" {
						value -= 121
					}
					row := sampleRow{Metric: map[string]string{"role": role, "__name__": name,
						"job": "addp_highgo_password_expiry", "instance": "highgo"}, Value: []any{at.Unix(), strconv.FormatInt(value, 10)}}
					rows = append(rows, row)
				}
			}
			switch mode {
			case "missing":
				rows = rows[:0]
			case "partial":
				rows = rows[:3]
			case "duplicate":
				rows[3] = rows[2]
			case "different-source":
				rows[3].Metric["instance"] = "other"
			case "negative":
				rows[0].Value[1] = "-1"
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/query" || r.URL.Query().Get("query") != `{job="addp_highgo_password_expiry",role=~"business|syssso",__name__=~"addp_highgo_password_(valid_until|observed)_seconds"}` {
					t.Error("query widened the fixed scrape scope")
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": rows}})
			}))
			defer server.Close()
			c := &Client{origin: server.URL, http: server.Client()}
			got, err := c.HighGoCredentialExpiries(t.Context(), at)
			switch mode {
			case "valid":
				if err != nil || len(got) != 2 || !got["business"].ObservedAt.Equal(at) || !got["syssso"].ExpiresAt.Equal(at.Add(48*time.Hour)) {
					t.Fatalf("valid source = %v, %v", got, err)
				}
			case "missing":
				if err != nil || len(got) != 0 {
					t.Fatalf("missing source = %v, %v", got, err)
				}
			default:
				if err == nil || len(got) != 0 {
					t.Fatalf("unsafe source accepted = %v, %v", got, err)
				}
			}
		})
	}
}
