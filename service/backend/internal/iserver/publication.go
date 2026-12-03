// Package iserver manages WMS objects owned by a recorded Service publication.
package iserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/supermap_iserver"
)

const (
	providerType  = "com.supermap.services.providers.UGCMapProvider"
	componentType = "com.supermap.services.components.impl.MapImpl"
	wmsInterface  = "wms111"
)

var (
	remoteName        = regexp.MustCompile("^addp-[a-f0-9]{32}$")
	ErrConfiguration  = errors.New("invalid iServer map publication")
	ErrUpstream       = errors.New("iServer map operation failed")
	ErrRemoteConflict = errors.New("iServer object does not match the recorded publication")
)

// Publication is a stable remote binding. The caller must persist Name before
// any remote write. On interruption the caller can resume using the same binding.
type Publication struct {
	Name      string
	Workspace string
	Map       string
}

type mapProvider struct {
	Name    string `json:"name"`
	Alias   string `json:"alias"`
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
	Config  struct {
		Workspace     string `json:"workspacePath"`
		Maps          string `json:"maps"`
		CacheDisabled bool   `json:"cacheDisabled"`
	} `json:"config"`
}

type mapComponent struct {
	Name               string         `json:"name"`
	Alias              string         `json:"alias"`
	Type               string         `json:"type"`
	Enabled            bool           `json:"enabled"`
	Providers          string         `json:"providers"`
	Interfaces         string         `json:"interfaceNames"`
	DisabledInterfaces string         `json:"disabledInterfaceNames"`
	Config             map[string]any `json:"config"`
}

type accessSetting struct {
	Type      string   `json:"type"`
	Permitted []string `json:"permittedRoles"`
	Denied    []string `json:"deniedRoles"`
}

func (p Publication) valid() bool {
	return remoteName.MatchString(p.Name) && strings.HasPrefix(p.Workspace, "/") &&
		path.Clean(p.Workspace) == p.Workspace && strings.EqualFold(path.Ext(p.Workspace), ".smwu") &&
		ValidMapName(p.Map) && !strings.ContainsAny(p.Workspace, "\x00\r\n")
}

// ValidMapName accepts a single, literal workspace map identifier.
func ValidMapName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && name != "." && name != ".." &&
		!strings.ContainsAny(name, ",;:/\\%\x00\r\n")
}

// Publish creates or resumes a WMS for one map. The component stays disabled
// until the instance ACL contains exactly the configured role.
func (p Publication) Publish(ctx context.Context, connection plugin.ConnectionInfo) error {
	if !p.valid() {
		return ErrConfiguration
	}
	return supermap_iserver.WithSession(ctx, connection, func(client *http.Client, base string) error {
		providers := base + "/manager/providers"
		components := base + "/manager/components"
		providerURL := providers + "/" + p.Name + ".rjson"
		componentURL := components + "/" + p.Name + ".rjson"
		provider := mapProvider{Name: p.Name, Alias: p.Name, Type: providerType, Enabled: true}
		provider.Config.Workspace, provider.Config.Maps, provider.Config.CacheDisabled = p.Workspace, p.Map, true
		wms := mapComponent{Name: p.Name, Alias: p.Name, Type: componentType, Providers: p.Name, Interfaces: wmsInterface, DisabledInterfaces: wmsInterface, Config: map[string]any{}}

		var actual mapProvider
		if err := readOrCreate(ctx, client, providerURL, providers+".rjson", p.Name, provider, &actual); err != nil {
			return fmt.Errorf("iServer map provider: %w", err)
		}
		if actual.Name != p.Name || actual.Type != providerType || !actual.Enabled ||
			actual.Config.Workspace != p.Workspace || actual.Config.Maps != p.Map {
			return ErrRemoteConflict
		}

		var component mapComponent
		if err := readOrCreate(ctx, client, componentURL, components+".rjson", p.Name, wms, &component); err != nil {
			return fmt.Errorf("iServer WMS component: %w", err)
		}
		if component.Name != p.Name || component.Type != componentType || component.Providers != p.Name || component.Interfaces != wmsInterface {
			return ErrRemoteConflict
		}

		role := connection["publication_role"].(string)
		aclURL := base + "/manager/instances/" + p.Name + "/" + wmsInterface + "/authorizesetting.rjson"
		setting := accessSetting{Type: "PRIVATE", Permitted: []string{role}, Denied: []string{}}
		var acl accessSetting
		if _, err := managerRequest(ctx, client, http.MethodGet, aclURL, nil, &acl); err != nil {
			return fmt.Errorf("iServer WMS ACL: %w", err)
		}
		allowed := func() bool {
			return acl.Type == "PRIVATE" && len(acl.Permitted) == 1 && acl.Permitted[0] == role && len(acl.Denied) == 0
		}
		if component.Enabled {
			if !allowed() || component.DisabledInterfaces != "" {
				return ErrRemoteConflict
			}
			return p.waitForWMS(ctx, client, base)
		}
		if component.DisabledInterfaces != wmsInterface {
			return ErrRemoteConflict
		}
		if !allowed() {
			if _, err := managerRequest(ctx, client, http.MethodPut, aclURL, setting, nil); err != nil {
				return err
			}
			acl = accessSetting{}
			if _, err := managerRequest(ctx, client, http.MethodGet, aclURL, nil, &acl); err != nil {
				return err
			}
			if !allowed() {
				return ErrRemoteConflict
			}
		}
		component.Enabled, component.DisabledInterfaces = true, ""
		if _, err := managerRequest(ctx, client, http.MethodPut, componentURL, component, nil); err != nil {
			return err
		}
		return p.waitForWMS(ctx, client, base)
	})
}

// iServer can respond 201 before the newly created object is visible to GET.
// Only observe that known transition. A write with an unknown result is resumed
// by the caller with the stored binding.
func readOrCreate[T any](ctx context.Context, client *http.Client, resourceURL, createURL, name string, requested T, actual *T) error {
	status, err := managerRequest(ctx, client, http.MethodGet, resourceURL, nil, actual)
	if status != http.StatusNotFound && status != http.StatusUnauthorized {
		return err
	}
	if status == http.StatusUnauthorized {
		// iServer 2026u1 also returns 401 for a missing management object.
		// Check the authenticated collection before creating a new one.
		var rows []struct {
			Name string `json:"name"`
		}
		if _, listErr := managerRequest(ctx, client, http.MethodGet, createURL, nil, &rows); listErr != nil {
			return listErr
		}
		for _, row := range rows {
			if row.Name == name {
				return ErrRemoteConflict
			}
		}
	}
	if _, err = managerRequest(ctx, client, http.MethodPost, createURL, requested, nil); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		status, err = managerRequest(ctx, client, http.MethodGet, resourceURL, nil, actual)
		if status != http.StatusNotFound && status != http.StatusUnauthorized {
			return err
		}
		select {
		case <-ctx.Done():
			return ErrUpstream
		case <-tick.C:
		}
	}
}

func managerRequest(ctx context.Context, client *http.Client, method, endpoint string, body, result any) (int, error) {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, payload)
	if err != nil {
		return 0, ErrUpstream
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, ErrUpstream
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("%w: management %s returned HTTP %d", ErrUpstream, method, res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 || !json.Valid(raw) {
		return res.StatusCode, fmt.Errorf("%w: invalid management %s response (HTTP %d, %d bytes)", ErrUpstream, method, res.StatusCode, len(raw))
	}
	var outcome struct {
		Succeed *bool `json:"succeed"`
	}
	if raw = bytes.TrimSpace(raw); len(raw) > 0 && raw[0] == '{' {
		if json.Unmarshal(raw, &outcome) != nil || (outcome.Succeed != nil && !*outcome.Succeed) {
			return res.StatusCode, ErrUpstream
		}
	}
	if result != nil && json.Unmarshal(raw, result) != nil {
		return res.StatusCode, ErrUpstream
	}
	return res.StatusCode, nil
}
