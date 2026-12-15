package internal

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/models"
	"github.com/gin-gonic/gin"
)

func BenchmarkModuleLeaseRenewal(b *testing.B) {
	now := time.Now()
	watcher := &staticModuleLister{revision: 1}
	for m := 0; m < 24; m++ {
		name := fmt.Sprintf("module-%02d", m)
		for _, id := range []string{"b", "a"} {
			watcher.endpoints = append(watcher.endpoints, models.ModuleRoutingEndpoint{
				ModuleName: name, EndpointID: id, URL: "http://" + name + "-" + id, ExpiresAt: now.Add(time.Minute),
			})
		}
	}
	md := NewModuleDiscovery(watcher)
	defer md.Stop()
	md.now = func() time.Time { return now }
	if err := md.refreshModules(0); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := range watcher.endpoints {
			watcher.endpoints[j].ExpiresAt = watcher.endpoints[j].ExpiresAt.Add(time.Second)
		}
		if err := md.refreshModules(0); err != nil {
			b.Fatal(err)
		}
	}
}

func TestModuleDiscoveryRetiresIdleConnectionsAfterWithdrawal(t *testing.T) {
	var opened atomic.Int32
	closed := make(chan struct{}, 2)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	upstream.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			opened.Add(1)
		case http.StateClosed:
			closed <- struct{}{}
		}
	}
	upstream.Start()
	defer upstream.Close()
	watcher := &staticModuleLister{revision: 1, endpoints: []models.ModuleRoutingEndpoint{
		{ModuleName: "manager", EndpointID: "a", URL: upstream.URL, ExpiresAt: time.Now().Add(time.Minute)},
	}}
	md := NewModuleDiscovery(watcher)
	defer md.Stop()
	for i := 0; i < 2; i++ {
		if err := md.refreshModules(0); err != nil {
			t.Fatal(err)
		}
		p, err := md.GetProxy("manager")
		if err != nil {
			t.Fatal(err)
		}
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/manager/test", nil)
		p.Handle(c)
		c.Writer.WriteHeaderNow()
		if recorder.Code != http.StatusNoContent {
			t.Fatalf("response = %d", recorder.Code)
		}
		watcher.endpoints[0].ExpiresAt = watcher.endpoints[0].ExpiresAt.Add(time.Minute)
	}
	if opened.Load() != 1 {
		t.Fatalf("renewal opened %d connections, want 1", opened.Load())
	}
	watcher.endpoints = nil
	if err := md.refreshModules(0); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("withdrawn endpoint kept its idle HTTP connection")
	}
}

func TestLeaseRenewalUsesEndpointIdentityAndOriginalDeadlines(t *testing.T) {
	now := time.Now()
	a := models.ModuleRoutingEndpoint{ModuleName: "meta", EndpointID: "a", URL: "http://a", ExpiresAt: now.Add(time.Minute)}
	b := models.ModuleRoutingEndpoint{ModuleName: "meta", EndpointID: "b", URL: "http://b", ExpiresAt: now.Add(time.Minute)}
	watcher := &staticModuleLister{revision: 1}
	md := NewModuleDiscovery(watcher)
	defer md.Stop()
	md.now = func() time.Time { return now }
	apply := func(endpoints ...models.ModuleRoutingEndpoint) {
		t.Helper()
		watcher.endpoints = endpoints
		if err := md.refreshModules(0); err != nil {
			t.Fatal(err)
		}
	}
	want := func(url string) {
		t.Helper()
		p, err := md.GetProxy("meta")
		if err != nil {
			t.Fatal(err)
		}
		if p.GetTargetURL() != url {
			t.Fatalf("selected %s, want %s", p.GetTargetURL(), url)
		}
	}
	apply(b, a)
	want(a.URL)
	// The sorted round-robin order differs from the watch order.
	a.ExpiresAt = now.Add(time.Second)
	watcher.revision++
	apply(b, a)
	watcher.revision--
	if err := md.refreshModules(0); err == nil {
		t.Fatal("renewal did not advance revision")
	}
	watcher.revision++
	want(b.URL)
	now = a.ExpiresAt
	want(b.URL)
	// Same revision and size do not imply the same URL or watch order.
	a.ExpiresAt = now.Add(time.Minute)
	b.URL = "http://replacement"
	apply(b, a)
	want(a.URL)
	want(b.URL)
	apply(a, b)
	b.ExpiresAt = now.Add(time.Second)
	apply(a, b)
	now = b.ExpiresAt
	want(a.URL)
	want(a.URL)
	b.ExpiresAt = now.Add(time.Minute)
	apply(b)
	want(b.URL)
	if md.AlternateProxy("meta", b.URL) != nil {
		t.Fatal("withdrawn endpoint remained in the pool")
	}
}

func TestWithdrawalPreservesInFlightResponse(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
			fmt.Fprint(w, "complete")
		case <-r.Context().Done():
		}
	}))
	defer upstream.Close()
	defer close(release)
	watcher := &staticModuleLister{endpoints: []models.ModuleRoutingEndpoint{
		{ModuleName: "meta", EndpointID: "a", URL: upstream.URL, ExpiresAt: time.Now().Add(time.Minute)},
	}}
	md := NewModuleDiscovery(watcher)
	defer md.Stop()
	if err := md.refreshModules(0); err != nil {
		t.Fatal(err)
	}
	p, err := md.GetProxy("meta")
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/meta/test", nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Handle(c)
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not reach upstream")
	}
	watcher.endpoints = nil
	if err := md.refreshModules(0); err != nil {
		t.Fatal(err)
	}
	if _, err := md.GetProxy("meta"); err == nil {
		t.Fatal("withdrawn endpoint accepted new request")
	}
	select {
	case release <- struct{}{}:
	case <-done:
		t.Fatal("request stopped on withdrawal")
	case <-time.After(3 * time.Second):
		t.Fatal("request was cancelled")
	}
	select {
	case <-done:
		if recorder.Body.String() != "complete" {
			t.Fatalf("response = %q", recorder.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request did not finish")
	}
}
