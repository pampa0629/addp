package modulelifecycle

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestHTTPShutdown(t *testing.T) {
	for _, failed := range []bool{false, true} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(context.Background())
		shutdown := StartHTTP(listener, http.NotFoundHandler(), stop)
		if failed {
			listener.Close()
			select {
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
				t.Fatal("listener failure did not stop module")
			}
			if err := shutdown(); !errors.Is(err, net.ErrClosed) {
				t.Fatalf("lost listener failure: %v", err)
			}
		} else {
			stop()
			if err := shutdown(); err != nil {
				t.Fatal(err)
			}
			if err := listener.Close(); !errors.Is(err, net.ErrClosed) {
				t.Fatalf("listener still open: %v", err)
			}
		}
	}
}
