package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/addp/manager/docs"
	meta "github.com/addp/meta/docs"
	system "github.com/addp/system/docs"
)

func TestModuleDocuments(t *testing.T) {
	for name, spec := range map[string]struct{ instance, path string }{
		"manager": {docs.SwaggerInfomanager.InstanceName(), docs.SwaggerInfomanager.BasePath},
		"meta":    {meta.SwaggerInfometa.InstanceName(), meta.SwaggerInfometa.BasePath},
		"system":  {system.SwaggerInfosystem.InstanceName(), system.SwaggerInfosystem.BasePath},
	} {
		if spec.instance != name || spec.path != "/api/v1/"+name {
			t.Fatalf("unexpected %s document: %+v", name, spec)
		}
	}
}

func TestStartupFailureStopsClientsBeforeSystem(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sentinel := errors.New("bind failed")
	ready := make(chan struct{})
	stopped := make(chan struct{})
	runSystem := func(ctx context.Context, listening func()) error {
		listening()
		<-ctx.Done()
		select {
		case <-stopped:
		default:
			t.Error("System stopped before its clients")
		}
		return nil
	}
	err := serve(ctx, runSystem, map[string]func(context.Context) error{
		"meta": func(ctx context.Context) error {
			close(ready)
			<-ctx.Done()
			close(stopped)
			return nil
		},
		"manager": func(context.Context) error { <-ready; return sentinel },
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("lost startup error: %v", err)
	}
}

func TestSystemFailurePreventsClientStartup(t *testing.T) {
	sentinel := errors.New("installation missing")
	err := serve(context.Background(), func(context.Context, func()) error { return sentinel }, map[string]func(context.Context) error{
		"gateway": func(context.Context) error { t.Error("started gateway"); return nil },
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("lost System failure: %v", err)
	}
}
