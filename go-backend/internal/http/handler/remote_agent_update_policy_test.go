package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"go-backend/internal/auth"
	"go-backend/internal/http/middleware"
	"go-backend/internal/http/response"
)

func TestRemoteAgentUpdateRoutes(t *testing.T) {
	const key = "FLYX_DISABLE_REMOTE_AGENT_UPDATES"
	original, present := os.LookupEnv(key)
	t.Cleanup(func() {
		if present {
			_ = os.Setenv(key, original)
		} else {
			_ = os.Unsetenv(key)
		}
	})
	const secret = "policy-test-secret"
	admin, err := auth.GenerateToken(1, "admin", 0, secret)
	if err != nil {
		t.Fatal(err)
	}
	user, err := auth.GenerateToken(2, "user", 1, secret)
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{}
	mux := http.NewServeMux()
	h.Register(mux)
	router := middleware.JWT(middleware.AuthOptions{JWTSecret: secret})(mux)
	paths := []struct{ path, body string }{
		{"/api/v1/node/upgrade", `{"id":1,"version":"v1"}`},
		{"/api/v1/node/batch-upgrade", `{"ids":[1,2,3],"version":"v1"}`},
		{"/api/v1/node/rollback", `{"id":1}`},
	}
	call := func(path, body, token string) response.R {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var result response.R
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatalf("%s: %v: %s", path, err, rec.Body)
		}
		return result
	}
	cases := []struct {
		name, value     string
		unset, disabled bool
	}{
		{"default", "", true, false}, {"zero", "0", false, false}, {"false", " FaLsE ", false, false},
		{"one", "1", false, true}, {"true", "true", false, true}, {"empty", "", false, true}, {"invalid", "flase", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.unset {
				if err := os.Unsetenv(key); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Setenv(key, tc.value)
			}
			for _, p := range paths {
				for i := 0; i < 2; i++ {
					got := call(p.path, p.body, admin)
					if got.Code == 0 {
						t.Fatalf("%s falsely reported success: %+v", p.path, got)
					}
					if strings.Contains(got.Msg, key) != tc.disabled {
						t.Fatalf("%s: %+v", p.path, got)
					}
					if !tc.disabled && p.path == "/api/v1/node/batch-upgrade" {
						data, ok := got.Data.(map[string]interface{})
						if !ok {
							t.Fatalf("missing batch results: %+v", got)
						}
						results, ok := data["results"].([]interface{})
						if !ok || len(results) != 3 {
							t.Fatalf("batch results: %+v", data)
						}
						for _, item := range results {
							if item.(map[string]interface{})["success"] != false {
								t.Fatalf("offline success: %+v", item)
							}
						}
					}
				}
				if got := call(p.path, p.body, ""); got.Code != 401 {
					t.Fatalf("unauthenticated %s: %+v", p.path, got)
				}
				if got := call(p.path, p.body, user); got.Code != 403 {
					t.Fatalf("non-admin %s: %+v", p.path, got)
				}
			}
			// An unrelated, authenticated endpoint still runs its usual validation.
			if got := call("/api/v1/node/check-status", "not-json", admin); strings.Contains(got.Msg, key) {
				t.Fatalf("unrelated route blocked: %+v", got)
			}
		})
	}
}

func TestDisabledAgentUpgradeDoesNotResolveLatestOrDispatch(t *testing.T) {
	t.Setenv("FLYX_DISABLE_REMOTE_AGENT_UPDATES", "1")
	// A nil server and invalid body prove rejection occurs before parsing,
	// latest-release resolution, URL generation or command dispatch.
	h := &Handler{}
	for _, handler := range []http.HandlerFunc{h.nodeUpgrade, h.nodeBatchUpgrade, h.nodeRollback} {
		r := httptest.NewRecorder()
		handler(r, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)))
		var got response.R
		if err := json.Unmarshal(r.Body.Bytes(), &got); err != nil || got.Code == 0 || !strings.Contains(got.Msg, "FLYX_DISABLE_REMOTE_AGENT_UPDATES") {
			t.Fatalf("rejection: %+v, %v", got, err)
		}
	}
}
