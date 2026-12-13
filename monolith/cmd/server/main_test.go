package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	asset "github.com/addp/asset/docs"
	catalog "github.com/addp/catalog/docs"
	develop "github.com/addp/develop/backend/docs"
	graph "github.com/addp/graph/docs"
	"github.com/addp/manager/docs"
	meta "github.com/addp/meta/docs"
	model "github.com/addp/model/docs"
	monitor "github.com/addp/monitor/docs"
	ontology "github.com/addp/ontology/docs"
	orchestrator "github.com/addp/orchestrator/docs"
	portal "github.com/addp/portal/docs"
	quality "github.com/addp/quality/docs"
	service "github.com/addp/service/docs"
	standard "github.com/addp/standard/docs"
	system "github.com/addp/system/docs"
	transfer "github.com/addp/transfer/docs"
	workbench "github.com/addp/workbench/docs"
)

func TestModuleDocuments(t *testing.T) {
	documents := map[string]struct{ instance, path string }{
		"asset":        {asset.SwaggerInfoasset.InstanceName(), asset.SwaggerInfoasset.BasePath},
		"catalog":      {catalog.SwaggerInfocatalog.InstanceName(), catalog.SwaggerInfocatalog.BasePath},
		"develop":      {develop.SwaggerInfodevelop.InstanceName(), develop.SwaggerInfodevelop.BasePath},
		"graph":        {graph.SwaggerInfograph.InstanceName(), graph.SwaggerInfograph.BasePath},
		"model":        {model.SwaggerInfomodel.InstanceName(), model.SwaggerInfomodel.BasePath},
		"monitor":      {monitor.SwaggerInfomonitor.InstanceName(), monitor.SwaggerInfomonitor.BasePath},
		"ontology":     {ontology.SwaggerInfoontology.InstanceName(), ontology.SwaggerInfoontology.BasePath},
		"orchestrator": {orchestrator.SwaggerInfoorchestrator.InstanceName(), orchestrator.SwaggerInfoorchestrator.BasePath},
		"portal":       {portal.SwaggerInfoportal.InstanceName(), portal.SwaggerInfoportal.BasePath},
		"quality":      {quality.SwaggerInfoquality.InstanceName(), quality.SwaggerInfoquality.BasePath},
		"service":      {service.SwaggerInfoservice.InstanceName(), service.SwaggerInfoservice.BasePath},
		"standard":     {standard.SwaggerInfostandard.InstanceName(), standard.SwaggerInfostandard.BasePath},
		"transfer":     {transfer.SwaggerInfotransfer.InstanceName(), transfer.SwaggerInfotransfer.BasePath},
		"workbench":    {workbench.SwaggerInfoworkbench.InstanceName(), workbench.SwaggerInfoworkbench.BasePath},

		"manager": {docs.SwaggerInfomanager.InstanceName(), docs.SwaggerInfomanager.BasePath},
		"meta":    {meta.SwaggerInfometa.InstanceName(), meta.SwaggerInfometa.BasePath},
		"system":  {system.SwaggerInfosystem.InstanceName(), system.SwaggerInfosystem.BasePath},
	}
	clients := modules()
	if len(clients) != len(documents) || clients["gateway"] == nil {
		t.Fatal("unexpected module set")
	}
	for name, spec := range documents {
		if name != "system" && clients[name] == nil {
			t.Errorf("missing module %s", name)
		}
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

// A lease failure cancels the Orchestrator runtime locally. After cleanup its
// Run returns nil, even though the process has not received a stop signal.
func TestOrchestratorLocalStopDrainsClientsBeforeSystem(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	drained := make(chan struct{})
	err := serve(ctx, func(ctx context.Context, listening func()) error {
		listening()
		<-ctx.Done()
		select {
		case <-drained:
		default:
			t.Error("System stopped before client cleanup")
		}
		return nil
	}, map[string]func(context.Context) error{
		"orchestrator": func(context.Context) error { return nil },
		"gateway": func(ctx context.Context) error {
			<-ctx.Done()
			close(drained)
			return nil
		},
	})
	if ctx.Err() != nil || err == nil || !strings.Contains(err.Error(), "orchestrator: module stopped unexpectedly") {
		t.Fatalf("local stop lost or misclassified: parent=%v err=%v", ctx.Err(), err)
	}
}
