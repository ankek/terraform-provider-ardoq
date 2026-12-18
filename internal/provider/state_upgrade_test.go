package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

// State written by schema version 0 holds every server custom field in
// custom_fields and has no delete_on_destroy.
func TestUpgradeV0DoesNotNullUnconfiguredCustomFields(t *testing.T) {
	v0 := map[string]interface{}{
		"id": "ffffffffffffffffffffffff", "version": 3, "name": "app", "root_workspace": testWS, "type_id": "p1",
		"custom_fields": `{"managed":"1","server_default":"x","integration_id":"42"}`,
	}
	up, err := upgradeStateV0toV1(context.Background(), v0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if up["custom_fields"] != "{}" || up["custom_fields_all"] != `{"managed":"1","server_default":"x","integration_id":"42"}` {
		t.Fatalf("unexpected upgraded custom fields: %v", up)
	}
	if up["delete_on_destroy"] != true {
		t.Fatalf("delete_on_destroy not defaulted: %v", up["delete_on_destroy"])
	}

	// Plan against a config that manages only one key.
	r := resourceArdoqComponent()
	d, _ := planUpdate(t, r, map[string]string{
		"id": "ffffffffffffffffffffffff", "version": "3", "name": "app", "root_workspace": testWS, "type_id": "p1",
		"custom_fields": up["custom_fields"].(string), "custom_fields_all": up["custom_fields_all"].(string),
		"delete_on_destroy": "true",
	}, componentTFConfig(map[string]interface{}{"custom_fields": `{"managed":"1"}`}))
	payload, err := mapToPayload(componentEntityConfig(), d, true)
	if err != nil {
		t.Fatal(err)
	}
	cf, _ := payload["customFields"].(map[string]interface{})
	for k, v := range cf {
		if v == nil {
			t.Fatalf("key %s would be nulled after upgrade: %v", k, cf)
		}
	}
	if cf["managed"] != "1" {
		t.Fatalf("managed key should be sent unchanged: %v", cf)
	}
}

func TestUpgradeV0KeepsExplicitDeleteOnDestroy(t *testing.T) {
	up, _ := upgradeStateV0toV1(context.Background(), map[string]interface{}{"delete_on_destroy": false}, nil)
	if up["delete_on_destroy"] != false {
		t.Fatal("existing delete_on_destroy must be kept")
	}
}

func TestResourcesDeclareStateUpgrade(t *testing.T) {
	for name, r := range map[string]*schema.Resource{"component": resourceArdoqComponent(), "reference": resourceArdoqReference()} {
		if r.SchemaVersion != 1 || len(r.StateUpgraders) != 1 || r.StateUpgraders[0].Version != 0 {
			t.Fatalf("%s: missing v0->v1 state upgrader", name)
		}
	}
	// Destroy reads delete_on_destroy from state; once upgraded it is true.
	d := resourceArdoqComponent().Data(&terraform.InstanceState{ID: "x", Attributes: map[string]string{"delete_on_destroy": "true"}})
	if !d.Get(attrDeleteOnDestroy).(bool) {
		t.Fatal("delete_on_destroy should read true")
	}
}
