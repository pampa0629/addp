package modulelifecycle

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

// StartHTTP takes ownership of listener. A failed server cancels its module.
// Call the returned function on cancellation, before releasing dependencies.
func StartHTTP(listener net.Listener, handler http.Handler, stop context.CancelFunc) func() error {
	server := &http.Server{Handler: handler}
	done := make(chan error, 1)
	go func() {
		done <- server.Serve(listener)
		stop()
	}()
	return func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := server.Shutdown(ctx)
		if err != nil {
			_ = server.Close()
		}
		if serveErr := <-done; !errors.Is(serveErr, http.ErrServerClosed) {
			return serveErr
		}
		return err
	}
}
