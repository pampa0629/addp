package resourcequery

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"time"
)

const highGoExpiryMetric = "addp_highgo_password_valid_until_seconds"
const highGoObservedMetric = "addp_highgo_password_observed_seconds"

type HighGoCredentialExpiry struct {
	ExpiresAt  time.Time
	ObservedAt time.Time
}

// HighGoCredentialExpiries only queries the one deployment-owned scrape job.
// The producer exports both accounts together, with one database sample time.
func (c *Client) HighGoCredentialExpiries(ctx context.Context, at time.Time) (map[string]HighGoCredentialExpiry, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	query := `{job="addp_highgo_password_expiry",role=~"business|syssso",__name__=~"addp_highgo_password_(valid_until|observed)_seconds"}`
	data, err := c.readPlanExpression(ctx, Plan{End: at.Truncate(time.Second)}, query, Budget{TimeoutSeconds: 5})
	if err != nil {
		return nil, err
	}
	if data.Data.ResultType != "vector" {
		return nil, ErrUnavailable
	}
	if len(data.Data.Result) == 0 {
		return nil, nil
	}
	if len(data.Data.Result) != 4 {
		return nil, ErrUnavailable
	}
	result := make(map[string]HighGoCredentialExpiry, 2)
	var instance string
	for _, row := range data.Data.Result {
		role := row.Metric["role"]
		source := row.Metric["instance"]
		if row.Value == nil || len(row.Values) != 0 || len(row.Histograms) != 0 || len(row.Histogram) != 0 ||
			row.Metric["job"] != "addp_highgo_password_expiry" || source == "" || (instance != "" && source != instance) ||
			(role != "business" && role != "syssso") {
			return nil, ErrUnavailable
		}
		instance = source
		var raw string
		if json.Unmarshal(row.Value[1], &raw) != nil {
			return nil, ErrUnavailable
		}
		seconds, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds != math.Trunc(seconds) || seconds <= 0 || seconds > 253402300799 {
			return nil, ErrUnavailable
		}
		value := time.Unix(int64(seconds), 0).UTC()
		current := result[role]
		switch row.Metric["__name__"] {
		case highGoExpiryMetric:
			if !current.ExpiresAt.IsZero() {
				return nil, ErrUnavailable
			}
			current.ExpiresAt = value
		case highGoObservedMetric:
			if !current.ObservedAt.IsZero() {
				return nil, ErrUnavailable
			}
			current.ObservedAt = value
		default:
			return nil, ErrUnavailable
		}
		result[role] = current
	}
	business, syssso := result["business"], result["syssso"]
	if business.ExpiresAt.IsZero() || syssso.ExpiresAt.IsZero() ||
		!business.ObservedAt.Equal(syssso.ObservedAt) || business.ObservedAt.After(at) || at.Sub(business.ObservedAt) > 2*time.Minute {
		return nil, ErrUnavailable
	}
	return result, nil
}
