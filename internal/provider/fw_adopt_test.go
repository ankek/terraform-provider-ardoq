package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

// fakeExpand answers /api/v2/batch/expand: upserts whose name is in existing
// expand to an update of that id, the rest to a create.
func fakeExpand(t *testing.T, existing map[string]string, calls *int) *client.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/batch/expand" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		*calls++
		var req client.BatchRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		expand := func(ops *client.BatchOperations, matchKey string) *client.BatchOperations {
			out := &client.BatchOperations{}
			for _, u := range ops.Upsert {
				if id, ok := existing[fmt.Sprint(u.Body[matchKey])]; ok {
					out.Update = append(out.Update, client.BatchUpdate{ID: id, IfVersionMatch: 3, Body: u.Body})
				} else {
					out.Create = append(out.Create, client.BatchCreate{BatchID: u.BatchID, Body: u.Body})
				}
			}
			return out
		}
		resp := client.BatchRequest{}
		if req.Components != nil {
			resp.Components = expand(req.Components, "name")
		}
		if req.References != nil {
			resp.References = expand(req.References, "source")
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)
	c, err := client.New(srv.URL, "token", "", "test", 5*time.Second, 0)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestWarnAdoptionsListsAdoptedKeys(t *testing.T) {
	calls := 0
	c := fakeExpand(t, map[string]string{"Existing": "aaaaaaaaaaaaaaaaaaaaaaaa"}, &calls)
	bodies := map[string]map[string]interface{}{
		"old": {"rootWorkspace": "w", "typeId": "t", "name": "Existing"},
		"new": {"rootWorkspace": "w", "typeId": "t", "name": "Brand new"},
	}
	var diags diag.Diagnostics
	warnAdoptions(context.Background(), c, "component", []string{"name", "rootWorkspace"}, bodies, &diags)
	if calls != 1 {
		t.Fatalf("expected one expand call, got %d", calls)
	}
	if diags.HasError() || len(diags) != 1 {
		t.Fatalf("expected exactly one warning, got %v", diags)
	}
	detail := diags[0].Detail()
	if !strings.Contains(detail, "old -> existing component aaaaaaaaaaaaaaaaaaaaaaaa") || strings.Contains(detail, "new ->") {
		t.Fatalf("unexpected warning detail: %s", detail)
	}
}

// References: the numeric type goes through JSON (int64 -> float64) and must
// still map back to the right key.
func TestWarnAdoptionsReferences(t *testing.T) {
	calls := 0
	c := fakeExpand(t, map[string]string{"s1": "bbbbbbbbbbbbbbbbbbbbbbbb"}, &calls)
	bodies := map[string]map[string]interface{}{
		"r1": {"source": "s1", "target": "t1", "type": int64(4)},
		"r2": {"source": "s2", "target": "t2", "type": int64(4)},
	}
	var diags diag.Diagnostics
	warnAdoptions(context.Background(), c, "reference", []string{"source", "type"}, bodies, &diags)
	if diags.HasError() || len(diags) != 1 {
		t.Fatalf("expected exactly one warning, got %v", diags)
	}
	detail := diags[0].Detail()
	if !strings.Contains(detail, "r1 -> existing reference bbbbbbbbbbbbbbbbbbbbbbbb") || strings.Contains(detail, "r2 ->") {
		t.Fatalf("unexpected warning detail: %s", detail)
	}
}

func TestWarnAdoptionsQuietWhenNothingMatches(t *testing.T) {
	calls := 0
	c := fakeExpand(t, nil, &calls)
	var diags diag.Diagnostics
	warnAdoptions(context.Background(), c, "component", []string{"name", "rootWorkspace"},
		map[string]map[string]interface{}{"k": {"rootWorkspace": "w", "typeId": "t", "name": "x"}}, &diags)
	if len(diags) != 0 {
		t.Fatalf("expected no diagnostics, got %v", diags)
	}
	// No new keys: no API call at all.
	warnAdoptions(context.Background(), c, "component", []string{"name", "rootWorkspace"}, nil, &diags)
	if calls != 1 {
		t.Fatalf("expected no expand call without new keys, got %d calls", calls)
	}
}

func TestWarnAdoptionsDuplicateSignatureIsWarning(t *testing.T) {
	calls := 0
	c := fakeExpand(t, nil, &calls)
	var diags diag.Diagnostics
	warnAdoptions(context.Background(), c, "component", []string{"name", "rootWorkspace"}, map[string]map[string]interface{}{
		"a": {"rootWorkspace": "w", "name": "same"},
		"b": {"rootWorkspace": "w", "name": "same"},
	}, &diags)
	if diags.HasError() || len(diags) != 1 || !strings.Contains(diags[0].Detail(), "same unique_by values") {
		t.Fatalf("expected a duplicate warning, got %v", diags)
	}
}
