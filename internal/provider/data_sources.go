package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

func singularDataSource(cfg entityConfig, baseSchema map[string]*schema.Schema) *schema.Resource {
	dsSchema := dsSchemaFromResourceSchema(baseSchema)
	dsSchema["id"].Computed = false
	dsSchema["id"].Optional = true

	for _, key := range cfg.queryKeys {
		if s, ok := dsSchema[key]; ok {
			s.Computed = false
			s.Optional = true
		}
	}
	for key, s := range cfg.filterOnly {
		dsSchema[key] = s
	}

	return &schema.Resource{
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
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
		Schema: dsSchema,
	}
}

func pluralDataSource(cfg entityConfig, baseSchema map[string]*schema.Schema) *schema.Resource {
	pluralKey := cfg.collection
	dsItem := dsSchemaFromResourceSchema(baseSchema)

	s := map[string]*schema.Schema{
		pluralKey: {
			Type:     schema.TypeList,
			Computed: true,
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
			s[key] = &schema.Schema{
				Type:         sch.Type,
				Optional:     true,
				Description:  sch.Description,
				Elem:         sch.Elem,
				ValidateFunc: sch.ValidateFunc,
			}
		}
	}

	return &schema.Resource{
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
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

			flattened := make([]map[string]interface{}, 0, len(entities))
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
		Schema: s,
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
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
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
			if rawTypes, ok := entity["componentTypes"].([]interface{}); ok {
				types := make([]map[string]interface{}, 0, len(rawTypes))
				for _, rt := range rawTypes {
					if m, ok := rt.(map[string]interface{}); ok {
						item := map[string]interface{}{}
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
						if fields, ok := m["customFields"].([]interface{}); ok {
							strs := make([]interface{}, 0, len(fields))
							for _, f := range fields {
								strs = append(strs, fmt.Sprintf("%v", f))
							}
							item["custom_fields"] = strs
						} else {
							item["custom_fields"] = []interface{}{}
						}
						types = append(types, item)
					}
				}
				_ = d.Set("component_types", types)
			}

			// Reference types
			if rawTypes, ok := entity["referenceTypes"].([]interface{}); ok {
				types := make([]map[string]interface{}, 0, len(rawTypes))
				for _, rt := range rawTypes {
					if m, ok := rt.(map[string]interface{}); ok {
						item := map[string]interface{}{}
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
						if fields, ok := m["customFields"].([]interface{}); ok {
							strs := make([]interface{}, 0, len(fields))
							for _, f := range fields {
								strs = append(strs, fmt.Sprintf("%v", f))
							}
							item["custom_fields"] = strs
						} else {
							item["custom_fields"] = []interface{}{}
						}
						types = append(types, item)
					}
				}
				_ = d.Set("reference_types", types)
			}

			// Custom fields
			if rawFields, ok := entity["customFields"].([]interface{}); ok {
				fields := make([]map[string]interface{}, 0, len(rawFields))
				for _, rf := range rawFields {
					if m, ok := rf.(map[string]interface{}); ok {
						item := map[string]interface{}{}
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
						if opts, ok := m["options"].([]interface{}); ok {
							strs := make([]interface{}, 0, len(opts))
							for _, o := range opts {
								strs = append(strs, fmt.Sprintf("%v", o))
							}
							item["options"] = strs
						} else {
							item["options"] = []interface{}{}
						}
						fields = append(fields, item)
					}
				}
				_ = d.Set("fields", fields)
			}

			// Tags
			if rawTags, ok := entity["tags"].([]interface{}); ok {
				tags := make([]interface{}, 0, len(rawTags))
				for _, rt := range rawTags {
					if m, ok := rt.(map[string]interface{}); ok {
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
				Description: "The workspace OID.",
			},
			"component_types": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "Component types defined in the workspace's model.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"type_id":       {Type: schema.TypeString, Computed: true, Description: "Internal type identifier (e.g. p78263746293840)."},
						"name":          {Type: schema.TypeString, Computed: true, Description: "Human readable type name."},
						"color":         {Type: schema.TypeString, Computed: true},
						"icon":          {Type: schema.TypeString, Computed: true},
						"image":         {Type: schema.TypeString, Computed: true},
						"shape":         {Type: schema.TypeString, Computed: true},
						"custom_fields": {Type: schema.TypeList, Computed: true, Elem: &schema.Schema{Type: schema.TypeString}, Description: "Custom field keys supported by this type."},
					},
				},
			},
			"reference_types": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "Reference types defined in the workspace's model.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"type":          {Type: schema.TypeInt, Computed: true, Description: "Reference type identifier (integer)."},
						"name":          {Type: schema.TypeString, Computed: true, Description: "Human readable type name."},
						"custom_fields": {Type: schema.TypeList, Computed: true, Elem: &schema.Schema{Type: schema.TypeString}, Description: "Custom field keys supported by this type."},
					},
				},
			},
			"fields": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "Custom fields available in the workspace.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"api_key":       {Type: schema.TypeString, Computed: true, Description: "Field API key for use in custom_fields."},
						"label":         {Type: schema.TypeString, Computed: true, Description: "Human readable field label."},
						"type":          {Type: schema.TypeString, Computed: true, Description: "Field type (e.g. Number, Text, List)."},
						"description":   {Type: schema.TypeString, Computed: true},
						"default_value": {Type: schema.TypeString, Computed: true},
						"calculated":    {Type: schema.TypeBool, Computed: true, Description: "True if field is calculated and read-only."},
						"read_only":     {Type: schema.TypeBool, Computed: true},
						"options":       {Type: schema.TypeList, Computed: true, Elem: &schema.Schema{Type: schema.TypeString}, Description: "Allowed values for list-type fields."},
					},
				},
			},
			"tags": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "Tags available in the workspace.",
				Elem:        &schema.Schema{Type: schema.TypeString},
			},
			"raw": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Full JSON response from the workspace context endpoint.",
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
	return dataSourceConfig(componentEntityConfig())
}

func referenceConfig() entityConfig {
	return dataSourceConfig(referenceEntityConfig())
}

func workspaceConfig() entityConfig {
	return entityConfig{
		resourceName: "workspace",
		collection:   "workspaces",
		path:         "/api/v2/workspaces",
		queryKeys:    []string{"name", "workspace_key", "component_model"},
		tfToAPI:      defaultTFToAPI(),
		schema:       resourceArdoqWorkspace().Schema,
		filterOnly: map[string]*schema.Schema{
			"component_model": {Type: schema.TypeString, Optional: true, ValidateFunc: validateOID,
				Description: "Filter: OID of the model (metamodel) that the workspace uses. The API does not return it, so it is not set from the result."},
		},
	}
}
