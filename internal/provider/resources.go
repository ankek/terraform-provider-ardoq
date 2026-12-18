package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

func buildResource(cfg entityConfig, customizeDiff schema.CustomizeDiffFunc, schemaV0 map[string]*schema.Schema) *schema.Resource {
	return &schema.Resource{
		SchemaVersion:  currentSchemaVersion,
		StateUpgraders: stateUpgraders(schemaV0),
		CreateContext:  buildCreate(cfg),
		ReadContext:    buildRead(cfg),
		UpdateContext:  buildUpdate(cfg),
		DeleteContext:  buildDelete(cfg),
		Importer: &schema.ResourceImporter{
			StateContext: func(ctx context.Context, d *schema.ResourceData, m any) ([]*schema.ResourceData, error) {
				// Local-only attributes are not returned by the API; set their
				// defaults so an imported resource does not show a diff.
				if err := d.Set(attrDeleteOnDestroy, true); err != nil {
					return nil, err
				}
				return []*schema.ResourceData{d}, nil
			},
		},
		CustomizeDiff: customizeDiff,
		Description:   cfg.description,
		Schema:        cfg.schema,
	}
}

const versionDescription = "Version of the entity in Ardoq; it increases with every change. Updates send it to detect " +
	"edits made outside Terraform (see the provider's `version_conflict_strategy`)."

// appearanceSchema returns the optional appearance overrides of a component.
func appearanceSchema(what string) *schema.Schema {
	return &schema.Schema{Type: schema.TypeString, Optional: true,
		Description: fmt.Sprintf("Component %s, overriding the default of the component type. Removing it clears the override.", what)}
}

// lifecycleSchema adds the Terraform-only attributes shared by all managed
// entities.
func lifecycleSchema(s map[string]*schema.Schema, uniqueByHelp string) map[string]*schema.Schema {
	s[attrUniqueBy] = &schema.Schema{
		Type:     schema.TypeSet,
		Optional: true,
		Elem:     &schema.Schema{Type: schema.TypeString},
		Description: "Create-or-adopt: when set, the resource is created with an Ardoq Batch API **upsert**. " +
			"If exactly one existing entity matches these fields it is adopted and updated with this configuration " +
			"instead of creating a duplicate; if none matches a new one is created; if several match, creation fails. " +
			"Supported combinations: " + uniqueByHelp + ". Only used on create. When the values are known at plan time, " +
			"the plan shows a warning naming the existing entity that will be adopted.",
	}
	s[attrDeleteOnDestroy] = &schema.Schema{
		Type:     schema.TypeBool,
		Optional: true,
		Default:  true,
		Description: "Whether `terraform destroy` deletes the entity in Ardoq. Set to `false` to only remove it " +
			"from Terraform state (useful for entities adopted with `unique_by`).",
	}
	s[attrCustomFieldsAll] = &schema.Schema{
		Type:        schema.TypeString,
		Computed:    true,
		Description: "All custom fields of the entity as returned by Ardoq (JSON), including fields not managed in `custom_fields`.",
	}
	return s
}

func buildCreate(cfg entityConfig) schema.CreateContextFunc {
	return func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
		c := m.(*client.Client)
		payload, err := mapToPayload(cfg, d, false)
		if err != nil {
			return diag.Diagnostics{{Severity: diag.Error, Summary: "Invalid custom_fields", Detail: err.Error()}}
		}

		var entity map[string]any
		if raw, ok := d.GetOk(attrUniqueBy); ok && raw.(*schema.Set).Len() > 0 {
			entity, err = upsertEntity(ctx, c, cfg, raw.(*schema.Set), payload)
			if err != nil {
				return resourceErrorDiag("create (upsert)", cfg.resourceName, "/api/v2/batch", "", err)
			}
		} else {
			entity, err = c.CreateEntity(ctx, cfg.path, payload)
			if err != nil {
				return resourceErrorDiag("create", cfg.resourceName, cfg.path, "", err)
			}
		}
		if err := setStateFromEntity(cfg, d, entity, true); err != nil {
			return diag.FromErr(err)
		}
		return nil
	}
}

// upsertEntity creates or adopts an entity with a single-item batch upsert
// and returns the resulting entity.
func upsertEntity(ctx context.Context, c *client.Client, cfg entityConfig, uniqueBy *schema.Set, body map[string]any) (map[string]any, error) {
	keys := make([]string, 0, uniqueBy.Len())
	for _, v := range uniqueBy.List() {
		keys = append(keys, v.(string))
	}
	apiKeys, _, err := normalizeUniqueBy(cfg.resourceName, keys)
	if err != nil {
		return nil, err
	}

	const batchID = "terraform"
	ops := &client.BatchOperations{Upsert: []client.BatchUpsert{{BatchID: batchID, UniqueBy: apiKeys, Body: body}}}
	req := &client.BatchRequest{Options: &client.BatchOptions{RespondWithEntities: true}}
	var result func(*client.BatchResponse) client.BatchResult
	switch cfg.collection {
	case "components":
		req.Components = ops
		result = func(r *client.BatchResponse) client.BatchResult { return r.Components }
	case "references":
		req.References = ops
		result = func(r *client.BatchResponse) client.BatchResult { return r.References }
	default:
		return nil, fmt.Errorf("upsert is not supported for %s", cfg.collection)
	}

	resp, err := c.Batch(ctx, req)
	if err != nil {
		return nil, err
	}
	item, _, err := result(resp).FindUpserted(batchID)
	if err != nil {
		return nil, err
	}
	if len(item.Body) > 0 {
		return item.Body, nil
	}
	return c.GetEntity(ctx, cfg.path, item.ID)
}

func buildRead(cfg entityConfig) schema.ReadContextFunc {
	return func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
		c := m.(*client.Client)
		entity, err := c.GetEntity(ctx, cfg.path, d.Id())
		if err != nil {
			return handleReadError(err, d, d.Id())
		}
		if err := setStateFromEntity(cfg, d, entity, true); err != nil {
			return diag.FromErr(err)
		}
		return nil
	}
}

func buildUpdate(cfg entityConfig) schema.UpdateContextFunc {
	return func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
		c := m.(*client.Client)
		payload, err := mapToPayload(cfg, d, true)
		if err != nil {
			return diag.Diagnostics{{Severity: diag.Error, Summary: "Invalid custom_fields", Detail: err.Error()}}
		}
		if len(payload) == 0 {
			// Only Terraform-local attributes changed (e.g. delete_on_destroy).
			return nil
		}
		ifVersionMatch := c.IfVersionMatch(parseVersion(d.Get("version")))

		entity, err := c.PatchEntity(ctx, cfg.path, d.Id(), ifVersionMatch, payload)
		if err != nil {
			return resourceErrorDiag("update", cfg.resourceName, cfg.path, d.Id(), err)
		}
		if err := setStateFromEntity(cfg, d, entity, true); err != nil {
			return diag.FromErr(err)
		}
		return nil
	}
}

func buildDelete(cfg entityConfig) schema.DeleteContextFunc {
	return func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
		if !d.Get(attrDeleteOnDestroy).(bool) {
			id := d.Id()
			d.SetId("")
			return diag.Diagnostics{{
				Severity: diag.Warning,
				Summary:  fmt.Sprintf("ardoq_%s %s removed from state only", cfg.resourceName, id),
				Detail:   "delete_on_destroy is false, so the entity was not deleted in Ardoq.",
			}}
		}
		c := m.(*client.Client)
		err := c.DeleteEntity(ctx, cfg.path, d.Id())
		if err != nil {
			if apiErr, ok := err.(*client.APIError); ok && apiErr.StatusCode == 404 {
				d.SetId("")
				return nil
			}
			return resourceErrorDiag("delete", cfg.resourceName, cfg.path, d.Id(), err)
		}
		d.SetId("")
		return nil
	}
}

// customizeDiffCommon validates unique_by and marks attributes that the API
// recomputes on change as unknown, so plans match the applied result.
func customizeDiffCommon(cfg entityConfig, recompute map[string][]string) schema.CustomizeDiffFunc {
	return func(ctx context.Context, d *schema.ResourceDiff, m any) error {
		if raw, ok := d.GetOk(attrUniqueBy); ok {
			keys := []string{}
			for _, v := range raw.(*schema.Set).List() {
				keys = append(keys, v.(string))
			}
			_, customField, err := normalizeUniqueBy(cfg.resourceName, keys)
			if err != nil {
				return err
			}
			if customField != "" && d.NewValueKnown(attrCustomFields) {
				cf, err := parseJSONObject(d.Get(attrCustomFields).(string))
				if err == nil {
					if _, ok := cf[customField]; !ok {
						return fmt.Errorf("unique_by uses custom field %q, which must also be set in custom_fields", customField)
					}
				}
			}
		}

		if d.Id() == "" {
			return nil
		}
		changed := false
		for k, sch := range cfg.schema {
			if k == "id" || k == "version" || cfg.localOnly[k] || (sch.Computed && !sch.Optional) {
				continue
			}
			if d.HasChange(k) {
				changed = true
				for _, dep := range recompute[k] {
					if err := d.SetNewComputed(dep); err != nil {
						return err
					}
				}
			}
		}
		if changed {
			for _, k := range append([]string{"version"}, metaChangesOnUpdate...) {
				if _, ok := cfg.schema[k]; !ok {
					continue
				}
				if err := d.SetNewComputed(k); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

func componentEntityConfig() entityConfig {
	tfToAPI := defaultTFToAPI()
	// The API's component "type" is the type name; "type" in Terraform is
	// only used for the reference type id.
	tfToAPI["type_name"] = "type"
	return entityConfig{
		resourceName: "component",
		collection:   "components",
		description: "Manages one Ardoq component. Set `unique_by` to adopt a component that already exists instead of " +
			"creating a duplicate. To manage many components of a workspace in one transactional request, use " +
			"`ardoq_component_set`.",
		path:      "/api/v2/components",
		queryKeys: []string{"name", "root_workspace", "parent", "component_key", "type_id"},
		tfToAPI:   tfToAPI,
		localOnly: defaultLocalOnly(),
		clearValue: map[string]any{
			"description": nil,
			"parent":      nil,
			"color":       nil,
			"shape":       nil,
			"icon":        nil,
			"image":       nil,
		},
		schema: lifecycleSchema(withMetaSchema(map[string]*schema.Schema{
			"id":             {Type: schema.TypeString, Computed: true, Description: "Component OID."},
			"version":        {Type: schema.TypeInt, Computed: true, Description: versionDescription},
			"name":           {Type: schema.TypeString, Required: true, Description: "Component name."},
			"root_workspace": {Type: schema.TypeString, Required: true, ForceNew: true, ValidateFunc: validateOID, Description: "Workspace the component belongs to. Changing forces recreation."},
			"type_id":        {Type: schema.TypeString, Required: true, ForceNew: true, Description: "Component type id. Changing forces recreation (the Ardoq API cannot change a component's type)."},
			"type_name":      {Type: schema.TypeString, Computed: true, Description: "Name of the component type (read-only)."},
			"description":    {Type: schema.TypeString, Optional: true, Description: "Component description. Removing it clears the value in Ardoq."},
			"parent":         {Type: schema.TypeString, Optional: true, ValidateFunc: validateOID, Description: "Parent component OID. Removing it makes the component a root component."},
			"component_key":  {Type: schema.TypeString, Computed: true, Description: "Human-readable key generated by Ardoq (read-only)."},
			"color":          appearanceSchema("color"),
			"shape":          appearanceSchema("shape"),
			"icon":           appearanceSchema("icon"),
			"image":          appearanceSchema("image"),
			"custom_fields":  {Type: schema.TypeString, Optional: true, Default: "{}", Description: "Custom fields managed by Terraform, as a JSON object (use `jsonencode`). Only these keys are tracked; keys removed from configuration are cleared in Ardoq.", DiffSuppressFunc: suppressEquivalentJSON},
		}), "`[\"name\", \"root_workspace\"]` or `[\"custom_fields.<field>\", \"root_workspace\"]`"),
	}
}

func referenceEntityConfig() entityConfig {
	return entityConfig{
		resourceName: "reference",
		collection:   "references",
		description: "Manages one Ardoq reference (a typed link from a source component to a target component). Set " +
			"`unique_by` to adopt a reference that already exists instead of creating a duplicate. To manage many " +
			"references in one transactional request, use `ardoq_reference_set`.",
		path:      "/api/v2/references",
		queryKeys: []string{"source", "target", "type", "root_workspace", "target_workspace", "display_text"},
		tfToAPI:   defaultTFToAPI(),
		localOnly: defaultLocalOnly(),
		clearValue: map[string]any{
			"description": nil,
			// display_text cannot be cleared: the API rejects both "" and null
			// (400, verified against Ardoq). It is Optional+Computed instead.
		},
		schema: lifecycleSchema(withMetaSchema(map[string]*schema.Schema{
			"id":               {Type: schema.TypeString, Computed: true, Description: "Reference OID."},
			"version":          {Type: schema.TypeInt, Computed: true, Description: versionDescription},
			"root_workspace":   {Type: schema.TypeString, Computed: true, Description: "Workspace of the source component (read-only, derived by Ardoq)."},
			"source":           {Type: schema.TypeString, Required: true, ValidateFunc: validateOID, Description: "Source component OID. Can be changed in place."},
			"target_workspace": {Type: schema.TypeString, Computed: true, Description: "Workspace of the target component (read-only, derived by Ardoq)."},
			"target":           {Type: schema.TypeString, Required: true, ValidateFunc: validateOID, Description: "Target component OID. Can be changed in place."},
			"type":             {Type: schema.TypeInt, Required: true, ForceNew: true, Description: "Reference type. Changing forces recreation (the Ardoq API cannot change a reference's type)."},
			"display_text":     {Type: schema.TypeString, Optional: true, Computed: true, Description: "Display label. The Ardoq API cannot clear it: removing it from configuration keeps the current value."},
			"description":      {Type: schema.TypeString, Optional: true, Description: "Reference description. Removing it clears the value in Ardoq."},
			"custom_fields":    {Type: schema.TypeString, Optional: true, Default: "{}", Description: "Custom fields managed by Terraform, as a JSON object (use `jsonencode`). Only these keys are tracked; keys removed from configuration are cleared in Ardoq.", DiffSuppressFunc: suppressEquivalentJSON},
		}), "`[\"source\", \"type\"]`, `[\"target\", \"type\"]`, `[\"source\", \"target\", \"type\"]` or `[\"custom_fields.<field>\", \"source.root_workspace\"]`"),
	}
}

func resourceArdoqComponent() *schema.Resource {
	cfg := componentEntityConfig()
	return buildResource(cfg, customizeDiffCommon(cfg, map[string][]string{
		attrCustomFields: {attrCustomFieldsAll},
	}), componentSchemaV0())
}

func resourceArdoqReference() *schema.Resource {
	cfg := referenceEntityConfig()
	return buildResource(cfg, customizeDiffCommon(cfg, map[string][]string{
		"source":         {"root_workspace"},
		"target":         {"target_workspace"},
		attrCustomFields: {attrCustomFieldsAll},
	}), referenceSchemaV0())
}

func resourceArdoqWorkspace() *schema.Resource {
	// Workspaces are read-only in the Ardoq Public API (no POST/PATCH/DELETE).
	// This function exists only to provide the schema for data sources.
	return &schema.Resource{
		Schema: withMetaSchema(map[string]*schema.Schema{
			"id":            {Type: schema.TypeString, Computed: true, Description: "Workspace OID."},
			"version":       {Type: schema.TypeInt, Computed: true, Description: versionDescription},
			"name":          {Type: schema.TypeString, Required: true, Description: "Workspace name."},
			"description":   {Type: schema.TypeString, Optional: true, Description: "Workspace description."},
			"workspace_key": {Type: schema.TypeString, Optional: true, Computed: true, Description: "Workspace key generated by Ardoq."},
			"start_view":    {Type: schema.TypeString, Optional: true, Description: "View that opens first in the Ardoq UI."},
			"views": {
				Type:        schema.TypeList,
				Optional:    true,
				Elem:        &schema.Schema{Type: schema.TypeString},
				Description: "Views enabled for the workspace.",
			},
		}),
	}
}

// Models and fields are not exposed in the Ardoq Public API. Use the
// ardoq_workspace_context data source to read component types, reference
// types and fields of a workspace.
