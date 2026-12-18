package provider

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

// metaFields maps the `_meta` object that Ardoq returns on every entity to
// computed Terraform attributes. The user names and emails (userDetail) are
// plain attributes by default. Two switches control them:
//   - provider attribute include_user_details = false leaves them empty
//     (the client removes them from responses), and
//   - env var ARDOQ_SENSITIVE_USER_DETAILS=true marks them sensitive. This
//     has to be an environment variable: Terraform reads the provider schema
//     (including sensitivity) before it reads the provider configuration.
var metaFields = []struct {
	api, tf, desc string
	userDetail    bool
}{
	{"created", "created", "UTC timestamp when the entity was created in Ardoq.", false},
	{"lastUpdated", "last_updated", "UTC timestamp when the entity was last updated in Ardoq.", false},
	{"createdBy", "created_by", "Ardoq user id of the user that created the entity.", false},
	{"lastModifiedBy", "last_modified_by", "Ardoq user id of the user that last modified the entity.", false},
	{"createdByName", "created_by_name", "Name of the user that created the entity." + userDetailNote, true},
	{"createdByEmail", "created_by_email", "Email of the user that created the entity." + userDetailNote, true},
	{"lastModifiedByName", "last_modified_by_name", "Name of the user that last modified the entity." + userDetailNote, true},
	{"lastModifiedByEmail", "last_modified_by_email", "Email of the user that last modified the entity." + userDetailNote, true},
}

const (
	envSensitiveUserDetails = "ARDOQ_SENSITIVE_USER_DETAILS"
	userDetailNote          = " Empty when the provider sets `include_user_details = false`; sensitive when the environment variable `" +
		envSensitiveUserDetails + "=true` is set."
)

// sensitiveUserDetails reports whether ARDOQ_SENSITIVE_USER_DETAILS enables
// sensitive user details. Invalid values are rejected when the provider is
// configured (validateSensitiveUserDetailsEnv).
func sensitiveUserDetails() bool {
	v, err := strconv.ParseBool(strings.TrimSpace(os.Getenv(envSensitiveUserDetails)))
	return err == nil && v
}

func validateSensitiveUserDetailsEnv() error {
	raw := strings.TrimSpace(os.Getenv(envSensitiveUserDetails))
	if raw == "" {
		return nil
	}
	if _, err := strconv.ParseBool(raw); err != nil {
		return fmt.Errorf("%s must be true or false, got %q", envSensitiveUserDetails, raw)
	}
	return nil
}

// metaChangesOnUpdate lists the metadata attributes that Ardoq changes on
// every update; plans mark them unknown when the entity changes.
var metaChangesOnUpdate = []string{"last_updated", "last_modified_by", "last_modified_by_name", "last_modified_by_email"}

// withMetaSchema adds the computed metadata attributes to s and returns it.
func withMetaSchema(s map[string]*schema.Schema) map[string]*schema.Schema {
	sensitive := sensitiveUserDetails()
	for _, f := range metaFields {
		s[f.tf] = &schema.Schema{Type: schema.TypeString, Computed: true, Sensitive: f.userDetail && sensitive, Description: f.desc}
	}
	return s
}

// flattenMeta copies the metadata of entity into out, using "" for missing
// values. Only attributes present in sch are set (sch nil means all).
func flattenMeta(entity map[string]interface{}, sch map[string]*schema.Schema, out map[string]interface{}) {
	meta, _ := entity["_meta"].(map[string]interface{})
	for _, f := range metaFields {
		if sch != nil {
			if _, ok := sch[f.tf]; !ok {
				continue
			}
		}
		out[f.tf] = stringOrEmpty(meta[f.api])
	}
}

// --- ardoq_me ---

func dataSourceArdoqMe() *schema.Resource {
	return &schema.Resource{
		Description: "Reads the organization and user that the provider's API token belongs to (`GET /api/v2/me`).",
		Schema: map[string]*schema.Schema{
			"id":         {Type: schema.TypeString, Computed: true, Description: "Organization label."},
			"org_name":   {Type: schema.TypeString, Computed: true, Description: "Name of the organization."},
			"org_label":  {Type: schema.TypeString, Computed: true, Description: "Label of the organization (the `X-org` value)."},
			"user_email": {Type: schema.TypeString, Computed: true, Description: "Email of the user the API token belongs to."},
		},
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			c := m.(*client.Client)
			me, err := c.GetEntity(ctx, "/api/v2", "me")
			if err != nil {
				return dsError("Error reading ardoq_me", err)
			}
			org, _ := me["org"].(map[string]interface{})
			user, _ := me["user"].(map[string]interface{})
			label := stringOrEmpty(org["label"])
			if err := setFlat(d, map[string]interface{}{
				"id":         label,
				"org_name":   stringOrEmpty(org["name"]),
				"org_label":  label,
				"user_email": stringOrEmpty(user["email"]),
			}); err != nil {
				return diag.FromErr(err)
			}
			if d.Id() == "" {
				d.SetId("me")
			}
			return nil
		},
	}
}
