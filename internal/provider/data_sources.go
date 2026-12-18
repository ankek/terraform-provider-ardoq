package provider

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

func singularDataSource(cfg entityConfig, baseSchema map[string]*schema.Schema) *schema.Resource {
	dsSchema := dsSchemaFromResourceSchema(baseSchema)
	applyDocs(dsSchema, cfg.dsAttrDocs)
	dsSchema["id"].Computed = false
	dsSchema["id"].Optional = true
	dsSchema["id"].Description = fmt.Sprintf("OID of the %[1]s to read. Set either `id` or one or more of the filter "+
		"arguments; the lookup must match exactly one %[1]s.", cfg.resourceName)

	for _, key := range cfg.queryKeys {
		if s, ok := dsSchema[key]; ok {
			s.Computed = false
			s.Optional = true
		}
	}
	maps.Copy(dsSchema, cfg.filterOnly)
	applyDocs(dsSchema, cfg.dsFilterDocs)

	return &schema.Resource{
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
			c := m.(*client.Client)
			entity, err := readByIDOrFilters(ctx, c, cfg, d)
			if err != nil {
				return diag.Diagnostics{{
					Severity: diag.Error,
					Summary:  fmt.Sprintf("Error reading data source ardoq_%s", cfg.resourceName),
					Detail:   fmt.Sprintf("API endpoint: %s\nError: %s", cfg.path, withHint(err)),
				}}
			}
			if err := setStateFromEntity(cfg, d, entity, false); err != nil {
				return diag.FromErr(err)
			}
			if _, hasRaw := dsSchema["raw"]; hasRaw {
				_ = d.Set("raw", rawJSON(entity))
			}
			return nil
		},
		Description: cfg.dsDescription,
		Schema:      dsSchema,
	}
}

func pluralDataSource(cfg entityConfig, baseSchema map[string]*schema.Schema) *schema.Resource {
	pluralKey := cfg.collection
	dsItem := dsSchemaFromResourceSchema(baseSchema)
	applyDocs(dsItem, cfg.dsAttrDocs)

	s := map[string]*schema.Schema{
		pluralKey: {
			Type:     schema.TypeList,
			Computed: true,
			// SDKv2 does not publish descriptions of nested computed
			// attributes, so point at the singular data source instead.
			Description: fmt.Sprintf("The matching %[1]s, in the order the API returns them. Each item has the same "+
				"read-only attributes as the [`ardoq_%[2]s`](%[2]s.md) data source.", cfg.collection, cfg.resourceName),
			Elem: &schema.Resource{
				Schema: dsItem,
			},
		},
	}

	for _, key := range cfg.queryKeys {
		sch, ok := baseSchema[key]
		if !ok {
			sch, ok = cfg.filterOnly[key]
		}
		if ok {
			desc := sch.Description
			if d, has := cfg.dsFilterDocs[key]; has {
				desc = d
			}
			s[key] = &schema.Schema{
				Type:         sch.Type,
				Optional:     true,
				Description:  desc,
				Elem:         sch.Elem,
				ValidateFunc: sch.ValidateFunc,
			}
		}
	}

	return &schema.Resource{
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
			c := m.(*client.Client)
			filters := map[string]string{}
			for _, k := range cfg.queryKeys {
				if v, ok := d.GetOk(k); ok {
					filters[terraformToAPIKey(cfg, k)] = fmt.Sprintf("%v", v)
				}
			}

			entities, err := c.ListEntities(ctx, cfg.path, filters)
			if err != nil {
				return diag.Diagnostics{{
					Severity: diag.Error,
					Summary:  fmt.Sprintf("Error listing data source ardoq_%s", cfg.collection),
					Detail:   fmt.Sprintf("API endpoint: %s\nError: %s", cfg.path, withHint(err)),
				}}
			}

			flattened := make([]map[string]any, 0, len(entities))
			for _, entity := range entities {
				item := flattenEntity(cfg, entity, dsItem, nil)
				if _, hasRaw := dsItem["raw"]; hasRaw {
					item["raw"] = rawJSON(entity)
				}
				flattened = append(flattened, item)
			}

			if err := d.Set(pluralKey, flattened); err != nil {
				return diag.FromErr(err)
			}

			d.SetId(stableDataSourceID(filters) + "-" + strings.TrimSpace(fmt.Sprintf("%d", len(flattened))))
			return nil
		},
		Description: cfg.dsListDescription,
		Schema:      s,
	}
}

// applyDocs replaces the descriptions of the attributes named in docs.
func applyDocs(s map[string]*schema.Schema, docs map[string]string) {
	for k, d := range docs {
		if sch, ok := s[k]; ok {
			sch.Description = d
		}
	}
}

func dataSourceArdoqComponent() *schema.Resource {
	cfg := componentConfig()
	return singularDataSource(cfg, cfg.schema)
}

func dataSourceArdoqComponents() *schema.Resource {
	cfg := componentConfig()
	return pluralDataSource(cfg, cfg.schema)
}

func dataSourceArdoqReference() *schema.Resource {
	cfg := referenceConfig()
	return singularDataSource(cfg, cfg.schema)
}

func dataSourceArdoqReferences() *schema.Resource {
	cfg := referenceConfig()
	return pluralDataSource(cfg, cfg.schema)
}

func dataSourceArdoqWorkspace() *schema.Resource {
	cfg := workspaceConfig()
	return singularDataSource(cfg, cfg.schema)
}

func dataSourceArdoqWorkspaces() *schema.Resource {
	cfg := workspaceConfig()
	return pluralDataSource(cfg, cfg.schema)
}

func dataSourceArdoqWorkspaceContext() *schema.Resource {
	return &schema.Resource{
		Description: "Reads the metamodel of a workspace: its component types, reference types, custom fields and tags. " +
			"The Ardoq Public API cannot create or change these, so define them in the Ardoq UI and use this data source " +
			"to look up the `type_id`, reference `type` and custom field API keys that the resources need.",
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
			c := m.(*client.Client)
			workspaceID := d.Get("workspace_id").(string)

			entity, err := c.GetEntity(ctx, "/api/v2/workspaces", workspaceID+"/context")
			if err != nil {
				return diag.Diagnostics{{
					Severity: diag.Error,
					Summary:  "Error reading workspace context",
					Detail:   fmt.Sprintf("Workspace ID: %s\nAPI endpoint: /api/v2/workspaces/%s/context\nError: %s", workspaceID, workspaceID, withHint(err)),
				}}
			}

			d.SetId(workspaceID)

			if v, ok := entity["rootWorkspace"]; ok {
				_ = d.Set("root_workspace", v)
			}

			// Component types
			if rawTypes, ok := entity["componentTypes"].([]any); ok {
				types := make([]map[string]any, 0, len(rawTypes))
				for _, rt := range rawTypes {
					if m, ok := rt.(map[string]any); ok {
						item := map[string]any{}
						if v, ok := m["typeId"]; ok {
							item["type_id"] = fmt.Sprintf("%v", v)
						}
						if v, ok := m["name"]; ok {
							item["name"] = fmt.Sprintf("%v", v)
						}
						if v, ok := m["color"]; ok && v != nil {
							item["color"] = fmt.Sprintf("%v", v)
						} else {
							item["color"] = ""
						}
						if v, ok := m["icon"]; ok && v != nil {
							item["icon"] = fmt.Sprintf("%v", v)
						} else {
							item["icon"] = ""
						}
						if v, ok := m["image"]; ok && v != nil {
							item["image"] = fmt.Sprintf("%v", v)
						} else {
							item["image"] = ""
						}
						if v, ok := m["shape"]; ok && v != nil {
							item["shape"] = fmt.Sprintf("%v", v)
						} else {
							item["shape"] = ""
						}
						if fields, ok := m["customFields"].([]any); ok {
							strs := make([]any, 0, len(fields))
							for _, f := range fields {
								strs = append(strs, fmt.Sprintf("%v", f))
							}
							item["custom_fields"] = strs
						} else {
							item["custom_fields"] = []any{}
						}
						types = append(types, item)
					}
				}
				_ = d.Set("component_types", types)
			}

			// Reference types
			if rawTypes, ok := entity["referenceTypes"].([]any); ok {
				types := make([]map[string]any, 0, len(rawTypes))
				for _, rt := range rawTypes {
					if m, ok := rt.(map[string]any); ok {
						item := map[string]any{}
						if v, ok := m["type"]; ok {
							switch n := v.(type) {
							case float64:
								item["type"] = int(n)
							default:
								item["type"] = 0
							}
						}
						if v, ok := m["name"]; ok {
							item["name"] = fmt.Sprintf("%v", v)
						}
						if fields, ok := m["customFields"].([]any); ok {
							strs := make([]any, 0, len(fields))
							for _, f := range fields {
								strs = append(strs, fmt.Sprintf("%v", f))
							}
							item["custom_fields"] = strs
						} else {
							item["custom_fields"] = []any{}
						}
						types = append(types, item)
					}
				}
				_ = d.Set("reference_types", types)
			}

			// Custom fields
			if rawFields, ok := entity["customFields"].([]any); ok {
				fields := make([]map[string]any, 0, len(rawFields))
				for _, rf := range rawFields {
					if m, ok := rf.(map[string]any); ok {
						item := map[string]any{}
						if v, ok := m["apiKey"]; ok {
							item["api_key"] = fmt.Sprintf("%v", v)
						}
						if v, ok := m["label"]; ok {
							item["label"] = fmt.Sprintf("%v", v)
						}
						if v, ok := m["type"]; ok {
							item["type"] = fmt.Sprintf("%v", v)
						}
						if v, ok := m["description"]; ok && v != nil {
							item["description"] = fmt.Sprintf("%v", v)
						} else {
							item["description"] = ""
						}
						if v, ok := m["defaultValue"]; ok && v != nil {
							item["default_value"] = fmt.Sprintf("%v", v)
						} else {
							item["default_value"] = ""
						}
						if v, ok := m["calculated"]; ok {
							item["calculated"] = v
						} else {
							item["calculated"] = false
						}
						if v, ok := m["readOnly"]; ok {
							item["read_only"] = v
						} else {
							item["read_only"] = false
						}
						if opts, ok := m["options"].([]any); ok {
							strs := make([]any, 0, len(opts))
							for _, o := range opts {
								strs = append(strs, fmt.Sprintf("%v", o))
							}
							item["options"] = strs
						} else {
							item["options"] = []any{}
						}
						fields = append(fields, item)
					}
				}
				_ = d.Set("fields", fields)
			}

			// Tags
			if rawTags, ok := entity["tags"].([]any); ok {
				tags := make([]any, 0, len(rawTags))
				for _, rt := range rawTags {
					if m, ok := rt.(map[string]any); ok {
						if name, ok := m["name"]; ok {
							tags = append(tags, fmt.Sprintf("%v", name))
						}
					}
				}
				_ = d.Set("tags", tags)
			}

			_ = d.Set("raw", rawJSON(entity))

			return nil
		},
		Schema: map[string]*schema.Schema{
			"workspace_id": {
				Type:         schema.TypeString,
				Required:     true,
				ValidateFunc: validateOID,
				Description:  "OID of the workspace to read context for.",
			},
			"root_workspace": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "The workspace OID (same as `workspace_id`).",
			},
			"component_types": {
				Type:     schema.TypeList,
				Computed: true,
				Description: "Component types defined in the workspace's model. Each item has `type_id` (use it as `type_id` of " +
					"`ardoq_component`), `name`, `color`, `icon`, `image`, `shape` (the type's default appearance) and " +
					"`custom_fields` (API keys of the fields available on the type).",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"type_id":       {Type: schema.TypeString, Computed: true, Description: "Internal type identifier (e.g. p78263746293840)."},
						"name":          {Type: schema.TypeString, Computed: true, Description: "Human readable type name."},
						"color":         {Type: schema.TypeString, Computed: true, Description: "Default color of components of this type."},
						"icon":          {Type: schema.TypeString, Computed: true, Description: "Default icon of components of this type."},
						"image":         {Type: schema.TypeString, Computed: true, Description: "Default image of components of this type."},
						"shape":         {Type: schema.TypeString, Computed: true, Description: "Default shape of components of this type."},
						"custom_fields": {Type: schema.TypeList, Computed: true, Elem: &schema.Schema{Type: schema.TypeString}, Description: "Custom field keys supported by this type."},
					},
				},
			},
			"reference_types": {
				Type:     schema.TypeList,
				Computed: true,
				Description: "Reference types defined in the workspace's model. Each item has `type` (the integer to use as " +
					"`type` of `ardoq_reference`), `name` and `custom_fields` (API keys of the fields available on the type).",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"type":          {Type: schema.TypeInt, Computed: true, Description: "Reference type identifier (integer)."},
						"name":          {Type: schema.TypeString, Computed: true, Description: "Human readable type name."},
						"custom_fields": {Type: schema.TypeList, Computed: true, Elem: &schema.Schema{Type: schema.TypeString}, Description: "Custom field keys supported by this type."},
					},
				},
			},
			"fields": {
				Type:     schema.TypeList,
				Computed: true,
				Description: "Custom fields available in the workspace. Each item has `api_key` (the key to use in `custom_fields`), " +
					"`label`, `type` (e.g. `Text`, `Number`, `List`), `description`, `default_value`, `options` (allowed values of " +
					"list fields), `calculated` and `read_only` (fields you cannot write).",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"api_key":       {Type: schema.TypeString, Computed: true, Description: "Field API key for use in custom_fields."},
						"label":         {Type: schema.TypeString, Computed: true, Description: "Human readable field label."},
						"type":          {Type: schema.TypeString, Computed: true, Description: "Field type (e.g. Number, Text, List)."},
						"description":   {Type: schema.TypeString, Computed: true, Description: "Field description."},
						"default_value": {Type: schema.TypeString, Computed: true, Description: "Default value of the field."},
						"calculated":    {Type: schema.TypeBool, Computed: true, Description: "True if field is calculated and read-only."},
						"read_only":     {Type: schema.TypeBool, Computed: true, Description: "True if the field cannot be written."},
						"options":       {Type: schema.TypeList, Computed: true, Elem: &schema.Schema{Type: schema.TypeString}, Description: "Allowed values for list-type fields."},
					},
				},
			},
			"tags": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "Names of the tags available in the workspace.",
				Elem:        &schema.Schema{Type: schema.TypeString},
			},
			"raw": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Full JSON response of the workspace context endpoint, for data not exposed as attributes. Decode with `jsondecode()`.",
			},
		},
	}
}

// dataSourceConfig derives a data source config from a resource config:
// Terraform-only lifecycle attributes are removed from the schema.
func dataSourceConfig(cfg entityConfig) entityConfig {
	s := make(map[string]*schema.Schema, len(cfg.schema))
	for k, v := range cfg.schema {
		if k == attrUniqueBy || k == attrDeleteOnDestroy {
			continue
		}
		s[k] = v
	}
	cfg.schema = s
	return cfg
}

func componentConfig() entityConfig {
	cfg := dataSourceConfig(componentEntityConfig())
	cfg.dsDescription = "Reads one Ardoq component, by OID or by filters such as name, workspace and type. " +
		"The lookup fails unless it matches exactly one component."
	cfg.dsListDescription = "Lists Ardoq components that match the filters. All filters are optional and combined with AND; " +
		"without filters, every component the API token can read is returned."
	cfg.dsFilterDocs = map[string]string{
		"name":           "Filter: component name.",
		"root_workspace": "Filter: OID of the workspace the component belongs to.",
		"parent":         "Filter: OID of the parent component.",
		"component_key":  "Filter: component key generated by Ardoq.",
		"type_id":        "Filter: component type id. Look types up with `ardoq_workspace_context`.",
	}
	cfg.dsAttrDocs = map[string]string{
		"root_workspace":    "OID of the workspace the component belongs to.",
		"type_id":           "Component type id.",
		"description":       "Component description.",
		"parent":            "OID of the parent component. Empty for root components.",
		"color":             "Component color, if it overrides the default of the component type.",
		"shape":             "Component shape, if it overrides the default of the component type.",
		"icon":              "Component icon, if it overrides the default of the component type.",
		"image":             "Component image, if it overrides the default of the component type.",
		attrCustomFields:    "All custom fields of the component as a JSON object. Decode with `jsondecode()`.",
		attrCustomFieldsAll: "Same as `custom_fields`; present for symmetry with the `ardoq_component` resource.",
	}
	return cfg
}

func referenceConfig() entityConfig {
	cfg := dataSourceConfig(referenceEntityConfig())
	cfg.dsDescription = "Reads one Ardoq reference, by OID or by filters such as source, target and type. " +
		"The lookup fails unless it matches exactly one reference."
	cfg.dsListDescription = "Lists Ardoq references that match the filters. All filters are optional and combined with AND; " +
		"without filters, every reference the API token can read is returned."
	cfg.dsFilterDocs = map[string]string{
		"source":           "Filter: OID of the source component.",
		"target":           "Filter: OID of the target component.",
		"type":             "Filter: reference type. Look types up with `ardoq_workspace_context`.",
		"root_workspace":   "Filter: OID of the source component's workspace.",
		"target_workspace": "Filter: OID of the target component's workspace.",
		"display_text":     "Filter: display label of the reference.",
	}
	cfg.dsAttrDocs = map[string]string{
		"source":            "OID of the source component.",
		"target":            "OID of the target component.",
		"type":              "Reference type (an integer; see `ardoq_workspace_context`).",
		"display_text":      "Display label of the reference.",
		"description":       "Reference description.",
		"root_workspace":    "OID of the source component's workspace.",
		"target_workspace":  "OID of the target component's workspace.",
		attrCustomFields:    "All custom fields of the reference as a JSON object. Decode with `jsondecode()`.",
		attrCustomFieldsAll: "Same as `custom_fields`; present for symmetry with the `ardoq_reference` resource.",
	}
	return cfg
}

func workspaceConfig() entityConfig {
	return entityConfig{
		resourceName: "workspace",
		collection:   "workspaces",
		path:         "/api/v2/workspaces",
		queryKeys:    []string{"name", "workspace_key", "component_model"},
		tfToAPI:      defaultTFToAPI(),
		schema:       resourceArdoqWorkspace().Schema,
		dsDescription: "Reads one Ardoq workspace, by OID or by name or key. The lookup fails unless it matches exactly " +
			"one workspace. Workspaces cannot be created or changed through the Ardoq Public API.",
		dsListDescription: "Lists Ardoq workspaces, optionally filtered by name, key or the model (metamodel) they use. " +
			"Without filters, every workspace the API token can read is returned.",
		dsFilterDocs: map[string]string{
			"name":          "Filter: workspace name.",
			"workspace_key": "Filter: workspace key generated by Ardoq.",
		},
		filterOnly: map[string]*schema.Schema{
			"component_model": {Type: schema.TypeString, Optional: true, ValidateFunc: validateOID,
				Description: "Filter: OID of the model (metamodel) that the workspace uses. The API does not return it, so it is not set from the result."},
		},
	}
}
