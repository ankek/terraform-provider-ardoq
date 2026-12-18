package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-mux/tf5to6server"
	"github.com/hashicorp/terraform-plugin-mux/tf6muxserver"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

// NewMuxServer combines the SDKv2 provider (upgraded to protocol 6) and the
// plugin-framework provider into one protocol 6 provider server, wrapped to
// add plan-time unique_by adoption warnings to the SDKv2 resources.
func NewMuxServer(ctx context.Context, version string) (tfprotov6.ProviderServer, error) {
	sdk := New(version)()
	upgraded, err := tf5to6server.UpgradeServer(ctx, sdk.GRPCProvider)
	if err != nil {
		return nil, err
	}
	m, err := tf6muxserver.NewMuxServer(ctx,
		func() tfprotov6.ProviderServer { return upgraded },
		providerserver.NewProtocol6(NewFramework(version)()),
	)
	if err != nil {
		return nil, err
	}
	return &adoptPreviewServer{
		ProviderServer: m.ProviderServer(),
		clientFn: func() *client.Client {
			c, _ := sdk.Meta().(*client.Client)
			return c
		},
	}, nil
}
