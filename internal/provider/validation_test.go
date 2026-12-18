package provider

import "testing"

func TestValidateOID(t *testing.T) {
	valid := "63358ba552e1f10001b09027"
	_, errs := validateOID(valid, "id")
	if len(errs) != 0 {
		t.Fatalf("expected valid oid, got errors: %v", errs)
	}

	invalid := "not-an-oid"
	_, errs = validateOID(invalid, "id")
	if len(errs) == 0 {
		t.Fatal("expected oid validation error")
	}
}

func TestNormalizeUniqueBy(t *testing.T) {
	ok := []struct {
		entity string
		in     []string
		field  string
	}{
		{"component", []string{"name", "root_workspace"}, ""},
		{"component", []string{"rootWorkspace", "name"}, ""},
		{"component", []string{"custom_fields.ext", "root_workspace"}, "ext"},
		{"reference", []string{"source", "type"}, ""},
		{"reference", []string{"target", "type"}, ""},
		{"reference", []string{"source", "target", "type"}, ""},
		{"reference", []string{"custom_fields.ext", "source.root_workspace"}, "ext"},
	}
	for _, tc := range ok {
		out, field, err := normalizeUniqueBy(tc.entity, tc.in)
		if err != nil {
			t.Fatalf("%v rejected: %v", tc.in, err)
		}
		if field != tc.field {
			t.Fatalf("%v: field %q, want %q", tc.in, field, tc.field)
		}
		for _, k := range out {
			if k == "root_workspace" || k == "source.root_workspace" || len(k) > 14 && k[:14] == "custom_fields." {
				t.Fatalf("%v not converted to API form: %v", tc.in, out)
			}
		}
	}
	bad := []struct {
		entity string
		in     []string
	}{
		{"component", []string{"name"}},
		{"component", []string{"name", "type_id"}},
		{"component", []string{"custom_fields.a", "custom_fields.b", "root_workspace"}},
		{"reference", []string{"custom_fields.a", "root_workspace"}},
		{"reference", []string{"source", "target"}},
		{"reference", []string{"custom_fields.", "source.root_workspace"}},
	}
	for _, tc := range bad {
		if _, _, err := normalizeUniqueBy(tc.entity, tc.in); err == nil {
			t.Fatalf("%s %v should be rejected", tc.entity, tc.in)
		}
	}
}
