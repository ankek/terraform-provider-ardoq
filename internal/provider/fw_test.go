package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

func newMuxServer(t *testing.T) tfprotov6.ProviderServer {
	t.Helper()
	m, err := NewMuxServer(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The mux server rejects differing provider schemas between the SDKv2 and
// framework providers, so this fails if they drift apart.
func TestProviderSchemasMatch(t *testing.T) {
	resp, err := newMuxServer(t).GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("%s: %q", d.Summary, d.Detail)
		}
	}
	for _, name := range []string{"ardoq_component", "ardoq_reference", "ardoq_component_set", "ardoq_reference_set"} {
		if _, ok := resp.ResourceSchemas[name]; !ok {
			t.Fatalf("resource %s not served", name)
		}
	}
	if _, ok := resp.DataSourceSchemas["ardoq_report_result"]; !ok {
		t.Fatal("SDKv2 data sources not served")
	}
}

func TestUniqueSignature(t *testing.T) {
	a := uniqueSignature([]string{"rootWorkspace", "customFields.ext"}, map[string]interface{}{
		"rootWorkspace": "w", "name": "x", "customFields": map[string]interface{}{"ext": "1", "other": "z"},
	})
	b := uniqueSignature([]string{"customFields.ext", "rootWorkspace"}, map[string]interface{}{
		"rootWorkspace": "w", "name": "renamed", "customFields": map[string]interface{}{"ext": "1"},
	})
	if a != b {
		t.Fatalf("signatures should match regardless of order and non-unique fields: %q vs %q", a, b)
	}
	// Derived fields are ignored.
	if s := uniqueSignature([]string{"customFields.ext", "source.rootWorkspace"}, map[string]interface{}{"customFields": map[string]interface{}{"ext": "1"}}); s != "customFields.ext=1" {
		t.Fatalf("unexpected signature %q", s)
	}
}

func TestCustomFieldsDiff(t *testing.T) {
	out, changed, err := customFieldsDiff(types.StringValue(`{"a":"1","b":"2"}`), types.StringValue(`{"a":"1","c":"3"}`))
	if err != nil || !changed {
		t.Fatalf("expected change, err=%v", err)
	}
	if _, ok := out["a"]; ok {
		t.Fatalf("unchanged key sent: %v", out)
	}
	if v, ok := out["b"]; !ok || v != nil {
		t.Fatalf("removed key not nulled: %v", out)
	}
	if out["c"] != "3" {
		t.Fatalf("added key missing: %v", out)
	}
	if _, changed, _ := customFieldsDiff(types.StringValue(`{"a":1}`), types.StringValue(`{ "a" : 1 }`)); changed {
		t.Fatal("formatting-only change must not be a diff")
	}
	if _, _, err := customFieldsDiff(types.StringNull(), types.StringValue(`{bad`)); err == nil {
		t.Fatal("invalid JSON must error")
	}
}

func TestFromServerHelpers(t *testing.T) {
	if v := strFromServer(types.StringNull(), nil); !v.IsNull() {
		t.Fatal("unmanaged empty value must stay null")
	}
	if v := strFromServer(types.StringValue("old"), nil); !v.IsNull() {
		t.Fatal("cleared server value must show as drift (null)")
	}
	if v := strFromServer(types.StringNull(), "x"); v.ValueString() != "x" {
		t.Fatal("server value must be read")
	}
	prior := types.StringValue(`{ "a": "1" }`)
	if v := customFieldsFromServer(prior, map[string]interface{}{"a": "1", "server": "z"}); v != prior {
		t.Fatalf("equivalent managed fields must keep prior formatting, got %s", v)
	}
	if v := customFieldsFromServer(prior, map[string]interface{}{"a": "2"}); v.ValueString() != `{"a":"2"}` {
		t.Fatalf("drift not detected: %s", v)
	}
	if v := customFieldsFromServer(types.StringNull(), map[string]interface{}{"a": "2"}); !v.IsNull() {
		t.Fatal("unmanaged custom fields must stay null")
	}
}

func TestComponentUpdateBody(t *testing.T) {
	old := componentItem{Name: types.StringValue("a"), TypeID: types.StringValue("p1"), Description: types.StringValue("d"),
		Color: types.StringNull(), Shape: types.StringNull(), Icon: types.StringNull(), Image: types.StringNull(),
		CustomFields: types.StringNull(), Parent: types.StringNull(), ParentKey: types.StringNull()}
	n := old
	n.Name = types.StringValue("b")
	n.Description = types.StringNull()
	body, err := componentUpdateBody(old, n)
	if err != nil {
		t.Fatal(err)
	}
	if body["name"] != "b" {
		t.Fatalf("name change missing: %v", body)
	}
	if v, ok := body["description"]; !ok || v != nil {
		t.Fatalf("description must be cleared with null: %v", body)
	}
	if len(body) != 2 {
		t.Fatalf("unexpected fields: %v", body)
	}
}

func TestReferenceUpdateBodyNeverClearsDisplayText(t *testing.T) {
	old := referenceItem{Source: types.StringValue("s"), Target: types.StringValue("t"), Type: types.Int64Value(2),
		DisplayText: types.StringValue("x"), Description: types.StringNull(), CustomFields: types.StringNull()}
	n := old
	n.DisplayText = types.StringNull()
	n.Target = types.StringValue("t2")
	body, _ := referenceUpdateBody(old, n)
	if _, ok := body["displayText"]; ok {
		t.Fatalf("displayText must not be sent: %v", body)
	}
	if body["target"] != "t2" {
		t.Fatalf("target change missing: %v", body)
	}
}
