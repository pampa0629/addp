package events

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const developFileAdmissionChannel = "develop:file:admission"

// DevelopFileAdmissionHint identifies work to recheck. Only System's admission
// observation can qualify the original execution for a claim.
type DevelopFileAdmissionHint struct {
	TenantID    int64     `json:"tenant_id,string"`
	ExecutionID uuid.UUID `json:"execution_id"`
}

func (h DevelopFileAdmissionHint) Publish(ctx context.Context, rdb *redis.Client) error {
	body, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return rdb.Publish(ctx, developFileAdmissionChannel, body).Err()
}

func developAdmissionSubscriber(addr, password string) *redis.Client {
	return redis.NewClient(&redis.Options{Addr: addr, Username: "addp_develop_admission", Password: password, Protocol: 2, DisableIdentity: true})
}

func WatchDevelopFileAdmissions(ctx context.Context, addr, password string, refresh func(DevelopFileAdmissionHint)) {
	if password == "" {
		slog.Warn("Develop file admission subscription has no credential")
		return
	}
	rdb := developAdmissionSubscriber(addr, password)
	defer rdb.Close()
	sub := rdb.Subscribe(ctx, developFileAdmissionChannel)
	defer sub.Close()
	messages := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case message, ok := <-messages:
			if !ok {
				return
			}
			var hint DevelopFileAdmissionHint
			if err := json.Unmarshal([]byte(message.Payload), &hint); err != nil || hint.TenantID <= 0 || hint.ExecutionID == uuid.Nil {
				slog.Warn("invalid Develop file admission hint")
				continue
			}
			refresh(hint)
		}
	}
}
