// Package mapserver publishes Service-owned Mapfiles to the private renderer.
package mapserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	runtime "github.com/addp/common/engine/plugins/mapserver"
	"github.com/addp/common/models"
	"github.com/addp/service/internal/postgis"
	"github.com/addp/service/internal/wms"
)

var (
	ErrSource  = errors.New("unsupported MapServer spatial table")
	ErrPrivate = errors.New("MapServer must deny anonymous WMS")
	aliasName  = regexp.MustCompile(`^addp-[a-f0-9]{32}$`)
	identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
)

type Source struct {
	Schema, Table, Geometry, Key, Kind string
	SRID, EPSG                         int
	Extent                             wms.Extent
}

// SpatialSource uses Meta's canonical PostgreSQL facts, never the WMS request.
func SpatialSource(schema, table string, spatial *datatype.SpatialInfo, facts *datatype.TableInfo) (Source, error) {
	if spatial == nil || spatial.Extent == nil || facts == nil || len(facts.PrimaryKey) != 1 {
		return Source{}, ErrSource
	}
	primary := spatial.PrimaryGeometry()
	if primary == nil || primary.SRID == nil || *primary.SRID <= 0 {
		return Source{}, ErrSource
	}
	epsgText, ok := strings.CutPrefix(primary.CRSRef, "EPSG:")
	epsg, err := strconv.Atoi(epsgText)
	if !ok || err != nil || epsg <= 0 {
		return Source{}, ErrSource
	}
	key := facts.PrimaryKey[0]
	keyOK, geometryOK := false, false
	for _, field := range facts.Fields {
		keyOK = keyOK || field.Name == key && (field.Type == datatype.FieldTypeInt || field.Type == datatype.FieldTypeBigInt)
		geometryOK = geometryOK || field.Name == primary.Name && field.Type == datatype.FieldTypeGeometry
	}
	if !keyOK || !geometryOK {
		return Source{}, ErrSource
	}
	for _, name := range []string{schema, table, primary.Name, key} {
		if !identifier.MatchString(name) {
			return Source{}, ErrSource
		}
	}
	var kind string
	switch strings.ToUpper(primary.GeometryType) {
	case "POINT", "MULTIPOINT":
		kind = "POINT"
	case "LINESTRING", "MULTILINESTRING":
		kind = "LINE"
	case "POLYGON", "MULTIPOLYGON":
		kind = "POLYGON"
	default:
		return Source{}, ErrSource
	}
	bounds := *spatial.Extent
	// A spatial extent with a single coordinate along an axis needs a viewport.
	for axis := 0; axis < 2; axis++ {
		if bounds[axis] == bounds[axis+2] {
			padding := math.Max(0.000001, math.Abs(bounds[axis])*0.000001)
			bounds[axis], bounds[axis+2] = bounds[axis]-padding, bounds[axis+2]+padding
		}
	}
	if epsg == 4326 {
		bounds[0], bounds[1] = max(bounds[0], -180), max(bounds[1], -90)
		bounds[2], bounds[3] = min(bounds[2], 180), min(bounds[3], 90)
	}
	extent := wms.Extent{MinX: bounds[0], MinY: bounds[1], MaxX: bounds[2], MaxY: bounds[3]}
	if !extent.Valid() {
		return Source{}, ErrSource
	}
	return Source{Schema: schema, Table: table, Geometry: primary.Name, Key: key, Kind: kind,
		EPSG: epsg, SRID: *primary.SRID, Extent: extent}, nil
}

type Publication struct {
	Directory, Alias string
	DatabaseURL      *url.URL
	BindSource       func(context.Context) (Source, error)
	EnsureRead       func(context.Context, runtime.Connection) error
}

// ConnectionURL derives the endpoint from the registered source. A deployment
// may translate host loopback for a colocated container.
func ConnectionURL(source *models.Engine, reader, loopbackHost string) (*url.URL, error) {
	info := plugin.ConnectionInfo(source.ConnectionInfo)
	parts := plugin.ParseDriverConnInfo(info, 5432, "")
	if err := parts.Require("PostgreSQL", "host", "database"); err != nil {
		return nil, ErrSource
	}
	host := parts.Host
	if host == "localhost" || net.ParseIP(host).IsLoopback() {
		if loopbackHost == "" {
			return nil, ErrSource
		}
		host = loopbackHost
	}
	sslMode := plugin.GetString(info, "sslmode")
	if sslMode == "" {
		sslMode = "disable"
	}
	query := url.Values{"sslmode": {sslMode}, "connect_timeout": {"5"}, "options": {"-c default_transaction_read_only=on -c statement_timeout=15000"}}
	return &url.URL{Scheme: "postgresql", User: url.User(reader), Host: net.JoinHostPort(host, strconv.Itoa(parts.Port)),
		Path: "/" + parts.Database, RawQuery: strings.ReplaceAll(query.Encode(), "+", "%20")}, nil
}

func (p Publication) Publish(ctx context.Context, info plugin.ConnectionInfo) error {
	connection, err := runtime.NewConnection(info)
	if err != nil {
		return err
	}
	source, err := p.BindSource(ctx)
	if err != nil {
		return err
	}
	if err := connection.Check(ctx); err != nil {
		return err
	}
	probe := wms.MapView{SRS: "EPSG:4326", Bounds: [4]float64{-1, -1, 1, 1}, Width: 1, Height: 1}
	for _, query := range []url.Values{capabilitiesQuery, probe.Parameters(p.Alias)} {
		response, err := p.request(ctx, connection, query, false)
		if err != nil {
			return err
		}
		response.Body.Close()
		if response.StatusCode != http.StatusUnauthorized {
			return ErrPrivate
		}
	}
	if err := p.EnsureRead(ctx, connection); err != nil {
		return errors.Join(postgis.ErrDelegation, err)
	}
	if err := p.writeMapfile(connection, source); err != nil {
		return err
	}
	capabilities, err := p.capabilities(ctx, connection)
	if err != nil {
		return err
	}
	box := capabilities.Bounds[0]
	_, err = p.getMap(ctx, connection, wms.MapView{
		SRS: box.SRS, Bounds: [4]float64{box.MinX, box.MinY, box.MaxX, box.MaxY}, Width: 256, Height: 256,
	})
	return err
}

var capabilitiesQuery = url.Values{"SERVICE": {"WMS"}, "VERSION": {"1.1.1"}, "REQUEST": {"GetCapabilities"}}

func (p Publication) request(ctx context.Context, connection runtime.Connection, query url.Values, authenticated bool) (*http.Response, error) {
	if !aliasName.MatchString(p.Alias) {
		return nil, ErrSource
	}
	return connection.Get(ctx, "/wms/"+p.Alias, query, authenticated)
}

func (p Publication) MapCapabilities(ctx context.Context, info plugin.ConnectionInfo) (wms.Capabilities, error) {
	connection, err := runtime.NewConnection(info)
	if err != nil {
		return wms.Capabilities{}, err
	}
	return p.capabilities(ctx, connection)
}

func (p Publication) capabilities(ctx context.Context, connection runtime.Connection) (wms.Capabilities, error) {
	response, err := p.request(ctx, connection, capabilitiesQuery, true)
	if err != nil {
		return wms.Capabilities{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return wms.Capabilities{}, wms.ErrResponse
	}
	return wms.DecodeCapabilities(io.LimitReader(response.Body, 4<<20), p.Alias, true)
}

func (p Publication) GetMap(ctx context.Context, info plugin.ConnectionInfo, view wms.MapView) ([]byte, error) {
	connection, err := runtime.NewConnection(info)
	if err != nil {
		return nil, err
	}
	caps, err := p.capabilities(ctx, connection)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(caps.Bounds, func(bounds wms.CRSBounds) bool { return bounds.SRS == view.SRS }) {
		return nil, wms.ErrView
	}
	return p.getMap(ctx, connection, view)
}

func (p Publication) getMap(ctx context.Context, connection runtime.Connection, view wms.MapView) ([]byte, error) {
	response, err := p.request(ctx, connection, view.Parameters(p.Alias), true)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	return wms.ReadPNG(response, view)
}

func (p Publication) writeMapfile(connection runtime.Connection, source Source) error {
	file, err := os.CreateTemp(p.Directory, ".mapfile-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	// MapServer quotes the validated field names in SQL and uses the FROM clause as written.
	data := fmt.Sprintf(`%s FROM %q.%q USING UNIQUE %s USING SRID=%d`, source.Geometry, source.Schema, source.Table, source.Key, source.SRID)
	err = mapfile.Execute(file, struct {
		Source
		Alias, Database, Data, OnlineResource string
	}{source, p.Alias, p.DatabaseURL.String(), data, connection.Base + "/wms/" + p.Alias})
	if err != nil {
		return err
	}
	if err := file.Chmod(0644); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(p.Directory, p.Alias+".map"))
}

var mapfile = template.Must(template.New("mapfile").Funcs(template.FuncMap{"quote": strconv.Quote}).Parse(`MAP
  NAME "addp"
  SIZE 256 256
  EXTENT {{.Extent.MinX}} {{.Extent.MinY}} {{.Extent.MaxX}} {{.Extent.MaxY}}
  UNITS {{if eq .EPSG 4326}}DD{{else}}METERS{{end}}
  IMAGETYPE "png"
  SYMBOL
    NAME "dot"
    TYPE ELLIPSE
    POINTS 1 1 END
    FILLED TRUE
  END
  PROJECTION
    "init=epsg:{{.EPSG}}"
  END
  WEB
    METADATA
      "wms_title" "ADDP"
      "wms_onlineresource" {{quote .OnlineResource}}
      "wms_srs" "EPSG:4326 EPSG:3857"
      "wms_enable_request" "GetCapabilities GetMap"
    END
  END
  LAYER
    NAME {{quote .Alias}}
    TYPE {{.Kind}}
    STATUS ON
    EXTENT {{.Extent.MinX}} {{.Extent.MinY}} {{.Extent.MaxX}} {{.Extent.MaxY}}
    CONNECTIONTYPE POSTGIS
    CONNECTION {{quote .Database}}
    DATA {{quote .Data}}
    PROJECTION
      "init=epsg:{{.EPSG}}"
    END
    METADATA
      "wms_title" {{quote .Alias}}
      "wms_srs" "EPSG:4326 EPSG:3857"
    END
    CLASS
      STYLE
        {{if eq .Kind "POINT"}}SYMBOL "dot"
        SIZE 7
        {{else if eq .Kind "LINE"}}WIDTH 2
        {{else}}OUTLINECOLOR 56 111 168
        {{end}}COLOR 36 114 180
      END
    END
  END
END
`))
