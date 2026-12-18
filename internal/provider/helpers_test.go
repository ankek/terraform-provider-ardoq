package provider

import "testing"

func TestMappingFunctions(t *testing.T) {
	cfg := entityConfig{tfToAPI: defaultTFToAPI()}

	if got := terraformToAPIKey(cfg, "root_workspace"); got != "rootWorkspace" {
		t.Fatalf("unexpected key mapping: %s", got)
	}
	if got := apiToTerraformKey(cfg, "typeId"); got != "type_id" {
		t.Fatalf("unexpected reverse key mapping: %s", got)
	}
}

// Regression: API "type" must map back to the reference "type" attribute.
func TestReferenceTypeRoundTrip(t *testing.T) {
	cfg := referenceEntityConfig()
	if got := apiToTerraformKey(cfg, "type"); got != "type" {
		t.Fatalf("API key type mapped to %q", got)
	}
	flat := flattenEntity(cfg, map[string]interface{}{"type": float64(2)}, cfg.schema, nil)
	if flat["type"] != 2 {
		t.Fatalf("type not flattened: %v", flat)
	}
}
