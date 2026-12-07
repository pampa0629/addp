package wms

import (
	"bytes"
	"errors"
	"image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

var ErrView = errors.New("unsupported WMS view")

// MapView is the supported WMS 1.1.1 viewport for a single published map.
type MapView struct {
	SRS    string
	Bounds [4]float64
	Width  int
	Height int
}

func (view MapView) Valid() bool {
	return view.Width >= 1 && view.Height >= 1 && view.Width <= 2048 && view.Height <= 2048 &&
		(Extent{view.Bounds[0], view.Bounds[1], view.Bounds[2], view.Bounds[3]}).Valid()
}

func (view MapView) Parameters(layer string) url.Values {
	var bounds [4]string
	for index, value := range view.Bounds {
		bounds[index] = strconv.FormatFloat(value, 'g', -1, 64)
	}
	return url.Values{
		"SERVICE": {"WMS"},
		"VERSION": {"1.1.1"},
		"REQUEST": {"GetMap"},
		"LAYERS":  {layer},
		"STYLES":  {""},
		"FORMAT":  {"image/png"},
		"SRS":     {view.SRS},
		"BBOX":    {strings.Join(bounds[:], ",")},
		"WIDTH":   {strconv.Itoa(view.Width)},
		"HEIGHT":  {strconv.Itoa(view.Height)},
	}
}

func ReadPNG(response *http.Response, view MapView) ([]byte, error) {
	contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if response.StatusCode != http.StatusOK || contentType != "image/png" {
		return nil, ErrResponse
	}
	const maxImage = 24 << 20
	image, err := io.ReadAll(io.LimitReader(response.Body, maxImage+1))
	if err != nil || len(image) > maxImage {
		return nil, ErrResponse
	}
	header, err := png.DecodeConfig(bytes.NewReader(image))
	if err != nil || header.Width != view.Width || header.Height != view.Height {
		return nil, ErrResponse
	}
	return image, nil
}
