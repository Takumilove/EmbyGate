package backend

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// jsonGzipMinSize 为启用 gzip 压缩的 JSON 响应最小体积（字节），小响应直接明文返回以避免额外开销。
const jsonGzipMinSize = 1024

var jsonGzipWriterPool = sync.Pool{
	New: func() any {
		return gzip.NewWriter(io.Discard)
	},
}

type jsonResponseWriter struct {
	http.ResponseWriter
	method     string
	acceptGzip bool
}

func (j *jsonResponseWriter) Flush() {
	if f, ok := j.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (j *jsonResponseWriter) Unwrap() http.ResponseWriter {
	return j.ResponseWriter
}

func (j *jsonResponseWriter) writeJSONBytes(status int, data []byte) {
	header := j.ResponseWriter.Header()
	header.Set("Content-Type", "application/json; charset=utf-8")
	if !statusAllowsBody(status) {
		header.Del("Content-Length")
		j.ResponseWriter.WriteHeader(status)
		return
	}

	// 仅对足够大且未编码的 JSON 响应按客户端 Accept-Encoding 启用 gzip 压缩，并写入精确 Content-Length
	if len(data) >= jsonGzipMinSize && header.Get("Content-Encoding") == "" {
		appendVaryHeader(header, "Accept-Encoding")
		if j.acceptGzip && j.method != http.MethodHead {
			if compressed, ok := compressGzip(data); ok && len(compressed) < len(data) {
				header.Set("Content-Encoding", "gzip")
				header.Set("Content-Length", strconv.Itoa(len(compressed)))
				j.ResponseWriter.WriteHeader(status)
				_, _ = j.ResponseWriter.Write(compressed)
				return
			}
		}
	}

	header.Set("Content-Length", strconv.Itoa(len(data)))
	j.ResponseWriter.WriteHeader(status)
	if j.method != http.MethodHead {
		_, _ = j.ResponseWriter.Write(data)
	}
}

// jsonResponseMiddleware 为 writeJSON 提供可选 gzip 压缩与精确 Content-Length 响应头；
// 非 writeJSON 路径（音视频流、图片、文件下载、直传代理）零缓冲原样透传。
func (a *App) jsonResponseMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jw := &jsonResponseWriter{
			ResponseWriter: w,
			method:         r.Method,
			acceptGzip:     requestAcceptsGzip(r.Header.Get("Accept-Encoding")),
		}
		next.ServeHTTP(jw, r)
	})
}

func statusAllowsBody(status int) bool {
	return status != http.StatusNoContent && status != http.StatusNotModified && !(status >= 100 && status < 200)
}

func compressGzip(data []byte) ([]byte, bool) {
	var buf bytes.Buffer
	gw := jsonGzipWriterPool.Get().(*gzip.Writer)
	gw.Reset(&buf)
	_, writeErr := gw.Write(data)
	closeErr := gw.Close()
	gw.Reset(io.Discard)
	jsonGzipWriterPool.Put(gw)
	if writeErr != nil || closeErr != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

func appendVaryHeader(header http.Header, value string) {
	for _, existing := range header.Values("Vary") {
		for _, part := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(part), value) {
				return
			}
		}
	}
	header.Add("Vary", value)
}

func requestAcceptsGzip(headerValue string) bool {
	if headerValue == "" {
		return false
	}
	for _, part := range strings.Split(headerValue, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		coding, params, hasParams := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		if !hasParams {
			return true
		}
		qZero := false
		for _, p := range strings.Split(params, ";") {
			k, v, ok := strings.Cut(p, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(k), "q") {
				continue
			}
			if q, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && q <= 0 {
				qZero = true
				break
			}
		}
		if !qZero {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		data = []byte(`{"message":"Failed to encode JSON response"}`)
		status = http.StatusInternalServerError
	}
	if jw, ok := w.(*jsonResponseWriter); ok {
		jw.writeJSONBytes(status, data)
		return
	}
	header := w.Header()
	header.Set("Content-Type", "application/json; charset=utf-8")
	if !statusAllowsBody(status) {
		header.Del("Content-Length")
		w.WriteHeader(status)
		return
	}
	header.Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func decodeJSONBody(r *http.Request, out any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(r.Body)
	return decoder.Decode(out)
}

func (a *App) handleSystemInfoPublic(w http.ResponseWriter, r *http.Request) {
	cfg := a.ConfigStore.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"LocalAddress":                         requestOrigin(r),
		"ServerName":                           cfg.Server.Name,
		"Version":                              "4.7.14.0",
		"ProductName":                          "Emby Server",
		"Id":                                   cfg.Server.ID,
		"StartupWizardCompleted":               true,
		"OperatingSystem":                      "Linux",
		"CanSelfRestart":                       false,
		"CanLaunchWebBrowser":                  false,
		"HasUpdateAvailable":                   false,
		"SupportsAutoRunAtStartup":             false,
		"HardwareAccelerationRequiresPremiere": false,
	})
}

func (a *App) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	cfg := a.ConfigStore.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"LocalAddress":                         requestOrigin(r),
		"WanAddress":                           "",
		"ServerName":                           cfg.Server.Name,
		"Version":                              "4.7.14.0",
		"ProductName":                          "Emby Server",
		"Id":                                   cfg.Server.ID,
		"StartupWizardCompleted":               true,
		"OperatingSystem":                      "Linux",
		"OperatingSystemDisplayName":           "Linux",
		"CanSelfRestart":                       false,
		"CanLaunchWebBrowser":                  false,
		"HasUpdateAvailable":                   false,
		"SupportsAutoRunAtStartup":             false,
		"SystemUpdateLevel":                    "Release",
		"HardwareAccelerationRequiresPremiere": false,
		"HasPendingRestart":                    false,
		"IsShuttingDown":                       false,
		"TranscodingTempPath":                  "/tmp",
		"LogPath":                              "/tmp",
		"InternalMetadataPath":                 "/tmp",
		"CachePath":                            "/tmp",
		"ProgramDataPath":                      "/tmp",
		"ItemsByNamePath":                      "/tmp",
	})
}

func (a *App) handleSystemEndpoint(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"IsLocal": false, "IsInNetwork": false})
}

func (a *App) handleSystemPing(w http.ResponseWriter, r *http.Request) {
	_, _ = w.Write([]byte("Emby Aggregator"))
}

func (a *App) handleRoot(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!DOCTYPE html><html lang="zh-CN"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>EmbyGate</title><style>body{font-family:sans-serif;background:#f8fafc;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0}.box{background:#fff;border:1px solid #e2e8f0;border-radius:12px;padding:2.5rem 3rem;text-align:center;max-width:400px}.icon{font-size:3rem;margin-bottom:1rem}.title{font-size:1.4rem;font-weight:700;color:#1e293b;margin-bottom:.5rem}.sub{color:#64748b;font-size:.95rem;margin-bottom:1.5rem}.btn{display:inline-block;background:#2563eb;color:#fff;padding:.6rem 1.4rem;border-radius:8px;text-decoration:none;font-weight:600;font-size:.9rem}</style></head><body><div class="box"><div class="icon">⛔</div><div class="title">此地址仅供 Emby 客户端使用</div><div class="sub">请将 Emby 客户端连接地址设置为本地址。<br>管理面板请访问 <code>/admin</code> 路径。</div><a class="btn" href="/admin">前往管理面板</a></div></body></html>`)
}
