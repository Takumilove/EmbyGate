package backend

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestWriteJSONContentLengthAndGzip(t *testing.T) {
	largeItems := make([]map[string]any, 0, 20)
	for i := 0; i < 20; i++ {
		largeItems = append(largeItems, map[string]any{
			"Id":       "item-" + strconv.Itoa(i),
			"Name":     "测试影片标题示例用于验证 gzip 压缩与精确 Content-Length 响应头",
			"Overview": strings.Repeat("这是一段足够长的简介文本用于触发 JSON gzip 压缩。", 4),
		})
	}

	app := &App{}
	handler := app.jsonResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/large":
			writeJSON(w, http.StatusOK, map[string]any{"Items": largeItems})
		case "/small":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		case "/vary":
			w.Header().Add("Vary", "Origin")
			writeJSON(w, http.StatusOK, map[string]any{"Items": largeItems})
		default:
			http.NotFound(w, r)
		}
	}))

	t.Run("大响应在支持gzip时压缩并返回准确Content-Length", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/large", nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
			t.Fatalf("Content-Encoding = %q, want gzip", got)
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(rec.Body.Len()) {
			t.Fatalf("Content-Length = %q, want %d", got, rec.Body.Len())
		}
		if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
			t.Fatalf("Vary = %q, want Accept-Encoding", rec.Header().Get("Vary"))
		}

		gr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
		if err != nil {
			t.Fatalf("gzip.NewReader failed: %v", err)
		}
		defer gr.Close()
		plain, err := io.ReadAll(gr)
		if err != nil {
			t.Fatalf("read gzip body failed: %v", err)
		}
		if !strings.Contains(string(plain), "item-19") {
			t.Fatalf("decompressed body missing expected item: %q", string(plain))
		}
	})

	t.Run("未支持gzip或q=0时返回明文并带Content-Length", func(t *testing.T) {
		for _, enc := range []string{"", "br, deflate", "gzip;q=0"} {
			req := httptest.NewRequest(http.MethodGet, "/large", nil)
			if enc != "" {
				req.Header.Set("Accept-Encoding", enc)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if got := rec.Header().Get("Content-Encoding"); got != "" {
				t.Fatalf("Accept-Encoding=%q: Content-Encoding = %q, want empty", enc, got)
			}
			if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(rec.Body.Len()) {
				t.Fatalf("Accept-Encoding=%q: Content-Length = %q, want %d", enc, got, rec.Body.Len())
			}
		}
	})

	t.Run("小响应不压缩但返回准确Content-Length", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/small", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if got := rec.Header().Get("Content-Encoding"); got != "" {
			t.Fatalf("Content-Encoding = %q, want empty", got)
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(rec.Body.Len()) {
			t.Fatalf("Content-Length = %q, want %d", got, rec.Body.Len())
		}
	})

	t.Run("追加Vary不覆盖已有Origin", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/vary", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		vary := strings.Join(rec.Header().Values("Vary"), ", ")
		if !strings.Contains(vary, "Origin") || !strings.Contains(vary, "Accept-Encoding") {
			t.Fatalf("Vary = %q, want both Origin and Accept-Encoding", vary)
		}
	})

	t.Run("HEAD请求返回明文Content-Length且不写入响应体", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodHead, "/large", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if got := rec.Header().Get("Content-Encoding"); got != "" {
			t.Fatalf("Content-Encoding = %q, want empty", got)
		}
		if got := rec.Header().Get("Content-Length"); got == "" || got == "0" {
			t.Fatalf("Content-Length = %q, want positive length", got)
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("HEAD body len = %d, want 0", rec.Body.Len())
		}
	})
}

func TestRequestAcceptsGzip(t *testing.T) {
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{"gzip", true},
		{"GZIP, deflate", true},
		{"br, deflate", false},
		{"gzip;q=0", false},
		{"gzip; q=0.0, deflate", false},
		{"gzip;q=0.5", true},
		{"gzip;q=0, gzip;q=0.8", true},
	}
	for _, tc := range cases {
		if got := requestAcceptsGzip(tc.header); got != tc.want {
			t.Errorf("requestAcceptsGzip(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}
