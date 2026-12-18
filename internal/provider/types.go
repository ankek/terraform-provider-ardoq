package provider

import "github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

type entityConfig struct {
	resourceName string
	collection   string
	path         string
	queryKeys    []string
	tfToAPI      map[string]string
	schema       map[string]*schema.Schema

	// clearValue maps a Terraform attribute to the value sent to the API when
	// the attribute is removed from configuration (JSON null for nullable API
	// fields, "" for non-nullable strings). Attributes not listed here cannot
	// be cleared and keep their previous value.
	clearValue map[string]interface{}

	// localOnly attributes only exist in Terraform and are never sent to, or
	// read from, the API.
	localOnly map[string]bool

	// filterOnly are data source filters (API query parameters) that the API
	// does not return on the entity. They are listed in queryKeys too, but
	// are never written from the API response.
	filterOnly map[string]*schema.Schema
}

const (
	attrCustomFields    = "custom_fields"
	attrCustomFieldsAll = "custom_fields_all"
	attrUniqueBy        = "unique_by"
	attrDeleteOnDestroy = "delete_on_destroy"
)

func defaultTFToAPI() map[string]string {
	return map[string]string{
		"id":               "_id",
		"version":          "_version",
		"root_workspace":   "rootWorkspace",
		"target_workspace": "targetWorkspace",
		"type_id":          "typeId",
		"display_text":     "displayText",
		"custom_fields":    "customFields",
		"component_key":    "componentKey",
		"workspace_key":    "workspaceKey",
		"start_view":       "startView",
	}
}

func defaultLocalOnly() map[string]bool {
	return map[string]bool{
		attrUniqueBy:        true,
		attrDeleteOnDestroy: true,
		attrCustomFieldsAll: true,
	}
}
