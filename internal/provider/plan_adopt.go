package provider

import (
	"context"
	"math/big"
	"sync"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

// adoptPreviewServer wraps the muxed provider server to add the plan-time
// unique_by adoption warning (2.7) to the SDKv2 resources ardoq_component and
// ardoq_reference. SDKv2 CustomizeDiff cannot return warnings, but the
// PlanResourceChange response can carry them, so this wrapper adds them to
// the response of the SDKv2 provider. The plan itself is not changed.
type adoptPreviewServer struct {
	tfprotov6.ProviderServer

	// clientFn returns the configured API client, or nil before configuration.
	clientFn func() *client.Client

	typesOnce sync.Once
	types     map[string]tftypes.Type
}

// adoptPreviewEntities maps a resource type to its entity name and the
// Terraform attributes (with their API keys) that a create body needs.
var adoptPreviewEntities = map[string]struct {
	entity string
	fields map[string]string
}{
	"ardoq_component": {"component", map[string]string{"root_workspace": "rootWorkspace", "name": "name", "type_id": "typeId"}},
	"ardoq_reference": {"reference", map[string]string{"source": "source", "target": "target", "type": "type"}},
}

func (s *adoptPreviewServer) PlanResourceChange(ctx context.Context, req *tfprotov6.PlanResourceChangeRequest) (*tfprotov6.PlanResourceChangeResponse, error) {
	resp, err := s.ProviderServer.PlanResourceChange(ctx, req)
	if err != nil || resp == nil {
		return resp, err
	}
	if d := s.previewAdoption(ctx, req, resp); d != nil {
		resp.Diagnostics = append(resp.Diagnostics, d)
	}
	return resp, nil
}

func (s *adoptPreviewServer) valueType(ctx context.Context, typeName string) tftypes.Type {
	s.typesOnce.Do(func() {
		s.types = map[string]tftypes.Type{}
		sch, err := s.ProviderServer.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
		if err != nil || sch == nil {
			return
		}
		for name := range adoptPreviewEntities {
			if rs, ok := sch.ResourceSchemas[name]; ok && rs != nil {
				s.types[name] = rs.ValueType()
			}
		}
	})
	return s.types[typeName]
}

// previewAdoption returns a warning diagnostic when a planned create with
// unique_by would adopt an existing entity, or nil. Anything it cannot
// evaluate at plan time (unknown values, decoding problems) is skipped
// quietly: apply resolves unique_by again.
func (s *adoptPreviewServer) previewAdoption(ctx context.Context, req *tfprotov6.PlanResourceChangeRequest, resp *tfprotov6.PlanResourceChangeResponse) *tfprotov6.Diagnostic {
	spec, ok := adoptPreviewEntities[req.TypeName]
	if !ok || resp.PlannedState == nil {
		return nil
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			return nil
		}
	}
	typ := s.valueType(ctx, req.TypeName)
	if typ == nil {
		return nil
	}
	if req.PriorState != nil {
		prior, err := req.PriorState.Unmarshal(typ)
		if err != nil || !prior.IsNull() {
			return nil // not a create
		}
	}
	planned, err := resp.PlannedState.Unmarshal(typ)
	if err != nil || planned.IsNull() || !planned.IsKnown() {
		return nil
	}
	var attrs map[string]tftypes.Value
	if err := planned.As(&attrs); err != nil {
		return nil
	}

	uniqueBy, ok := knownStringSet(attrs[attrUniqueBy])
	if !ok || len(uniqueBy) == 0 {
		return nil
	}
	apiUniqueBy, _, err := normalizeUniqueBy(spec.entity, uniqueBy)
	if err != nil {
		return nil // CustomizeDiff already reports invalid combinations
	}

	body := map[string]interface{}{}
	for tfKey, apiKey := range spec.fields {
		v, ok := knownPrimitive(attrs[tfKey])
		if !ok {
			return nil
		}
		body[apiKey] = v
	}
	if cfv := attrs[attrCustomFields]; !cfv.IsKnown() {
		return nil // unknown custom_fields: the match may depend on them
	} else if cf, ok := knownPrimitive(cfv); ok {
		if str, _ := cf.(string); str != "" {
			parsed, err := parseJSONObject(str)
			if err != nil {
				return nil
			}
			if len(parsed) > 0 {
				body["customFields"] = parsed
			}
		}
	}

	c := s.clientFn()
	summary, detail, ok := adoptionWarning(ctx, c, spec.entity, apiUniqueBy, map[string]map[string]interface{}{"this resource": body})
	if !ok {
		return nil
	}
	detail += "\n\nIf this resource is being replaced, the match may be the object that this plan destroys first; " +
		"in that case apply creates a new one."
	return &tfprotov6.Diagnostic{
		Severity:  tfprotov6.DiagnosticSeverityWarning,
		Summary:   summary,
		Detail:    detail,
		Attribute: tftypes.NewAttributePath().WithAttributeName(attrUniqueBy),
	}
}

// knownStringSet converts a known set/list of known strings.
func knownStringSet(v tftypes.Value) ([]string, bool) {
	if v.IsNull() || !v.IsFullyKnown() {
		return nil, false
	}
	var elems []tftypes.Value
	if err := v.As(&elems); err != nil {
		return nil, false
	}
	out := make([]string, 0, len(elems))
	for _, e := range elems {
		var str string
		if err := e.As(&str); err != nil {
			return nil, false
		}
		out = append(out, str)
	}
	return out, true
}

// knownPrimitive converts a known, non-null string or number. Whole numbers
// are returned as int64 so they encode like the API expects (e.g. type 2).
func knownPrimitive(v tftypes.Value) (interface{}, bool) {
	if v.IsNull() || !v.IsKnown() {
		return nil, false
	}
	switch {
	case v.Type().Is(tftypes.String):
		var str string
		if err := v.As(&str); err != nil {
			return nil, false
		}
		return str, true
	case v.Type().Is(tftypes.Number):
		var n big.Float
		if err := v.As(&n); err != nil {
			return nil, false
		}
		if i, acc := n.Int64(); acc == big.Exact {
			return i, true
		}
		f, _ := n.Float64()
		return f, true
	}
	return nil, false
}
