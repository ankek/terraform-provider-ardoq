package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const metaJSON = `{"created":"2026-08-24T19:06:10.141Z","createdBy":"u1","createdByName":"Some One","createdByEmail":"some@example.com","lastUpdated":"2026-09-01T08:00:00.000Z","lastModifiedBy":"u2","lastModifiedByName":"Other","lastModifiedByEmail":"other@example.com"}`

func TestScrubUserDetailsNested(t *testing.T) {
	in := `{"values":[{"_id":"a","_version":3,"score":1.5,"_meta":` + metaJSON + `}],` +
		`"components":{"created":[{"id":"b","body":{"_meta":` + metaJSON + `}}]}}`
	out := string(scrubUserDetails([]byte(in)))
	for _, k := range UserDetailKeys {
		if strings.Contains(out, k) {
			t.Fatalf("%s not removed: %s", k, out)
		}
	}
	var v struct {
		Values []struct {
			Version int                    `json:"_version"`
			Score   float64                `json:"score"`
			Meta    map[string]interface{} `json:"_meta"`
		} `json:"values"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	m := v.Values[0]
	if m.Version != 3 || m.Score != 1.5 || m.Meta["createdBy"] != "u1" || m.Meta["lastUpdated"] != "2026-09-01T08:00:00.000Z" {
		t.Fatalf("other fields changed: %+v", m)
	}
}

func TestScrubUserDetailsLeavesOtherBodiesUntouched(t *testing.T) {
	for _, in := range []string{
		`{"name":"x","_meta":{"created":"t"}}`,   // nothing to remove
		`{"name":"createdByName outside _meta"}`, // key name only in a value
		`not json ByName`,                        // invalid JSON
	} {
		if got := string(scrubUserDetails([]byte(in))); got != in {
			t.Errorf("changed %q to %q", in, got)
		}
	}
}

func TestClientOmitUserDetails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"_id":"a","_meta":` + metaJSON + `}`))
	}))
	defer srv.Close()

	for _, omit := range []bool{false, true} {
		c, err := New(srv.URL, "token", "", "test", 5*time.Second, 0)
		if err != nil {
			t.Fatal(err)
		}
		c.OmitUserDetails = omit
		e, err := c.GetEntity(context.Background(), "/api/v2/components", "a")
		if err != nil {
			t.Fatal(err)
		}
		meta := e["_meta"].(map[string]interface{})
		_, hasEmail := meta["createdByEmail"]
		if hasEmail == omit {
			t.Errorf("omit=%v: createdByEmail present=%v", omit, hasEmail)
		}
		if meta["createdBy"] != "u1" {
			t.Errorf("omit=%v: createdBy = %v", omit, meta["createdBy"])
		}
	}
}
