package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6/tf6server"

	"github.com/ankek/terraform-provider-ardoq/internal/provider"
)

//go:generate go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs generate --provider-name ardoq

var version = "dev"

func main() {
	var debugMode bool

	flag.BoolVar(&debugMode, "debug", false, "set to true to run the provider with debugger support")
	flag.Parse()

	ctx := context.Background()

	// The SDKv2 provider serves the original resources and data sources; the
	// plugin-framework provider serves ardoq_component_set and
	// ardoq_reference_set (nested attributes need protocol 6, so the SDKv2
	// server is upgraded from protocol 5). terraform-plugin-mux combines them.
	muxServer, err := provider.NewMuxServer(ctx, version)
	if err != nil {
		log.Fatal(err)
	}

	var serveOpts []tf6server.ServeOpt
	if debugMode {
		serveOpts = append(serveOpts, tf6server.WithManagedDebug())
	}

	if err := tf6server.Serve("ardoq.com/terraform/ardoq", func() tfprotov6.ProviderServer { return muxServer }, serveOpts...); err != nil {
		log.Fatal(err)
	}
}
