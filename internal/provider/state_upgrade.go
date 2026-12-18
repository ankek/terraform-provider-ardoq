package provider

import (
	"context"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// Schema version 1 changed the meaning of custom_fields: version 0 stored
// every custom field returned by Ardoq, version 1 stores only the keys managed
// in configuration (everything else lives in custom_fields_all). Without an
// upgrade, the first plan after upgrading would treat every server-side key
// as "removed from configuration" and send null for it, wiping fields in
// Ardoq. Version 1 also added delete_on_destroy, which old state lacks.

const currentSchemaVersion = 1

func componentSchemaV0() map[string]*schema.Schema {
	return map[string]*schema.Schema{
		"id":             {Type: schema.TypeString, Computed: true},
		"version":        {Type: schema.TypeInt, Computed: true},
		"name":           {Type: schema.TypeString, Required: true},
		"root_workspace": {Type: schema.TypeString, Required: true},
		"type_id":        {Type: schema.TypeString, Required: true},
		"description":    {Type: schema.TypeString, Optional: true},
		"parent":         {Type: schema.TypeString, Optional: true},
		"component_key":  {Type: schema.TypeString, Optional: true, Computed: true},
		"color":          {Type: schema.TypeString, Optional: true},
		"shape":          {Type: schema.TypeString, Optional: true},
		"icon":           {Type: schema.TypeString, Optional: true},
		"image":          {Type: schema.TypeString, Optional: true},
		"custom_fields":  {Type: schema.TypeString, Optional: true},
	}
}

func referenceSchemaV0() map[string]*schema.Schema {
	return map[string]*schema.Schema{
		"id":               {Type: schema.TypeString, Computed: true},
		"version":          {Type: schema.TypeInt, Computed: true},
		"root_workspace":   {Type: schema.TypeString, Optional: true, Computed: true},
		"source":           {Type: schema.TypeString, Required: true},
		"target_workspace": {Type: schema.TypeString, Optional: true, Computed: true},
		"target":           {Type: schema.TypeString, Required: true},
		"type":             {Type: schema.TypeInt, Required: true},
		"display_text":     {Type: schema.TypeString, Optional: true},
		"description":      {Type: schema.TypeString, Optional: true},
		"custom_fields":    {Type: schema.TypeString, Optional: true},
	}
}

func impliedType(s map[string]*schema.Schema) cty.Type {
	return (&schema.Resource{Schema: s}).CoreConfigSchema().ImpliedType()
}

func stateUpgraders(v0 map[string]*schema.Schema) []schema.StateUpgrader {
	return []schema.StateUpgrader{{
		Version: 0,
		Type:    impliedType(v0),
		Upgrade: upgradeStateV0toV1,
	}}
}

func upgradeStateV0toV1(_ context.Context, raw map[string]interface{}, _ interface{}) (map[string]interface{}, error) {
	if raw == nil {
		raw = map[string]interface{}{}
	}
	all := "{}"
	if cf, ok := raw[attrCustomFields].(string); ok && cf != "" {
		all = cf
	}
	raw[attrCustomFieldsAll] = all
	// Start with no managed keys: configured keys show up once as additions
	// (a PATCH with unchanged values) instead of unconfigured keys being nulled.
	raw[attrCustomFields] = "{}"
	if _, ok := raw[attrDeleteOnDestroy]; !ok {
		raw[attrDeleteOnDestroy] = true
	}
	return raw, nil
}
