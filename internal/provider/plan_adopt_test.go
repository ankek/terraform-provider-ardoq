package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

// fakePlanServer echoes the proposed new state as the planned state and
// serves a minimal schema for the two SDKv2 resources.
type fakePlanServer struct {
	tfprotov6.ProviderServer
}

func optAttr(name string, t tftypes.Type) *tfprotov6.SchemaAttribute {
	return &tfprotov6.SchemaAttribute{Name: name, Type: t, Optional: true}
}

var fakeSchemas = map[string]*tfprotov6.Schema{
	"ardoq_component": {Block: &tfprotov6.SchemaBlock{Attributes: []*tfprotov6.SchemaAttribute{
		optAttr("name", tftypes.String), optAttr("root_workspace", tftypes.String), optAttr("type_id", tftypes.String),
		optAttr("custom_fields", tftypes.String), optAttr("unique_by", tftypes.Set{ElementType: tftypes.String}),
	}}},
	"ardoq_reference": {Block: &tfprotov6.SchemaBlock{Attributes: []*tfprotov6.SchemaAttribute{
		optAttr("source", tftypes.String), optAttr("target", tftypes.String), optAttr("type", tftypes.Number),
		optAttr("custom_fields", tftypes.String), optAttr("unique_by", tftypes.Set{ElementType: tftypes.String}),
	}}},
	"ardoq_other": {Block: &tfprotov6.SchemaBlock{Attributes: []*tfprotov6.SchemaAttribute{
		optAttr("name", tftypes.String), optAttr("unique_by", tftypes.Set{ElementType: tftypes.String}),
	}}},
}

func (fakePlanServer) GetProviderSchema(context.Context, *tfprotov6.GetProviderSchemaRequest) (*tfprotov6.GetProviderSchemaResponse, error) {
	return &tfprotov6.GetProviderSchemaResponse{ResourceSchemas: fakeSchemas}, nil
}

func (fakePlanServer) PlanResourceChange(_ context.Context, req *tfprotov6.PlanResourceChangeRequest) (*tfprotov6.PlanResourceChangeResponse, error) {
	return &tfprotov6.PlanResourceChangeResponse{PlannedState: req.ProposedNewState}, nil
}

func dyn(t *testing.T, typeName string, vals map[string]tftypes.Value) *tfprotov6.DynamicValue {
	t.Helper()
	typ := fakeSchemas[typeName].ValueType()
	var v tftypes.Value
	if vals == nil {
		v = tftypes.NewValue(typ, nil)
	} else {
		for name, at := range typ.(tftypes.Object).AttributeTypes {
			if _, ok := vals[name]; !ok {
				vals[name] = tftypes.NewValue(at, nil)
			}
		}
		v = tftypes.NewValue(typ, vals)
	}
	dv, err := tfprotov6.NewDynamicValue(typ, v)
	if err != nil {
		t.Fatal(err)
	}
	return &dv
}

func str(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }

func strSet(items ...string) tftypes.Value {
	vals := make([]tftypes.Value, len(items))
	for i, s := range items {
		vals[i] = str(s)
	}
	return tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, vals)
}

func planWith(t *testing.T, c *client.Client, typeName string, prior, planned map[string]tftypes.Value) []*tfprotov6.Diagnostic {
	t.Helper()
	s := &adoptPreviewServer{ProviderServer: fakePlanServer{}, clientFn: func() *client.Client { return c }}
	resp, err := s.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName:         typeName,
		PriorState:       dyn(t, typeName, prior),
		ProposedNewState: dyn(t, typeName, planned),
	})
	if err != nil {
		t.Fatal(err)
	}
	return resp.Diagnostics
}

func component(name string) map[string]tftypes.Value {
	return map[string]tftypes.Value{
		"name": str(name), "root_workspace": str("a4d1443e21917f927d107ec5"), "type_id": str("p1"),
		"custom_fields": str("{}"), "unique_by": strSet("name", "root_workspace"),
	}
}

func TestPlanAdoptComponentWarns(t *testing.T) {
	calls := 0
	c := fakeExpand(t, map[string]string{"Billing API": "existing-1"}, &calls)
	diags := planWith(t, c, "ardoq_component", nil, component("Billing API"))
	if calls != 1 || len(diags) != 1 {
		t.Fatalf("calls=%d diags=%d", calls, len(diags))
	}
	d := diags[0]
	if d.Severity != tfprotov6.DiagnosticSeverityWarning || !strings.Contains(d.Summary, "adopt existing components") ||
		!strings.Contains(d.Detail, "existing component existing-1") {
		t.Fatalf("unexpected diagnostic: %+v", d)
	}
	if !d.Attribute.Equal(tftypes.NewAttributePath().WithAttributeName("unique_by")) {
		t.Fatalf("attribute path = %v", d.Attribute)
	}
}

func TestPlanAdoptReferenceWarns(t *testing.T) {
	calls := 0
	c := fakeExpand(t, map[string]string{"src-oid": "ref-1"}, &calls)
	diags := planWith(t, c, "ardoq_reference", nil, map[string]tftypes.Value{
		"source": str("src-oid"), "target": str("tgt-oid"), "type": tftypes.NewValue(tftypes.Number, 2),
		"unique_by": strSet("source", "target", "type"),
	})
	if calls != 1 || len(diags) != 1 || !strings.Contains(diags[0].Detail, "existing reference ref-1") {
		t.Fatalf("calls=%d diags=%+v", calls, diags)
	}
}

func TestPlanAdoptQuietWithoutMatch(t *testing.T) {
	calls := 0
	c := fakeExpand(t, map[string]string{}, &calls)
	if diags := planWith(t, c, "ardoq_component", nil, component("New")); calls != 1 || len(diags) != 0 {
		t.Fatalf("calls=%d diags=%+v", calls, diags)
	}
}

func TestPlanAdoptSkips(t *testing.T) {
	unknownName := component("x")
	unknownName["name"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	noUniqueBy := component("Billing API")
	noUniqueBy["unique_by"] = tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, nil)

	cases := []struct {
		name           string
		typeName       string
		prior, planned map[string]tftypes.Value
		nilClient      bool
	}{
		{"update (prior state)", "ardoq_component", component("Billing API"), component("Billing API"), false},
		{"unknown name", "ardoq_component", nil, unknownName, false},
		{"no unique_by", "ardoq_component", nil, noUniqueBy, false},
		{"other resource type", "ardoq_other", nil, map[string]tftypes.Value{"name": str("Billing API"), "unique_by": strSet("name")}, false},
		{"provider not configured", "ardoq_component", nil, component("Billing API"), true},
		{"destroy", "ardoq_component", component("Billing API"), nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := fakeExpand(t, map[string]string{"Billing API": "existing-1"}, &calls)
			if tc.nilClient {
				c = nil
			}
			if diags := planWith(t, c, tc.typeName, tc.prior, tc.planned); calls != 0 || len(diags) != 0 {
				t.Fatalf("calls=%d diags=%+v", calls, diags)
			}
		})
	}
}
