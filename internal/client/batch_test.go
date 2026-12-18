package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	c, err := New(server.URL, "token123", "", "ua/test", 5*time.Second, 0)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestBatchSendsRequestAndParsesResponse(t *testing.T) {
	var got map[string]interface{}
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v2/batch" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(`{
			"components": {
				"created": [{"id": "aaaaaaaaaaaaaaaaaaaaaaaa", "batchId": "app", "body": {"_id": "aaaaaaaaaaaaaaaaaaaaaaaa", "_version": 1, "name": "app"}}],
				"updated": [],
				"deleted": [{"id": "bbbbbbbbbbbbbbbbbbbbbbbb"}]
			},
			"references": {"created": [{"id": "cccccccccccccccccccccccc", "batchId": "app-db"}], "updated": [], "deleted": []}
		}`))
	})

	req := &BatchRequest{
		Options: &BatchOptions{RespondWithEntities: true},
		Components: &BatchOperations{
			Upsert: []BatchUpsert{{BatchID: "app", UniqueBy: []string{"name", "rootWorkspace"}, Body: map[string]interface{}{"name": "app"}}},
			Delete: []BatchDelete{{Match: map[string]interface{}{"rootWorkspace": "ws"}}},
		},
		References: &BatchOperations{
			Create: []BatchCreate{{BatchID: "app-db", Body: map[string]interface{}{"source": "app", "target": "db", "type": 4}}},
		},
	}
	resp, err := c.Batch(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}

	// Request shape: empty operation lists are omitted; options are sent.
	comps := got["components"].(map[string]interface{})
	if _, ok := comps["create"]; ok {
		t.Fatal("empty create list should be omitted")
	}
	if got["options"].(map[string]interface{})["respondWithEntities"] != true {
		t.Fatal("respondWithEntities not sent")
	}
	ups := comps["upsert"].([]interface{})[0].(map[string]interface{})
	if ups["batchId"] != "app" || len(ups["uniqueBy"].([]interface{})) != 2 {
		t.Fatalf("unexpected upsert payload: %v", ups)
	}

	item, created, err := resp.Components.FindUpserted("app")
	if err != nil || !created || item.ID != "aaaaaaaaaaaaaaaaaaaaaaaa" || item.Body["name"] != "app" {
		t.Fatalf("unexpected component result: %+v created=%v err=%v", item, created, err)
	}
	if len(resp.Components.Deleted) != 1 {
		t.Fatalf("expected 1 deleted component, got %d", len(resp.Components.Deleted))
	}
	if ref, _, err := resp.References.FindUpserted("app-db"); err != nil || ref.ID != "cccccccccccccccccccccccc" {
		t.Fatalf("unexpected reference result: %+v err=%v", ref, err)
	}
}

func TestBatchErrorReturnsAPIError(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"uniqueBy matched more than one component"}`))
	})
	_, err := c.Batch(context.Background(), &BatchRequest{})
	apiErr, ok := err.(*APIError)
	if !ok || apiErr.StatusCode != 400 {
		t.Fatalf("expected 400 APIError, got %v", err)
	}
}

// Response captured from a dry run against a sandbox workspace
// (POST /api/v2/batch/expand), with ids anonymised.
const expandFixture = `{"options":{"respondWithEntities":true},"components":{"delete":[],"create":[{"batchId":"app","body":{"name":"tf-dryrun-app","rootWorkspace":"wwwwwwwwwwwwwwwwwwwwwwww","typeId":"p1"}},{"batchId":"db","body":{"parent":"app","name":"tf-dryrun-db","rootWorkspace":"wwwwwwwwwwwwwwwwwwwwwwww","typeId":"p1"}}],"update":[]},"references":{"create":[{"batchId":"app-db","body":{"type":4,"source":"app","target":"db"}}]}}`

func TestBatchExpandParsesExpandedRequest(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/batch/expand" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(expandFixture))
	})
	out, err := c.BatchExpand(context.Background(), &BatchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Components.Create) != 2 || len(out.Components.Delete) != 0 || len(out.Components.Update) != 0 {
		t.Fatalf("unexpected expanded components: %+v", out.Components)
	}
	if out.Components.Create[1].Body["parent"] != "app" {
		t.Fatalf("parent batchId not preserved: %v", out.Components.Create[1].Body)
	}
	if len(out.References.Create) != 1 {
		t.Fatalf("unexpected expanded references: %+v", out.References)
	}
}

func TestFindUpserted(t *testing.T) {
	// Updated items may not carry a batchId; a single result is unambiguous.
	r := BatchResult{Updated: []BatchResultItem{{ID: "x"}}}
	if it, created, err := r.FindUpserted("b1"); err != nil || created || it.ID != "x" {
		t.Fatalf("expected single updated item, got %+v %v %v", it, created, err)
	}
	r = BatchResult{Created: []BatchResultItem{{ID: "a", BatchID: "a"}, {ID: "b", BatchID: "b"}}}
	if it, _, err := r.FindUpserted("b"); err != nil || it.ID != "b" {
		t.Fatalf("expected match by batchId, got %+v %v", it, err)
	}
	if _, _, err := r.FindUpserted("zzz"); err == nil {
		t.Fatal("expected error for ambiguous result")
	}
}

func TestIfVersionMatch(t *testing.T) {
	c := &Client{}
	if got := c.IfVersionMatch("3"); got != "3" {
		t.Fatalf("strict: got %s", got)
	}
	if got := c.IfVersionMatch(""); got != "latest" {
		t.Fatalf("empty version: got %s", got)
	}
	c.VersionConflictStrategy = VersionStrategyLatest
	if got := c.IfVersionMatch("3"); got != "latest" {
		t.Fatalf("latest: got %s", got)
	}
}

func TestListRawReturnsArraysAndMeta(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"values":[["a",1],["b",2]],"_meta":{"name":"r","columns":[{"key":"name","label":"Name"}]},"_links":{}}`))
	})
	rows, meta, err := c.ListRaw(context.Background(), "/api/v2/reports/x/run/tabular", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || string(rows[0]) != `["a",1]` {
		t.Fatalf("unexpected rows: %s", rows)
	}
	if len(meta) == 0 {
		t.Fatal("meta not returned")
	}
}
