package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

func init() {
	schema.DescriptionKind = schema.StringMarkdown
	schema.SchemaDescriptionBuilder = func(s *schema.Schema) string {
		d := s.Description
		if s.Default != nil {
			d += fmt.Sprintf(" Defaults to `%v`.", s.Default)
		}
		return strings.TrimSpace(d)
	}
}

func New(version string) func() *schema.Provider {
	return func() *schema.Provider {
		p := &schema.Provider{
			Schema: map[string]*schema.Schema{
				"token": {
					// Optional rather than Required: SDKv2 reports a Required
					// attribute with a DefaultFunc as Optional only when the env
					// var is set, which makes the schema environment-dependent and
					// breaks the mux schema check. client.New rejects an empty token.
					Type:        schema.TypeString,
					Optional:    true,
					Sensitive:   true,
					Description: "Ardoq API token. Can also be set with `ARDOQ_API_TOKEN`.",
					DefaultFunc: schema.EnvDefaultFunc("ARDOQ_API_TOKEN", nil),
				},
				"base_url": {
					Type:        schema.TypeString,
					Optional:    true,
					Description: "Ardoq API host, e.g. `https://app.ardoq.com` or your custom domain.",
					DefaultFunc: schema.EnvDefaultFunc("ARDOQ_API_HOST", "https://app.ardoq.com"),
				},
				"org_label": {
					Type:        schema.TypeString,
					Optional:    true,
					Description: "Organization label for the `X-org` header. Can be set with `ARDOQ_ORG_LABEL`.",
					DefaultFunc: schema.EnvDefaultFunc("ARDOQ_ORG_LABEL", nil),
				},
				"user_agent": {
					Type:        schema.TypeString,
					Optional:    true,
					Description: "Custom User-Agent sent to Ardoq API.",
					Default:     fmt.Sprintf("terraform-provider-ardoq/%s", version),
				},
				"timeout_seconds": {
					Type:        schema.TypeInt,
					Optional:    true,
					Description: "HTTP timeout in seconds.",
					Default:     30,
				},
				"retry_max_attempts": {
					Type:        schema.TypeInt,
					Optional:    true,
					Description: "Max retries for transient errors and 429 responses.",
					Default:     4,
				},
				"version_conflict_strategy": {
					Type:     schema.TypeString,
					Optional: true,
					Default:  client.VersionStrategyStrict,
					Description: "How updates handle concurrent edits made outside Terraform. `strict` sends the version " +
						"from state as `ifVersionMatch`, so an update fails with 409 if the entity was changed in Ardoq since " +
						"the last refresh. `latest` sends `ifVersionMatch=latest` and overwrites the entity with the configuration.",
					ValidateFunc: validation.StringInSlice([]string{client.VersionStrategyStrict, client.VersionStrategyLatest}, false),
				},
				"include_user_details": {
					Type:     schema.TypeBool,
					Optional: true,
					Default:  true,
					Description: "Whether to read the names and emails of the users that created and last modified entities " +
						"(`created_by_name`, `created_by_email`, `last_modified_by_name`, `last_modified_by_email`). " +
						"When `false` these attributes are always empty, and the values never reach Terraform state. " +
						"To keep the values but redact them in plans and output, set the environment variable `" +
						envSensitiveUserDetails + "=true` instead.",
				},
			},
			ResourcesMap: map[string]*schema.Resource{
				"ardoq_component": resourceArdoqComponent(),
				"ardoq_reference": resourceArdoqReference(),
			},
			DataSourcesMap: map[string]*schema.Resource{
				"ardoq_component":         dataSourceArdoqComponent(),
				"ardoq_components":        dataSourceArdoqComponents(),
				"ardoq_reference":         dataSourceArdoqReference(),
				"ardoq_references":        dataSourceArdoqReferences(),
				"ardoq_workspace":         dataSourceArdoqWorkspace(),
				"ardoq_workspaces":        dataSourceArdoqWorkspaces(),
				"ardoq_workspace_context": dataSourceArdoqWorkspaceContext(),
				"ardoq_report":            dataSourceArdoqReport(),
				"ardoq_reports":           dataSourceArdoqReports(),
				"ardoq_report_result":     dataSourceArdoqReportResult(),
				"ardoq_attachment":        dataSourceArdoqAttachment(),
				"ardoq_attachments":       dataSourceArdoqAttachments(),
				"ardoq_me":                dataSourceArdoqMe(),
			},
		}

		p.ConfigureContextFunc = configure(version)
		return p
	}
}

func configure(version string) func(context.Context, *schema.ResourceData) (interface{}, diag.Diagnostics) {
	return func(ctx context.Context, d *schema.ResourceData) (interface{}, diag.Diagnostics) {
		token := d.Get("token").(string)
		baseURL := d.Get("base_url").(string)
		orgLabel := d.Get("org_label").(string)
		userAgent := d.Get("user_agent").(string)
		timeoutSeconds := d.Get("timeout_seconds").(int)
		retryMax := d.Get("retry_max_attempts").(int)

		c, err := client.New(baseURL, token, orgLabel, userAgent, time.Duration(timeoutSeconds)*time.Second, retryMax)
		if err != nil {
			return nil, diag.Diagnostics{{
				Severity: diag.Error,
				Summary:  "Failed to create Ardoq client",
				Detail:   err.Error(),
			}}
		}
		c.VersionConflictStrategy = d.Get("version_conflict_strategy").(string)
		c.OmitUserDetails = !d.Get("include_user_details").(bool)
		if err := validateSensitiveUserDetailsEnv(); err != nil {
			return nil, diag.Diagnostics{{Severity: diag.Error, Summary: "Invalid " + envSensitiveUserDetails, Detail: err.Error()}}
		}
		if err := c.ValidateConnection(ctx); err != nil {
			return nil, diag.Diagnostics{{
				Severity: diag.Error,
				Summary:  "Failed to validate Ardoq API connection",
				Detail:   err.Error(),
			}}
		}

		return c, nil
	}
}
