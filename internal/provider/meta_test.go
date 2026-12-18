package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

var testMeta = map[string]interface{}{
	"created":             "2026-08-24T19:06:10.141Z",
	"createdBy":           "737ca680e2da1c0434cf51ba",
	"createdByEmail":      "someone@example.com",
	"createdByName":       "Some One",
	"lastUpdated":         "2026-09-01T08:00:00.000Z",
	"lastModifiedBy":      "402521e4f234098169a001a6",
	"lastModifiedByEmail": "other@example.com",
	"lastModifiedByName":  "Other Person",
}

func TestFlattenComponentTypeNameAndMeta(t *testing.T) {
	cfg := componentEntityConfig()
	flat := flattenEntity(cfg, map[string]interface{}{
		"_id": "ffffffffffffffffffffffff", "name": "app", "typeId": "p1", "type": "Application",
		"_meta": testMeta,
	}, cfg.schema, nil)

	want := map[string]string{
		"type_name":              "Application",
		"type_id":                "p1",
		"created":                "2026-08-24T19:06:10.141Z",
		"last_updated":           "2026-09-01T08:00:00.000Z",
		"created_by":             "737ca680e2da1c0434cf51ba",
		"last_modified_by":       "402521e4f234098169a001a6",
		"created_by_name":        "Some One",
		"created_by_email":       "someone@example.com",
		"last_modified_by_name":  "Other Person",
		"last_modified_by_email": "other@example.com",
	}
	for k, v := range want {
		if flat[k] != v {
			t.Errorf("%s = %v, want %q", k, flat[k], v)
		}
	}
	if _, ok := flat["meta"]; ok {
		t.Error("_meta must not be flattened as a raw attribute")
	}
}

func TestMetaAttributesSensitivity(t *testing.T) {
	for _, env := range []string{"", "false", "true"} {
		t.Run("env="+env, func(t *testing.T) {
			t.Setenv(envSensitiveUserDetails, env)
			checkMetaSensitivity(t, env == "true")
		})
	}
}

func TestInvalidSensitiveUserDetailsEnv(t *testing.T) {
	t.Setenv(envSensitiveUserDetails, "maybe")
	if err := validateSensitiveUserDetailsEnv(); err == nil {
		t.Fatal("expected an error for an invalid value")
	}
	if sensitiveUserDetails() {
		t.Fatal("an invalid value must not enable sensitivity")
	}
	t.Setenv(envSensitiveUserDetails, "TRUE")
	if err := validateSensitiveUserDetailsEnv(); err != nil || !sensitiveUserDetails() {
		t.Fatalf("TRUE should be accepted: err=%v", err)
	}
}

// checkMetaSensitivity asserts that every resource and data source has all
// metadata attributes, and that only the user details are sensitive, and
// only when wantSensitive is set.
func checkMetaSensitivity(t *testing.T, wantSensitive bool) {
	t.Helper()
	p := New("test")()
	check := func(name string, s map[string]*schema.Schema) {
		for _, f := range metaFields {
			a, ok := s[f.tf]
			if !ok {
				t.Errorf("%s.%s missing", name, f.tf)
				continue
			}
			if want := f.userDetail && wantSensitive; a.Sensitive != want {
				t.Errorf("%s.%s sensitive = %v, want %v", name, f.tf, a.Sensitive, want)
			}
		}
	}
	for _, n := range []string{"ardoq_component", "ardoq_reference", "ardoq_workspace", "ardoq_report", "ardoq_attachment"} {
		check(n, p.DataSourcesMap[n].Schema)
	}
	for n, list := range map[string]string{"ardoq_components": "components", "ardoq_references": "references", "ardoq_workspaces": "workspaces", "ardoq_reports": "reports", "ardoq_attachments": "attachments"} {
		check(n, p.DataSourcesMap[n].Schema[list].Elem.(*schema.Resource).Schema)
	}
	for _, n := range []string{"ardoq_component", "ardoq_reference"} {
		check(n+" (resource)", p.ResourcesMap[n].Schema)
	}
}

func TestReferenceTypeStillMapsToTypeWithMeta(t *testing.T) {
	cfg := referenceEntityConfig()
	flat := flattenEntity(cfg, map[string]interface{}{"type": float64(2), "_meta": testMeta}, cfg.schema, nil)
	if flat["type"] != 2 {
		t.Fatalf("type = %v, want 2", flat["type"])
	}
	if _, ok := flat["type_name"]; ok {
		t.Fatal("references have no type_name")
	}
	if flat["created"] != "2026-08-24T19:06:10.141Z" {
		t.Fatalf("created = %v", flat["created"])
	}
}

func TestSetStateResetsMissingMeta(t *testing.T) {
	cfg := componentEntityConfig()
	d := schema.TestResourceDataRaw(t, cfg.schema, map[string]interface{}{"name": "app", "root_workspace": testWS, "type_id": "p1"})
	if err := setStateFromEntity(cfg, d, map[string]interface{}{"_id": "x", "name": "app", "_meta": testMeta}, true); err != nil {
		t.Fatal(err)
	}
	if d.Get("created") != "2026-08-24T19:06:10.141Z" {
		t.Fatalf("created = %v", d.Get("created"))
	}
	if err := setStateFromEntity(cfg, d, map[string]interface{}{"_id": "x", "name": "app"}, true); err != nil {
		t.Fatal(err)
	}
	if d.Get("created") != "" {
		t.Fatalf("created not reset: %v", d.Get("created"))
	}
}

func TestUpdateMarksMetaUnknown(t *testing.T) {
	r := resourceArdoqComponent()
	_, diff := planUpdate(t, r,
		componentState(map[string]string{"last_updated": "2026-09-01T08:00:00.000Z", "last_modified_by": "u1", "created": "2026-08-24T19:06:10.141Z"}),
		componentTFConfig(map[string]interface{}{"description": "changed"}))
	for _, k := range []string{"version", "last_updated", "last_modified_by", "last_modified_by_name", "last_modified_by_email"} {
		if a, ok := diff.Attributes[k]; !ok || !a.NewComputed {
			t.Errorf("%s should be unknown after an update, got %+v", k, a)
		}
	}
	if _, ok := diff.Attributes["created"]; ok {
		t.Error("created must not change on update")
	}
}

// fakeAPI serves GET requests from a map of path -> JSON body and records
// the query of each request.
func fakeAPI(t *testing.T, bodies map[string]interface{}, queries *[]url.Values) *client.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := bodies[r.URL.Path]
		if !ok {
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if queries != nil {
			*queries = append(*queries, r.URL.Query())
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	c, err := client.New(srv.URL, "token", "", "test", 5*time.Second, 0)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDataSourceMe(t *testing.T) {
	c := fakeAPI(t, map[string]interface{}{"/api/v2/me": map[string]interface{}{
		"org":  map[string]interface{}{"name": "My Org", "label": "myorg"},
		"user": map[string]interface{}{"email": "me@example.com"},
	}}, nil)
	ds := dataSourceArdoqMe()
	d := ds.TestResourceData()
	if diags := ds.ReadContext(context.Background(), d, c); diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	for k, v := range map[string]string{"org_name": "My Org", "org_label": "myorg", "user_email": "me@example.com"} {
		if d.Get(k) != v {
			t.Errorf("%s = %v, want %q", k, d.Get(k), v)
		}
	}
	if d.Id() != "myorg" {
		t.Errorf("id = %q", d.Id())
	}
}

func TestWorkspacesComponentModelFilter(t *testing.T) {
	const model = "4b131856bb51f7fa1aace0db"
	var queries []url.Values
	c := fakeAPI(t, map[string]interface{}{"/api/v2/workspaces": map[string]interface{}{"values": []interface{}{
		map[string]interface{}{"_id": testWS, "name": "ws", "_meta": testMeta},
	}}}, &queries)

	plural := dataSourceArdoqWorkspaces()
	d := schema.TestResourceDataRaw(t, plural.Schema, map[string]interface{}{"component_model": model})
	if diags := plural.ReadContext(context.Background(), d, c); diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got := queries[len(queries)-1].Get("componentModel"); got != model {
		t.Fatalf("componentModel query = %q, want %q", got, model)
	}
	if d.Get("workspaces.0.created") != "2026-08-24T19:06:10.141Z" {
		t.Fatalf("workspaces.0.created = %v", d.Get("workspaces.0.created"))
	}
	if _, ok := plural.Schema["workspaces"].Elem.(*schema.Resource).Schema["component_model"]; ok {
		t.Fatal("component_model is a filter only; the API does not return it")
	}

	single := dataSourceArdoqWorkspace()
	d = schema.TestResourceDataRaw(t, single.Schema, map[string]interface{}{"component_model": model})
	if diags := single.ReadContext(context.Background(), d, c); diags.HasError() {
		t.Fatalf("read: %v", diags)
	}
	if got := queries[len(queries)-1].Get("componentModel"); got != model {
		t.Fatalf("singular componentModel query = %q", got)
	}
	if d.Get("component_model") != model || d.Id() != testWS {
		t.Fatalf("component_model = %v, id = %q", d.Get("component_model"), d.Id())
	}
}

func TestReportAndAttachmentMeta(t *testing.T) {
	if got := flattenReport(map[string]interface{}{"_id": "r", "_meta": testMeta}); got["last_modified_by"] != "402521e4f234098169a001a6" {
		t.Fatalf("report last_modified_by = %v", got["last_modified_by"])
	}
	if got := flattenAttachment(map[string]interface{}{"_id": "a"}); got["created"] != "" {
		t.Fatalf("attachment created without _meta = %v", got["created"])
	}
}

func TestAccArdoqComponent_omitUserDetails(t *testing.T) {
	workspace, typeID := testAccSetEnv(t)
	config := fmt.Sprintf(`
provider "ardoq" {
  include_user_details = false
}

resource "ardoq_component" "test" {
  name           = "tf-acc-omit-user-details"
  root_workspace = %q
  type_id        = %q
}

data "ardoq_component" "test" {
  id = ardoq_component.test.id
}
`, workspace, typeID)
	empty := func(res string) resource.TestCheckFunc {
		checks := []resource.TestCheckFunc{
			resource.TestCheckResourceAttrSet(res, "created"),
			resource.TestCheckResourceAttrSet(res, "created_by"),
		}
		for _, f := range metaFields {
			if f.userDetail {
				checks = append(checks, resource.TestCheckResourceAttr(res, f.tf, ""))
			}
		}
		return resource.ComposeTestCheckFunc(checks...)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             cleanupWorkspace(workspace),
		Steps: []resource.TestStep{{
			Config: config,
			Check:  resource.ComposeTestCheckFunc(empty("ardoq_component.test"), empty("data.ardoq_component.test")),
		}},
	})
}
