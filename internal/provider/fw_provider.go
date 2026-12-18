package provider

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	fwprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	pschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	sdkschema "github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

// The provider is served by two servers combined with terraform-plugin-mux:
// the SDKv2 provider (New) for the original resources and data sources, and
// this plugin-framework provider for resources that need nested map
// attributes (ardoq_component_set, ardoq_reference_set). Both must expose an
// identical provider schema, so the framework schema is derived from the
// SDKv2 one (see TestProviderSchemasMatch).

type fwProviderImpl struct {
	version string
}

func NewFramework(version string) func() fwprovider.Provider {
	return func() fwprovider.Provider { return &fwProviderImpl{version: version} }
}

func (p *fwProviderImpl) Metadata(_ context.Context, _ fwprovider.MetadataRequest, resp *fwprovider.MetadataResponse) {
	resp.TypeName = "ardoq"
	resp.Version = p.version
}

func (p *fwProviderImpl) Schema(_ context.Context, _ fwprovider.SchemaRequest, resp *fwprovider.SchemaResponse) {
	sdk := New(p.version)()
	attrs := map[string]pschema.Attribute{}
	for name, s := range sdk.Schema {
		desc := sdkschema.SchemaDescriptionBuilder(s)
		// SDKv2 reports a Required attribute with a DefaultFunc (env var) as
		// Optional in the protocol schema; mirror that.
		required, optional := s.Required, s.Optional
		if required && s.DefaultFunc != nil {
			required, optional = false, true
		}
		switch s.Type {
		case sdkschema.TypeString:
			attrs[name] = pschema.StringAttribute{Required: required, Optional: optional, Sensitive: s.Sensitive, MarkdownDescription: desc}
		case sdkschema.TypeInt:
			attrs[name] = pschema.Int64Attribute{Required: required, Optional: optional, Sensitive: s.Sensitive, MarkdownDescription: desc}
		case sdkschema.TypeBool:
			attrs[name] = pschema.BoolAttribute{Required: required, Optional: optional, Sensitive: s.Sensitive, MarkdownDescription: desc}
		default:
			panic(fmt.Sprintf("provider attribute %s: unsupported type %v", name, s.Type))
		}
	}
	resp.Schema = pschema.Schema{Attributes: attrs}
}

type fwProviderModel struct {
	Token                   types.String `tfsdk:"token"`
	BaseURL                 types.String `tfsdk:"base_url"`
	OrgLabel                types.String `tfsdk:"org_label"`
	UserAgent               types.String `tfsdk:"user_agent"`
	TimeoutSeconds          types.Int64  `tfsdk:"timeout_seconds"`
	RetryMaxAttempts        types.Int64  `tfsdk:"retry_max_attempts"`
	VersionConflictStrategy types.String `tfsdk:"version_conflict_strategy"`
	IncludeUserDetails      types.Bool   `tfsdk:"include_user_details"`
}

func stringOr(v types.String, env, def string) string {
	if !v.IsNull() && !v.IsUnknown() && v.ValueString() != "" {
		return v.ValueString()
	}
	if env != "" {
		if e := os.Getenv(env); e != "" {
			return e
		}
	}
	return def
}

func intOr(v types.Int64, def int) int {
	if !v.IsNull() && !v.IsUnknown() {
		return int(v.ValueInt64())
	}
	return def
}

// Configure mirrors the SDKv2 provider defaults. The connection itself is
// validated by the SDKv2 server, which is configured with the same values.
func (p *fwProviderImpl) Configure(ctx context.Context, req fwprovider.ConfigureRequest, resp *fwprovider.ConfigureResponse) {
	var m fwProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	token := stringOr(m.Token, "ARDOQ_API_TOKEN", "")
	c, err := client.New(
		stringOr(m.BaseURL, "ARDOQ_API_HOST", "https://app.ardoq.com"),
		token,
		stringOr(m.OrgLabel, "ARDOQ_ORG_LABEL", ""),
		stringOr(m.UserAgent, "", fmt.Sprintf("terraform-provider-ardoq/%s", p.version)),
		time.Duration(intOr(m.TimeoutSeconds, 30))*time.Second,
		intOr(m.RetryMaxAttempts, 4),
	)
	if err != nil {
		resp.Diagnostics.AddError("Failed to create Ardoq client", err.Error())
		return
	}
	strategy := stringOr(m.VersionConflictStrategy, "", client.VersionStrategyStrict)
	if strategy != client.VersionStrategyStrict && strategy != client.VersionStrategyLatest {
		resp.Diagnostics.AddError("Invalid version_conflict_strategy", fmt.Sprintf("expected %q or %q, got %q", client.VersionStrategyStrict, client.VersionStrategyLatest, strategy))
		return
	}
	c.VersionConflictStrategy = strategy
	c.OmitUserDetails = !m.IncludeUserDetails.IsNull() && !m.IncludeUserDetails.ValueBool()
	resp.ResourceData = c
	resp.DataSourceData = c
}

func (p *fwProviderImpl) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewComponentSetResource,
		NewReferenceSetResource,
	}
}

func (p *fwProviderImpl) DataSources(_ context.Context) []func() datasource.DataSource {
	return nil
}
