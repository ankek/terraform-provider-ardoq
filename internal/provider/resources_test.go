package provider

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

const (
	testWS     = "aaaaaaaaaaaaaaaaaaaaaaaa"
	testParent = "bbbbbbbbbbbbbbbbbbbbbbbb"
	testSrc    = "cccccccccccccccccccccccc"
	testTgt    = "dddddddddddddddddddddddd"
	testTgt2   = "eeeeeeeeeeeeeeeeeeeeeeee"
)

// planUpdate builds the ResourceData Terraform hands to Update: prior state
// plus the diff against the new configuration (CustomizeDiff included).
func planUpdate(t *testing.T, r *schema.Resource, state map[string]string, config map[string]interface{}) (*schema.ResourceData, *terraform.InstanceDiff) {
	t.Helper()
	st := &terraform.InstanceState{ID: "ffffffffffffffffffffffff", Attributes: state}
	diff, err := r.Diff(context.Background(), st, terraform.NewResourceConfigRaw(config), nil)
	if err != nil {
		t.Fatalf("diff: %v", err)
	}
	d, err := schema.InternalMap(r.Schema).Data(st, diff)
	if err != nil {
		t.Fatalf("data: %v", err)
	}
	return d, diff
}

func componentState(extra map[string]string) map[string]string {
	s := map[string]string{
		"id":                "ffffffffffffffffffffffff",
		"version":           "3",
		"name":              "app",
		"root_workspace":    testWS,
		"type_id":           "p1",
		"custom_fields":     "{}",
		"custom_fields_all": "{}",
		"delete_on_destroy": "true",
	}
	for k, v := range extra {
		s[k] = v
	}
	return s
}

func componentTFConfig(extra map[string]interface{}) map[string]interface{} {
	c := map[string]interface{}{"name": "app", "root_workspace": testWS, "type_id": "p1"}
	for k, v := range extra {
		c[k] = v
	}
	return c
}

func TestUpdateClearsRemovedAttributes(t *testing.T) {
	r := resourceArdoqComponent()
	cfg := componentEntityConfig()
	d, _ := planUpdate(t, r,
		componentState(map[string]string{"description": "old", "parent": testParent, "color": "#fff"}),
		componentTFConfig(nil))

	payload, err := mapToPayload(cfg, d, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"description", "parent", "color"} {
		v, ok := payload[k]
		if !ok || v != nil {
			t.Fatalf("expected %s to be sent as null, payload=%v", k, payload)
		}
	}
	if _, ok := payload["name"]; ok {
		t.Fatalf("unchanged name must not be sent: %v", payload)
	}
	b, _ := json.Marshal(payload)
	if !strings.Contains(string(b), `"description":null`) {
		t.Fatalf("null not serialised: %s", b)
	}
}

func TestReferenceDisplayTextKeptWhenRemoved(t *testing.T) {
	r := resourceArdoqReference()
	cfg := referenceEntityConfig()
	state := map[string]string{
		"id": "ffffffffffffffffffffffff", "version": "1", "source": testSrc, "target": testTgt, "type": "2",
		"display_text": "uses", "custom_fields": "{}", "custom_fields_all": "{}", "delete_on_destroy": "true",
	}
	d, diff := planUpdate(t, r, state, map[string]interface{}{"source": testSrc, "target": testTgt, "type": 2})
	if diff == nil {
		return // no changes planned at all
	}
	if a := diff.Attributes["display_text"]; a != nil && !a.NewComputed {
		t.Fatalf("removing display_text must not produce a diff (API cannot clear it): %v", a)
	}
	payload, err := mapToPayload(cfg, d, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["displayText"]; ok {
		t.Fatalf("displayText must not be sent: %v", payload)
	}
}

func TestUpdateRemovedCustomFieldSentAsNull(t *testing.T) {
	r := resourceArdoqComponent()
	cfg := componentEntityConfig()
	d, _ := planUpdate(t, r,
		componentState(map[string]string{"custom_fields": `{"a":"1","b":"2"}`}),
		componentTFConfig(map[string]interface{}{"custom_fields": `{"a":"1"}`}))
	payload, err := mapToPayload(cfg, d, true)
	if err != nil {
		t.Fatal(err)
	}
	cf, ok := payload["customFields"].(map[string]interface{})
	if !ok {
		t.Fatalf("customFields missing: %v", payload)
	}
	if v, ok := cf["b"]; !ok || v != nil {
		t.Fatalf("removed key b must be sent as null: %v", cf)
	}
	if cf["a"] != "1" {
		t.Fatalf("kept key a missing: %v", cf)
	}
}

func TestReferenceSourceTargetUpdateInPlace(t *testing.T) {
	r := resourceArdoqReference()
	state := map[string]string{
		"id": "ffffffffffffffffffffffff", "version": "1", "source": testSrc, "target": testTgt, "type": "2",
		"root_workspace": testWS, "target_workspace": testWS,
		"custom_fields": "{}", "custom_fields_all": "{}", "delete_on_destroy": "true",
	}
	d, diff := planUpdate(t, r, state, map[string]interface{}{"source": testSrc, "target": testTgt2, "type": 2})
	if diff.RequiresNew() {
		t.Fatal("changing target must not force replacement")
	}
	if a := diff.Attributes["target_workspace"]; a == nil || !a.NewComputed {
		t.Fatalf("target_workspace should be recomputed, diff=%v", diff.Attributes)
	}
	if a := diff.Attributes["version"]; a == nil || !a.NewComputed {
		t.Fatalf("version should be recomputed, diff=%v", diff.Attributes)
	}
	payload, _ := mapToPayload(referenceEntityConfig(), d, true)
	if payload["target"] != testTgt2 || payload["source"] != nil && payload["source"] != testSrc {
		t.Fatalf("unexpected payload %v", payload)
	}
	if _, ok := payload["source"]; ok {
		t.Fatalf("unchanged source must not be sent: %v", payload)
	}
}

func TestLocalOnlyChangeProducesEmptyPayload(t *testing.T) {
	r := resourceArdoqComponent()
	d, _ := planUpdate(t, r, componentState(nil), componentTFConfig(map[string]interface{}{"delete_on_destroy": false}))
	payload, err := mapToPayload(componentEntityConfig(), d, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) != 0 {
		t.Fatalf("expected empty payload, got %v", payload)
	}
}

func TestCreatePayloadExcludesReadOnlyAndLocalAttributes(t *testing.T) {
	d := schema.TestResourceDataRaw(t, componentEntityConfig().schema, map[string]interface{}{
		"name": "app", "root_workspace": testWS, "type_id": "p1",
		"unique_by": []interface{}{"name", "root_workspace"}, "custom_fields": `{"x":"1"}`,
	})
	payload, err := mapToPayload(componentEntityConfig(), d, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"componentKey", "uniqueBy", "unique_by", "deleteOnDestroy", "customFieldsAll"} {
		if _, ok := payload[k]; ok {
			t.Fatalf("%s must not be sent: %v", k, payload)
		}
	}
	if payload["rootWorkspace"] != testWS || payload["typeId"] != "p1" {
		t.Fatalf("unexpected payload %v", payload)
	}
}

func TestInvalidCustomFieldsJSON(t *testing.T) {
	d := schema.TestResourceDataRaw(t, componentEntityConfig().schema, map[string]interface{}{
		"name": "app", "root_workspace": testWS, "type_id": "p1", "custom_fields": `{not json`,
	})
	if _, err := mapToPayload(componentEntityConfig(), d, false); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestSetStateFiltersCustomFieldsAndResetsMissing(t *testing.T) {
	cfg := componentEntityConfig()
	d := schema.TestResourceDataRaw(t, cfg.schema, map[string]interface{}{
		"name": "app", "root_workspace": testWS, "type_id": "p1",
		"description": "stale", "custom_fields": `{"a":"1"}`,
	})
	entity := map[string]interface{}{
		"_id": "ffffffffffffffffffffffff", "_version": float64(4), "name": "app",
		"rootWorkspace": testWS, "typeId": "p1", "componentKey": "APP-1",
		"customFields": map[string]interface{}{"a": "1", "server_default": "z"},
		// description omitted: it was cleared in Ardoq
	}
	if err := setStateFromEntity(cfg, d, entity, true); err != nil {
		t.Fatal(err)
	}
	if d.Get("description").(string) != "" {
		t.Fatalf("description not reset: %q", d.Get("description"))
	}
	if got := d.Get("custom_fields").(string); got != `{"a":"1"}` {
		t.Fatalf("custom_fields should only hold managed keys, got %s", got)
	}
	if got := d.Get("custom_fields_all").(string); !strings.Contains(got, "server_default") {
		t.Fatalf("custom_fields_all should hold every key, got %s", got)
	}
	if d.Get("version").(int) != 4 || d.Get("component_key").(string) != "APP-1" {
		t.Fatalf("computed values not set: version=%v key=%v", d.Get("version"), d.Get("component_key"))
	}
}

func TestFlattenEntityForDataSourceKeepsAllCustomFields(t *testing.T) {
	cfg := componentConfig()
	item := flattenEntity(cfg, map[string]interface{}{
		"_id": "x", "customFields": map[string]interface{}{"a": "1", "b": float64(2)},
	}, cfg.schema, nil)
	if item["custom_fields"] != `{"a":"1","b":2}` {
		t.Fatalf("unexpected custom_fields %v", item["custom_fields"])
	}
	if _, ok := cfg.schema[attrUniqueBy]; ok {
		t.Fatal("data source schema must not contain unique_by")
	}
}

func TestUniqueByValidationInPlan(t *testing.T) {
	r := resourceArdoqComponent()
	ctx := context.Background()
	empty := &terraform.InstanceState{}

	_, err := r.Diff(ctx, empty, terraform.NewResourceConfigRaw(componentTFConfig(map[string]interface{}{
		"unique_by": []interface{}{"name"},
	})), nil)
	if err == nil {
		t.Fatal("expected error for incomplete unique_by")
	}

	_, err = r.Diff(ctx, empty, terraform.NewResourceConfigRaw(componentTFConfig(map[string]interface{}{
		"unique_by": []interface{}{"custom_fields.ext_id", "root_workspace"},
	})), nil)
	if err == nil || !strings.Contains(err.Error(), "ext_id") {
		t.Fatalf("expected error about missing custom field, got %v", err)
	}

	_, err = r.Diff(ctx, empty, terraform.NewResourceConfigRaw(componentTFConfig(map[string]interface{}{
		"unique_by":     []interface{}{"custom_fields.ext_id", "root_workspace"},
		"custom_fields": `{"ext_id":"A-1"}`,
	})), nil)
	if err != nil {
		t.Fatalf("valid unique_by rejected: %v", err)
	}
}

func TestSchemaReadOnlyAttributes(t *testing.T) {
	c := componentEntityConfig().schema
	if c["component_key"].Optional {
		t.Fatal("component_key must be computed-only (the API ignores it on write)")
	}
	r := referenceEntityConfig().schema
	for _, k := range []string{"root_workspace", "target_workspace"} {
		if r[k].Optional {
			t.Fatalf("%s must be computed-only", k)
		}
	}
	for _, k := range []string{"source", "target"} {
		if r[k].ForceNew {
			t.Fatalf("%s must be updatable in place", k)
		}
	}
	if !r["type"].ForceNew || !c["type_id"].ForceNew {
		t.Fatal("type/type_id must force replacement")
	}
	// Data source filters for read-only attributes keep working.
	ds := dataSourceArdoqReferences().Schema
	if s, ok := ds["root_workspace"]; !ok || !s.Optional {
		t.Fatal("ardoq_references must still accept root_workspace as a filter")
	}
}
