package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientAddsAuthHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer token123" {
			t.Fatalf("unexpected authorization header: %s", got)
		}
		if got := r.Header.Get("X-org"); got != "org1" {
			t.Fatalf("unexpected x-org header: %s", got)
		}
		if got := r.Header.Get("User-Agent"); got != "ua/test" {
			t.Fatalf("unexpected user-agent header: %s", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer server.Close()

	c, err := New(server.URL, "token123", "org1", "ua/test", 5*time.Second, 0)
	if err != nil {
		t.Fatal(err)
	}

	if err := c.ValidateConnection(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestListEntitiesFollowsPagination(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/components" && r.URL.Query().Get("page") == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"values": []map[string]any{{"_id": "111111111111111111111111"}},
				"_links": map[string]any{"next": map[string]any{"href": server.URL + "/api/v2/components?page=2"}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"values": []map[string]any{{"_id": "222222222222222222222222"}},
			"_links": map[string]any{},
		})
	}))
	defer server.Close()

	c, err := New(server.URL, "token123", "", "ua/test", 5*time.Second, 0)
	if err != nil {
		t.Fatal(err)
	}

	items, err := c.ListEntities(context.Background(), "/api/v2/components", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
}
