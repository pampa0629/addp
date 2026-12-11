package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/addp/common/format/plugins/csv"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/common/engine/plugin"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/manager/internal/preview"
	"github.com/gin-gonic/gin"
)

func TestPreviewTimeoutErrorsExposeOnlyTheSafeStage(t *testing.T) {
	for _, lang := range []string{"zh-cn", "en"} {
		for _, tc := range []struct {
			err  error
			code string
		}{
			{context.DeadlineExceeded, "preview_timeout"},
			{plugin.NewQueryError(plugin.QueryErrorCodeConnectionAcquisitionTimeout, context.DeadlineExceeded), "preview_connection_acquisition_timeout"},
			{plugin.NewQueryError(plugin.QueryErrorCodeSQLExecutionTimeout, context.DeadlineExceeded), "preview_sql_execution_timeout"},
		} {
			router := gin.New()
			router.Use(commoni18n.I18nMiddleware())
			router.GET("/preview", func(c *gin.Context) {
				if !writePreviewTimeout(c, errors.Join(tc.err, errors.New("private SQL"))) {
					t.Fatal("timeout was not handled")
				}
			})
			request := httptest.NewRequest("GET", "/preview", nil)
			request.Header.Set("Accept-Language", lang)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, request)
			body := w.Body.String()
			if w.Code != 504 || !strings.Contains(body, `"error_code":"`+tc.code+`"`) || strings.Contains(body, "private SQL") || strings.Contains(body, "manager.error.") {
				t.Fatalf("invalid timeout response: %d %s", w.Code, body)
			}
		}
	}
}

func TestPreviewSourceErrorsPauseWithoutPublishingPrivateFacts(t *testing.T) {
	for _, lang := range []string{"zh-cn", "en"} {
		for _, tc := range []struct {
			err    error
			status int
			code   string
		}{
			{preview.ErrPreviewSourceRefreshRequired, 409, "preview_source_refresh_required"},
			{preview.ErrPreviewSourceUnavailable, 503, "preview_source_unavailable"},
			{preview.ErrPreviewSDXDatasetUnsupported, 422, "preview_sdx_dataset_unsupported"},
			{preview.ErrPreviewSDXReadOnlyRequired, 422, "preview_sdx_read_only_required"},
		} {
			router := gin.New()
			router.Use(commoni18n.I18nMiddleware())
			router.GET("/preview", func(c *gin.Context) {
				if !writePreviewSourceError(c, errors.Join(tc.err, errors.New("private-storage-path"))) {
					t.Fatal("source error not handled")
				}
			})
			w := httptest.NewRecorder()
			request := httptest.NewRequest("GET", "/preview", nil)
			request.Header.Set("Accept-Language", lang)
			router.ServeHTTP(w, request)
			body := w.Body.String()
			if w.Code != tc.status || !strings.Contains(body, `"error_code":"`+tc.code+`"`) || strings.Contains(body, "private-storage-path") || strings.Contains(body, `"rows"`) || strings.Contains(body, "manager.error.") {
				t.Fatalf("invalid source error: %d %s", w.Code, body)
			}
			if tc.status == 409 && !strings.Contains(body, map[string]string{"zh-cn": "刷新元数据", "en": "Refresh metadata"}[lang]) {
				t.Fatalf("missing localized refresh instruction: %s", body)
			}
		}
	}
}

func TestDelimitedPreviewReturnsOnlyLocalizedColumnPositions(t *testing.T) {
	for _, tc := range []struct {
		name         string
		provider     *csv.Plugin
		data, zh, en string
		first        int
	}{
		{"empty", csv.NewPlugin(nil), "private_name,,also_private\n1,2,3\n", "第 2 列的表头为空。", "Column 2 has an empty header.", 0},
		{"duplicate", csv.NewTSVPlugin(nil), "private_name\tprivate_name\n1\t2\n", "第 2 列与第 1 列的表头重名。", "Column 2 repeats the header in column 1.", 1},
	} {
		for _, lang := range []string{"en", "zh-cn"} {
			t.Run(tc.name+"/"+lang, func(t *testing.T) {
				router := gin.New()
				router.Use(commoni18n.I18nMiddleware())
				router.GET("/preview", func(c *gin.Context) {
					_, err := tc.provider.SampleTable(c.Request.Context(), strings.NewReader(tc.data), 0, 1, nil)
					if err == nil || !writePreviewSourceError(c, fmt.Errorf("private-storage-path: %w", err)) {
						t.Fatal("unhandled header")
					}
				})
				w := httptest.NewRecorder()
				r := httptest.NewRequest("GET", "/preview", nil)
				r.Header.Set("Accept-Language", lang)
				router.ServeHTTP(w, r)
				var response map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				want := tc.en
				if lang == "zh-cn" {
					want = tc.zh
				}
				if w.Code != 422 || response["error_code"] != "preview_delimited_header_invalid" || response["column"] != float64(2) || response["error"] != want || strings.Contains(w.Body.String(), "private") {
					t.Fatalf("status %d: %s", w.Code, w.Body)
				}
				first, ok := response["first_column"]
				if ok != (tc.first > 0) || ok && first != float64(tc.first) {
					t.Fatal(response)
				}
			})
		}
	}
}
