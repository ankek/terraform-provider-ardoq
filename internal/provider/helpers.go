package provider

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

// apiHint returns one short sentence telling the user how to fix an API
// error, or "" when the error already explains itself.
func apiHint(err error) string {
	var unknown *client.OutcomeUnknownError
	var conn *client.ConnectionError
	if errors.As(err, &unknown) || errors.As(err, &conn) {
		return "" // these carry their own instructions
	}
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return "Could not reach Ardoq. Check your network connection and the provider's base_url, or raise timeout_seconds if requests time out."
		}
		return ""
	}
	switch code := apiErr.StatusCode; {
	case code == 400:
		return "Ardoq rejected the request. Check the attribute values named in the error above."
	case code == 401:
		return "The API token is invalid or expired. Create a new one in Ardoq (Settings > API Tokens) and set ARDOQ_API_TOKEN."
	case code == 403:
		return "The API token is not allowed to do this. Check the token's permissions for this workspace, and set org_label if your organization requires it."
	case code == 404:
		return "Not found. Check that the id exists in Ardoq and that base_url points to the right Ardoq instance."
	case code == 409:
		return "The entity was changed in Ardoq since Terraform last read it. Run `terraform apply -refresh-only` and apply again, or set version_conflict_strategy = \"latest\"."
	case code == 422:
		return "Ardoq could not apply the change. Check that the referenced workspace, parent, source and target exist and that the type ids are allowed by the workspace's model."
	case code == 429:
		return "Ardoq is rate limiting requests. Wait a minute and try again, or run with -parallelism=1."
	case code >= 500:
		return "Ardoq had a server error. Try again in a few minutes."
	}
	return ""
}

// withHint appends apiHint to the error text.
func withHint(err error) string {
	if h := apiHint(err); h != "" {
		return err.Error() + "\n\n" + h
	}
	return err.Error()
}

// resourceErrorDiag creates a detailed diagnostic for resource CRUD errors with remediation hints.
func resourceErrorDiag(operation, resourceName, apiPath, id string, err error) diag.Diagnostics {
	summary := fmt.Sprintf("Error during %s of ardoq_%s", operation, resourceName)
	if id != "" {
		summary += fmt.Sprintf(" (id: %s)", id)
	}

	detail := fmt.Sprintf("API endpoint: %s\n", apiPath)
	if id != "" {
		detail += fmt.Sprintf("Resource ID: %s\n", id)
	}
	detail += fmt.Sprintf("Error: %s\n", err.Error())

	if apiErr, ok := err.(*client.APIError); ok {
		switch apiErr.StatusCode {
		case 400:
			detail += "\nThe request was malformed. Check that all required fields are set and values are valid.\n" +
				"Possible fixes:\n" +
				"  - Verify field values match expected types (OIDs are 24 hex chars, type is an integer, etc.).\n" +
				"  - Check custom_fields JSON is well-formed."
		case 401:
			detail += "\nAuthentication failed.\n" +
				"Possible fixes:\n" +
				"  - Verify your API token is valid and not expired.\n" +
				"  - Regenerate token at Settings > API Tokens in the Ardoq app."
		case 403:
			detail += "\nAccess denied.\n" +
				"Possible fixes:\n" +
				"  - Check your token has permission to " + operation + " this resource type.\n" +
				"  - If your instance requires org_label, ensure it is set correctly."
		case 404:
			if operation == "create" || operation == "update" || operation == "delete" {
				detail += "\nThe API endpoint was not found. This operation may not be supported.\n" +
					"Possible fixes:\n" +
					"  - The " + operation + " endpoint for ardoq_" + resourceName + " may not exist in your Ardoq API version.\n" +
					"  - Consider using this entity as a data source (read-only) instead.\n" +
					"  - Verify base_url does not include '/api/' (should be just the host)."
			}
		case 405:
			detail += "\nThis HTTP method is not allowed on the endpoint.\n" +
				"Possible fixes:\n" +
				"  - The " + operation + " operation is not supported for ardoq_" + resourceName + " in your Ardoq environment.\n" +
				"  - Use the data source (read-only) version instead: data \"ardoq_" + resourceName + "\"."
		case 409:
			detail += "\nVersion conflict: the resource was modified externally since last read.\n" +
				"Possible fixes:\n" +
				"  - Run 'terraform refresh' to sync state, then 'terraform apply' again.\n" +
				"  - If this persists, another process may be modifying the same resource."
		case 422:
			detail += "\nThe request was semantically invalid.\n" +
				"Possible fixes:\n" +
				"  - Check that referenced OIDs (workspace, parent, source, target) exist.\n" +
				"  - Verify the type_id is valid for the target workspace's model."
		case 429:
			detail += "\nRate limited by Ardoq API.\n" +
				"Possible fixes:\n" +
				"  - Wait a moment and retry.\n" +
				"  - Reduce parallelism: terraform apply -parallelism=1"
		default:
			if apiErr.StatusCode >= 500 {
				detail += "\nArdoq server error.\n" +
					"Possible fixes:\n" +
					"  - This is likely a transient issue. Retry in a few minutes.\n" +
					"  - If persistent, contact Ardoq support."
			}
		}
	} else {
		detail += "\nPossible fixes:\n" +
			"  - Check network connectivity to Ardoq.\n" +
			"  - Verify base_url is correct.\n" +
			"  - If behind a proxy, ensure HTTPS traffic is allowed."
	}

	return diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  summary,
		Detail:   detail,
	}}
}

func suppressEquivalentJSON(k, old, new string, d *schema.ResourceData) bool {
	var o, n interface{}
	if err := json.Unmarshal([]byte(old), &o); err != nil {
		return false
	}
	if err := json.Unmarshal([]byte(new), &n); err != nil {
		return false
	}
	ob, _ := json.Marshal(o)
	nb, _ := json.Marshal(n)
	return string(ob) == string(nb)
}

func inverseMap(m map[string]string) map[string]string {
	inv := make(map[string]string, len(m))
	for k, v := range m {
		inv[v] = k
	}
	return inv
}

func terraformToAPIKey(cfg entityConfig, key string) string {
	if mapped, ok := cfg.tfToAPI[key]; ok {
		return mapped
	}
	parts := strings.Split(key, "_")
	if len(parts) == 1 {
		return key
	}
	out := parts[0]
	for _, p := range parts[1:] {
		if p == "" {
			continue
		}
		out += strings.ToUpper(p[:1]) + p[1:]
	}
	return out
}

func apiToTerraformKey(cfg entityConfig, key string) string {
	inv := inverseMap(cfg.tfToAPI)
	if mapped, ok := inv[key]; ok {
		return mapped
	}
	if strings.HasPrefix(key, "_") {
		key = strings.TrimPrefix(key, "_")
	}
	var b strings.Builder
	for i, r := range key {
		if i > 0 && r >= 'A' && r <= 'Z' {
			b.WriteRune('_')
		}
		b.WriteRune(r)
	}
	return strings.ToLower(b.String())
}

// mapToPayload builds the API request body from Terraform data. With
// onlyChanged it contains only changed attributes (PATCH semantics), and
// attributes removed from configuration are sent as their clear value.
func mapToPayload(cfg entityConfig, d *schema.ResourceData, onlyChanged bool) (map[string]interface{}, error) {
	payload := map[string]interface{}{}
	for k, sch := range cfg.schema {
		if k == "id" || k == "version" || cfg.localOnly[k] {
			continue
		}
		if sch.Computed && !sch.Optional {
			continue
		}
		if onlyChanged && !d.HasChange(k) {
			continue
		}
		apiKey := terraformToAPIKey(cfg, k)
		if k == attrCustomFields {
			m, err := customFieldsPayload(d, onlyChanged)
			if err != nil {
				return nil, err
			}
			if len(m) > 0 {
				payload[apiKey] = m
			}
			continue
		}
		if v, ok := d.GetOk(k); ok {
			payload[apiKey] = v
			continue
		}
		if onlyChanged {
			if cv, ok := cfg.clearValue[k]; ok {
				payload[apiKey] = cv
			}
		}
	}
	return payload, nil
}

// customFieldsPayload returns the custom fields to send. On update, keys that
// were removed from configuration are sent as null so Ardoq clears them.
func customFieldsPayload(d *schema.ResourceData, onlyChanged bool) (map[string]interface{}, error) {
	oldRaw, newRaw := d.GetChange(attrCustomFields)
	newMap, err := parseJSONObject(newRaw.(string))
	if err != nil {
		return nil, fmt.Errorf("custom_fields contains invalid JSON: %s", err)
	}
	if onlyChanged {
		oldMap, _ := parseJSONObject(oldRaw.(string))
		for k := range oldMap {
			if _, ok := newMap[k]; !ok {
				newMap[k] = nil
			}
		}
	}
	return newMap, nil
}

func parseJSONObject(s string) (map[string]interface{}, error) {
	m := map[string]interface{}{}
	if strings.TrimSpace(s) == "" {
		return m, nil
	}
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]interface{}{}
	}
	return m, nil
}

// configuredCustomFieldKeys returns the custom field keys Terraform manages:
// the keys present in configuration (during apply) or prior state (during
// refresh).
func configuredCustomFieldKeys(d *schema.ResourceData) map[string]bool {
	keys := map[string]bool{}
	m, err := parseJSONObject(d.Get(attrCustomFields).(string))
	if err != nil {
		return keys
	}
	for k := range m {
		keys[k] = true
	}
	return keys
}

// flattenEntity converts an API entity into Terraform attribute values for
// the attributes present in sch. custom_fields is JSON encoded; when keep is
// non-nil only those keys are kept in custom_fields, while custom_fields_all
// always holds every field returned by the API.
func flattenEntity(cfg entityConfig, entity map[string]interface{}, sch map[string]*schema.Schema, keep map[string]bool) map[string]interface{} {
	out := map[string]interface{}{}
	if _, ok := entity["_meta"]; ok {
		flattenMeta(entity, sch, out)
	}
	for apiKey, val := range entity {
		if apiKey == "_meta" {
			continue
		}
		tfKey := apiToTerraformKey(cfg, apiKey)
		s, ok := sch[tfKey]
		if !ok || cfg.localOnly[tfKey] {
			continue
		}
		if tfKey == attrCustomFields {
			all, _ := val.(map[string]interface{})
			if all == nil {
				all = map[string]interface{}{}
			}
			if _, has := sch[attrCustomFieldsAll]; has {
				out[attrCustomFieldsAll] = rawJSON(all)
			}
			managed := all
			if keep != nil {
				managed = map[string]interface{}{}
				for k := range keep {
					if v, ok := all[k]; ok {
						managed[k] = v
					}
				}
			}
			out[attrCustomFields] = rawJSON(managed)
			continue
		}
		out[tfKey] = coerceValue(s.Type, val)
	}
	return out
}

func coerceValue(t schema.ValueType, val interface{}) interface{} {
	if t == schema.TypeInt {
		switch n := val.(type) {
		case float64:
			return int(n)
		case json.Number:
			if i, err := n.Int64(); err == nil {
				return int(i)
			}
		}
	}
	return normalizeValue(val)
}

// setStateFromEntity writes an API entity into Terraform state. Attributes
// missing from the response are reset, so values cleared in Ardoq do not
// linger in state. managed=true restricts custom_fields to the keys managed
// by Terraform (resources); data sources pass false to expose every field.
func setStateFromEntity(cfg entityConfig, d *schema.ResourceData, entity map[string]interface{}, managed bool) error {
	if id, ok := entity[terraformToAPIKey(cfg, "id")]; ok {
		d.SetId(fmt.Sprintf("%v", id))
	}
	var keep map[string]bool
	if managed {
		keep = configuredCustomFieldKeys(d)
	}
	flat := flattenEntity(cfg, entity, cfg.schema, keep)
	for k := range cfg.schema {
		if k == "id" || (cfg.localOnly[k] && k != attrCustomFieldsAll) {
			continue
		}
		v, ok := flat[k]
		if !ok {
			if k == attrCustomFields || k == attrCustomFieldsAll {
				v = "{}"
			} else {
				v = nil
			}
		}
		if err := d.Set(k, v); err != nil {
			return fmt.Errorf("setting %s: %w", k, err)
		}
	}
	return nil
}

func normalizeValue(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, vv := range t {
			out[k] = normalizeValue(vv)
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(t))
		for _, vv := range t {
			out = append(out, normalizeValue(vv))
		}
		return out
	default:
		return v
	}
}

func handleReadError(err error, d *schema.ResourceData, id string) diag.Diagnostics {
	if apiErr, ok := err.(*client.APIError); ok && apiErr.StatusCode == 404 {
		d.SetId("")
		return nil
	}

	summary := fmt.Sprintf("Error reading resource (id: %s)", id)
	detail := fmt.Sprintf("Error: %s", withHint(err))

	return diag.Diagnostics{{Severity: diag.Error, Summary: summary, Detail: detail}}
}

func dsSchemaFromResourceSchema(rs map[string]*schema.Schema) map[string]*schema.Schema {
	ds := make(map[string]*schema.Schema, len(rs))
	for k, v := range rs {
		dv := &schema.Schema{
			Computed:    true,
			ForceNew:    false,
			Required:    false,
			Optional:    false,
			Sensitive:   v.Sensitive,
			Description: v.Description,
			Type:        v.Type,
			Elem:        v.Elem,
		}
		if elem, ok := v.Elem.(*schema.Resource); ok {
			dv.Elem = &schema.Resource{Schema: dsSchemaFromResourceSchema(elem.Schema)}
		}
		ds[k] = dv
	}
	return ds
}

func stableDataSourceID(filters map[string]string) string {
	keys := make([]string, 0, len(filters))
	for k := range filters {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+filters[k])
	}
	sum := sha1.Sum([]byte(strings.Join(parts, "&")))
	return hex.EncodeToString(sum[:])
}

func entityToFlatMap(entity map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(entity))
	for k, v := range entity {
		out[k] = normalizeValue(v)
	}
	return out
}

// parseVersion converts the version from state into the ifVersionMatch
// value. It returns "" when no usable version is known.
func parseVersion(v interface{}) string {
	switch t := v.(type) {
	case int:
		if t > 0 {
			return strconv.Itoa(t)
		}
	case int64:
		if t > 0 {
			return strconv.FormatInt(t, 10)
		}
	case float64:
		if t > 0 {
			return strconv.FormatInt(int64(t), 10)
		}
	}
	return ""
}

func rawJSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func readByIDOrFilters(ctx context.Context, c *client.Client, cfg entityConfig, d *schema.ResourceData) (map[string]interface{}, error) {
	if v, ok := d.GetOk("id"); ok && strings.TrimSpace(v.(string)) != "" {
		return c.GetEntity(ctx, cfg.path, v.(string))
	}

	filters := map[string]string{}
	for _, key := range cfg.queryKeys {
		if v, ok := d.GetOk(key); ok {
			filters[terraformToAPIKey(cfg, key)] = fmt.Sprintf("%v", v)
		}
	}

	items, err := c.ListEntities(ctx, cfg.path, filters)
	if err != nil {
		return nil, err
	}

	if len(filters) == 0 {
		if len(items) == 0 {
			return nil, fmt.Errorf("no %s found; set 'id' or provide query filters (%s) to match a specific %s",
				cfg.resourceName, strings.Join(cfg.queryKeys, ", "), cfg.resourceName)
		}
		if len(items) > 1 {
			return nil, fmt.Errorf("found %d %ss but expected exactly 1; add query filters (%s) to narrow the result",
				len(items), cfg.resourceName, strings.Join(cfg.queryKeys, ", "))
		}
	} else {
		filterParts := make([]string, 0, len(filters))
		for k, v := range filters {
			filterParts = append(filterParts, k+"="+v)
		}
		if len(items) == 0 {
			return nil, fmt.Errorf("no %s matched the filters: %s\nVerify the filter values exist in your Ardoq instance",
				cfg.resourceName, strings.Join(filterParts, ", "))
		}
		if len(items) > 1 {
			return nil, fmt.Errorf("found %d %ss matching filters: %s\nAdd more filters to narrow to exactly 1 result",
				len(items), cfg.resourceName, strings.Join(filterParts, ", "))
		}
	}
	return items[0], nil
}
