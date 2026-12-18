package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

const (
	reportsPath     = "/api/v2/reports"
	attachmentsPath = "/api/v2/attachments"
)

// --- shared helpers ---

func columnsSchema() *schema.Schema {
	return &schema.Schema{
		Type:     schema.TypeList,
		Computed: true,
		Description: "Report columns, in display order. Each item has `key` (the immutable API name of the field or " +
			"property) and `label` (the column name shown in the Ardoq UI).",
		Elem: &schema.Resource{Schema: map[string]*schema.Schema{
			"key":   {Type: schema.TypeString, Computed: true, Description: "Immutable column key (API name of the field or property)."},
			"label": {Type: schema.TypeString, Computed: true, Description: "Column name as displayed in the Ardoq UI."},
		}},
	}
}

func flattenColumns(v any) []any {
	raw, _ := v.([]any)
	out := make([]any, 0, len(raw))
	for _, c := range raw {
		m, ok := c.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, map[string]any{
			"key":   stringOrEmpty(m["key"]),
			"label": stringOrEmpty(m["label"]),
		})
	}
	return out
}

func stringOrEmpty(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func intOrZero(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

// selectOne picks exactly one entity from a filtered list.
func selectOne(kind string, items []map[string]any, filters map[string]string) (map[string]any, error) {
	parts := make([]string, 0, len(filters))
	for k, v := range filters {
		parts = append(parts, k+"="+v)
	}
	switch len(items) {
	case 0:
		return nil, fmt.Errorf("no %s matched the filters: %s", kind, strings.Join(parts, ", "))
	case 1:
		return items[0], nil
	}
	return nil, fmt.Errorf("found %d %ss matching filters: %s; add filters or set id to select exactly one", len(items), kind, strings.Join(parts, ", "))
}

func dsError(summary string, err error) diag.Diagnostics {
	return diag.Diagnostics{{Severity: diag.Error, Summary: summary, Detail: withHint(err)}}
}

// --- reports ---

func reportItemSchema() map[string]*schema.Schema {
	return withMetaSchema(map[string]*schema.Schema{
		"id":          {Type: schema.TypeString, Computed: true, Description: "Report OID."},
		"version":     {Type: schema.TypeInt, Computed: true, Description: versionDescription},
		"name":        {Type: schema.TypeString, Computed: true, Description: "Report name."},
		"description": {Type: schema.TypeString, Computed: true, Description: "Report description."},
		"datasource":  {Type: schema.TypeString, Computed: true, Description: "`graphSearch` or `advancedSearch`."},
		"columns":     columnsSchema(),
	})
}

func flattenReport(r map[string]any) map[string]any {
	out := map[string]any{
		"id":          stringOrEmpty(r["_id"]),
		"version":     intOrZero(r["_version"]),
		"name":        stringOrEmpty(r["name"]),
		"description": stringOrEmpty(r["description"]),
		"datasource":  stringOrEmpty(r["datasource"]),
		"columns":     flattenColumns(r["columns"]),
	}
	flattenMeta(r, nil, out)
	return out
}

func setFlat(d *schema.ResourceData, flat map[string]any) error {
	for k, v := range flat {
		if k == "id" {
			d.SetId(v.(string))
			continue
		}
		if err := d.Set(k, v); err != nil {
			return fmt.Errorf("setting %s: %w", k, err)
		}
	}
	return nil
}

func dataSourceArdoqReport() *schema.Resource {
	s := reportItemSchema()
	s["id"] = &schema.Schema{Type: schema.TypeString, Optional: true, Computed: true, ValidateFunc: validateOID, Description: "Report OID. Either `id` or `name` must be set."}
	s["name"] = &schema.Schema{Type: schema.TypeString, Optional: true, Computed: true, Description: "Report name (must match exactly one report)."}
	return &schema.Resource{
		Description: "Reads the definition of an Ardoq report (name, data source and columns), by OID or by name. " +
			"The lookup fails unless it matches exactly one report. To run the report, pass its `id` to `ardoq_report_result`.",
		Schema: s,
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
			c := m.(*client.Client)
			var report map[string]any
			var err error
			if id, ok := d.GetOk("id"); ok {
				report, err = c.GetEntity(ctx, reportsPath, id.(string))
			} else if name, ok := d.GetOk("name"); ok {
				filters := map[string]string{"name": name.(string)}
				var items []map[string]any
				items, err = c.ListEntities(ctx, reportsPath, filters)
				if err == nil {
					report, err = selectOne("report", items, filters)
				}
			} else {
				err = fmt.Errorf("either id or name must be set")
			}
			if err != nil {
				return dsError("Error reading ardoq_report", err)
			}
			if err := setFlat(d, flattenReport(report)); err != nil {
				return diag.FromErr(err)
			}
			return nil
		},
	}
}

func dataSourceArdoqReports() *schema.Resource {
	return &schema.Resource{
		Description: "Lists Ardoq report definitions, optionally filtered by name. To run a report, use `ardoq_report_result`.",
		Schema: map[string]*schema.Schema{
			"name": {Type: schema.TypeString, Optional: true, Description: "Filter: report name."},
			"reports": {
				Type:     schema.TypeList,
				Computed: true,
				Description: "The matching reports. Each item has the same read-only attributes as the " +
					"[`ardoq_report`](report.md) data source.",
				Elem: &schema.Resource{Schema: reportItemSchema()},
			},
		},
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
			c := m.(*client.Client)
			filters := map[string]string{}
			if v, ok := d.GetOk("name"); ok {
				filters["name"] = v.(string)
			}
			items, err := c.ListEntities(ctx, reportsPath, filters)
			if err != nil {
				return dsError("Error listing ardoq_reports", err)
			}
			out := make([]any, 0, len(items))
			for _, it := range items {
				out = append(out, flattenReport(it))
			}
			if err := d.Set("reports", out); err != nil {
				return diag.FromErr(err)
			}
			d.SetId(fmt.Sprintf("%s-%d", stableDataSourceID(filters), len(out)))
			return nil
		},
	}
}

func dataSourceArdoqReportResult() *schema.Resource {
	return &schema.Resource{
		Description: "Runs an Ardoq report and returns its result. The report is run on every plan/refresh. " +
			"Reports read Ardoq's search index, which can lag recent writes by several seconds, so components created in the same apply may not appear yet.",
		Schema: map[string]*schema.Schema{
			"report_id": {Type: schema.TypeString, Required: true, ValidateFunc: validateOID, Description: "OID of the report to run."},
			"format": {
				Type: schema.TypeString, Optional: true, Default: "objects",
				ValidateFunc: validation.StringInSlice([]string{"objects", "tabular"}, false),
				Description:  "`objects`: each row is a JSON object keyed by column. `tabular`: each row is a JSON array of values in column order.",
			},
			"key_format": {
				Type: schema.TypeString, Optional: true, Default: "key",
				ValidateFunc: validation.StringInSlice([]string{"key", "label"}, false),
				Description:  "Object keys for `format = \"objects\"`: `key` (immutable column keys) or `label` (UI column names).",
			},
			"name":      {Type: schema.TypeString, Computed: true, Description: "Report name."},
			"columns":   columnsSchema(),
			"row_count": {Type: schema.TypeInt, Computed: true, Description: "Number of rows in the result."},
			"rows_json": {Type: schema.TypeString, Computed: true, Description: "All rows as a JSON array; decode with `jsondecode()`."},
		},
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
			c := m.(*client.Client)
			id := d.Get("report_id").(string)
			format := d.Get("format").(string)
			path := fmt.Sprintf("%s/%s/run/%s", reportsPath, id, format)
			query := map[string]string{}
			if format == "objects" {
				query["keyFormat"] = d.Get("key_format").(string)
			}
			rows, meta, err := c.ListRaw(ctx, path, query)
			if err != nil {
				return dsError("Error running Ardoq report "+id, err)
			}
			var metaObj map[string]any
			if len(meta) > 0 {
				_ = json.Unmarshal(meta, &metaObj)
			}
			rowsJSON, err := json.Marshal(rows)
			if err != nil {
				return diag.FromErr(err)
			}
			d.SetId(id)
			if err := setFlat(d, map[string]any{
				"name":      stringOrEmpty(metaObj["name"]),
				"columns":   flattenColumns(metaObj["columns"]),
				"row_count": len(rows),
				"rows_json": string(rowsJSON),
			}); err != nil {
				return diag.FromErr(err)
			}
			return nil
		},
	}
}

// --- attachments ---

func attachmentItemSchema() map[string]*schema.Schema {
	return withMetaSchema(map[string]*schema.Schema{
		"id":            {Type: schema.TypeString, Computed: true, Description: "Attachment OID."},
		"version":       {Type: schema.TypeInt, Computed: true, Description: versionDescription},
		"filename":      {Type: schema.TypeString, Computed: true, Description: "Attachment filename."},
		"folder":        {Type: schema.TypeString, Computed: true, Description: "Id of the folder that holds the attachment."},
		"resource_type": {Type: schema.TypeString, Computed: true, Description: "`org` for global attachments, `workspace` for workspace attachments."},
		"resource_id":   {Type: schema.TypeString, Computed: true, Description: "Organization or workspace id, depending on `resource_type`."},
	})
}

func flattenAttachment(a map[string]any) map[string]any {
	res, _ := a["resource"].(map[string]any)
	out := map[string]any{
		"id":            stringOrEmpty(a["_id"]),
		"version":       intOrZero(a["_version"]),
		"filename":      stringOrEmpty(a["filename"]),
		"folder":        stringOrEmpty(a["folder"]),
		"resource_type": stringOrEmpty(res["resource-type"]),
		"resource_id":   stringOrEmpty(res["resource-id"]),
	}
	flattenMeta(a, nil, out)
	return out
}

func attachmentFilters(d *schema.ResourceData) map[string]string {
	filters := map[string]string{}
	if v, ok := d.GetOk("filename"); ok {
		filters["filename"] = v.(string)
	}
	if v, ok := d.GetOk("folder"); ok {
		filters["folder"] = v.(string)
	}
	return filters
}

func dataSourceArdoqAttachment() *schema.Resource {
	s := attachmentItemSchema()
	s["id"] = &schema.Schema{Type: schema.TypeString, Optional: true, Computed: true, ValidateFunc: validateOID, Description: "Attachment OID. Either `id` or `filename` must be set."}
	s["filename"] = &schema.Schema{Type: schema.TypeString, Optional: true, Computed: true, Description: "Attachment filename."}
	s["folder"] = &schema.Schema{Type: schema.TypeString, Optional: true, Computed: true, Description: "Folder id to narrow a filename lookup."}
	return &schema.Resource{
		Description: "Reads the metadata of one Ardoq attachment (file), by OID or by filename. The file content is not " +
			"downloaded. The lookup fails unless it matches exactly one attachment.",
		Schema: s,
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
			c := m.(*client.Client)
			var att map[string]any
			var err error
			if id, ok := d.GetOk("id"); ok {
				att, err = c.GetEntity(ctx, attachmentsPath, id.(string))
			} else if filters := attachmentFilters(d); filters["filename"] != "" {
				var items []map[string]any
				items, err = c.ListEntities(ctx, attachmentsPath, filters)
				if err == nil {
					att, err = selectOne("attachment", items, filters)
				}
			} else {
				err = fmt.Errorf("either id or filename must be set")
			}
			if err != nil {
				return dsError("Error reading ardoq_attachment", err)
			}
			if err := setFlat(d, flattenAttachment(att)); err != nil {
				return diag.FromErr(err)
			}
			return nil
		},
	}
}

func dataSourceArdoqAttachments() *schema.Resource {
	return &schema.Resource{
		Description: "Lists the metadata of Ardoq attachments (files), optionally filtered by filename or folder. " +
			"File contents are not downloaded.",
		Schema: map[string]*schema.Schema{
			"filename": {Type: schema.TypeString, Optional: true, Description: "Filter: filename."},
			"folder":   {Type: schema.TypeString, Optional: true, Description: "Filter: folder id."},
			"attachments": {
				Type:     schema.TypeList,
				Computed: true,
				Description: "The matching attachments. Each item has the same read-only attributes as the " +
					"[`ardoq_attachment`](attachment.md) data source.",
				Elem: &schema.Resource{Schema: attachmentItemSchema()},
			},
		},
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
			c := m.(*client.Client)
			filters := attachmentFilters(d)
			items, err := c.ListEntities(ctx, attachmentsPath, filters)
			if err != nil {
				return dsError("Error listing ardoq_attachments", err)
			}
			out := make([]any, 0, len(items))
			for _, it := range items {
				out = append(out, flattenAttachment(it))
			}
			if err := d.Set("attachments", out); err != nil {
				return diag.FromErr(err)
			}
			d.SetId(fmt.Sprintf("%s-%d", stableDataSourceID(filters), len(out)))
			return nil
		},
	}
}
