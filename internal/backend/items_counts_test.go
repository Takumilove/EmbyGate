package backend

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHandleItemsCountsAggregatesUpstreams(t *testing.T) {
	upstreamA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/Users/AuthenticateByName":
			_ = json.NewEncoder(w).Encode(map[string]any{"AccessToken": "tok-a", "User": map[string]any{"Id": "user-a"}})
		case r.Method == http.MethodGet && r.URL.Path == "/Items/Counts":
			if got := r.URL.Query().Get("UserId"); got != "user-a" {
				t.Errorf("upstreamA UserId = %q, want user-a", got)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"MovieCount":  10,
				"SeriesCount": 3,
				"ItemCount":   13,
				"GameCount":   2,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstreamA.Close()

	upstreamB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/Users/AuthenticateByName":
			_ = json.NewEncoder(w).Encode(map[string]any{"AccessToken": "tok-b", "User": map[string]any{"Id": "user-b"}})
		case r.Method == http.MethodGet && r.URL.Path == "/Items/Counts":
			if got := r.URL.Query().Get("UserId"); got != "user-b" {
				t.Errorf("upstreamB UserId = %q, want user-b", got)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"MovieCount":   5,
				"EpisodeCount": 40,
				"ItemCount":    45,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstreamB.Close()

	config := fmt.Sprintf("server:\n  port: 8096\n  name: \"Test Server\"\n  id: \"server-1\"\n\nadmin:\n  username: \"admin\"\n  password: \"secret\"\n\nplayback:\n  mode: \"proxy\"\n\ntimeouts:\n  api: 30000\n  global: 15000\n  login: 10000\n  healthCheck: 10000\n  healthInterval: 60000\n\nproxies: []\nupstream:\n  - name: \"A\"\n    url: %q\n    username: \"u1\"\n    password: \"p1\"\n  - name: \"B\"\n    url: %q\n    username: \"u2\"\n    password: \"p2\"\n", upstreamA.URL, upstreamB.URL)

	withTempAppConfig(t, config, func(app *App, handler http.Handler) {
		token := loginToken(t, handler, "secret")

		for _, path := range []string{"/emby/Items/Counts?userId=virtual-user", "/emby/items/counts", "/emby/Users/virtual-user/Items/Counts"} {
			rr := doJSONRequest(t, handler, http.MethodGet, path, nil, token)
			if rr.Code != http.StatusOK {
				t.Fatalf("%s: status = %d, body = %s", path, rr.Code, rr.Body.String())
			}
			var got map[string]int
			if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
				t.Fatalf("%s: decode failed: %v", path, err)
			}
			if got["MovieCount"] != 15 || got["SeriesCount"] != 3 || got["EpisodeCount"] != 40 || got["ItemCount"] != 58 || got["GameCount"] != 2 {
				t.Fatalf("%s: unexpected counts = %#v", path, got)
			}
			if _, hasBoxSet := got["BoxSetCount"]; !hasBoxSet {
				t.Fatalf("%s: expected default BoxSetCount key present in %#v", path, got)
			}
		}
	})
}

func TestHandleItemsCountsNoUpstreamsReturnsZeros(t *testing.T) {
	withTempApp(t, func(app *App, handler http.Handler) {
		token := loginToken(t, handler, "secret")
		rr := doJSONRequest(t, handler, http.MethodGet, "/emby/Items/Counts", nil, token)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
		}
		var got map[string]int
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode failed: %v", err)
		}
		if got["MovieCount"] != 0 || got["ItemCount"] != 0 {
			t.Fatalf("unexpected counts = %#v", got)
		}
	})
}
