package events

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func TestDevelopFileAdmissionHintBroadcast(t *testing.T) {
	server := miniredis.RunT(t)
	server.RequireUserAuth("addp_develop_admission", "subscriber-fixture")
	server.RequireAuth("publisher-fixture")
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr(), Password: "publisher-fixture"})
	defer rdb.Close()
	checkDevelopAdmissionBroadcast(t, rdb, server.Addr(), "subscriber-fixture")
}

func checkDevelopAdmissionBroadcast(t *testing.T, rdb *redis.Client, addr, password string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	var replicas [2]chan DevelopFileAdmissionHint
	for i := range replicas {
		seen := make(chan DevelopFileAdmissionHint, 3)
		replicas[i] = seen
		wg.Add(1)
		go func() {
			defer wg.Done()
			WatchDevelopFileAdmissions(ctx, addr, password, func(h DevelopFileAdmissionHint) { seen <- h })
		}()
	}
	until := time.Now().Add(3 * time.Second)
	for {
		counts, err := rdb.PubSubNumSub(ctx, developFileAdmissionChannel).Result()
		if err != nil {
			t.Fatal(err)
		}
		if counts[developFileAdmissionChannel] == 2 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("both replicas must subscribe")
		}
		time.Sleep(time.Millisecond)
	}
	hint := DevelopFileAdmissionHint{TenantID: 7, ExecutionID: uuid.New()}
	body, err := json.Marshal(hint)
	if err != nil || string(body) != `{"tenant_id":"7","execution_id":"`+hint.ExecutionID.String()+`"}` {
		t.Fatal("unexpected hint payload", string(body), err)
	}
	for _, body := range []string{`{"tenant_id":"7","execution_id":"bad"}`, `{"execution_id":"` + hint.ExecutionID.String() + `"}`} {
		if err := rdb.Publish(ctx, developFileAdmissionChannel, body).Err(); err != nil {
			t.Fatal(err)
		}
	}
	if err := hint.Publish(ctx, rdb); err != nil {
		t.Fatal(err)
	}
	for _, seen := range replicas {
		select {
		case got := <-seen:
			if got != hint {
				t.Fatal("unexpected hint", got)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("hint did not reach replica")
		}
	}
}

func TestDevelopAdmissionACLAgainstRedis(t *testing.T) {
	if os.Getenv("ADDP_REDIS_CORE_T2") != "1" {
		t.Skip("requires the owned Redis 7 core gate")
	}
	addr, password := os.Getenv("ADDP_REDIS_CORE_ENDPOINT"), os.Getenv("DEVELOP_ADMISSION_REDIS_PASSWORD")
	if addr == "" || password == "" {
		t.Fatal("missing owned Redis subscriber environment")
	}
	admin := redis.NewClient(&redis.Options{Addr: addr, Password: os.Getenv("ADDP_REDIS_CORE_PASSWORD")})
	defer admin.Close()
	checkDevelopAdmissionBroadcast(t, admin, addr, password)
	client := developAdmissionSubscriber(addr, password)
	defer client.Close()
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]any{
		{"GET", "admission-fixture"}, {"SET", "admission-fixture", "x"},
		{"PUBLISH", developFileAdmissionChannel, "x"}, {"SUBSCRIBE", "admission-other"},
		{"PSUBSCRIBE", "*"}, {"CONFIG", "GET", "maxclients"}, {"ACL", "WHOAMI"},
	} {
		err := client.Do(t.Context(), args...).Err()
		if err == nil || !strings.HasPrefix(err.Error(), "NOPERM") {
			t.Fatalf("%s expected NOPERM, got %v", args[0], err)
		}
	}
}
