# Read the metamodel (component types, reference types, fields) of a workspace.
data "ardoq_workspace_context" "apps" {
  workspace_id = "64a1b2c3d4e5f6a7b8c9d0e1"
}

# Resolve type ids and reference types by name instead of hard-coding them.
locals {
  component_type_ids = { for t in data.ardoq_workspace_context.apps.component_types : t.name => t.type_id }
  reference_types    = { for t in data.ardoq_workspace_context.apps.reference_types : t.name => t.type }
}

resource "ardoq_component" "billing" {
  name           = "Billing Platform"
  root_workspace = data.ardoq_workspace_context.apps.root_workspace
  type_id        = local.component_type_ids["Application"]
}

resource "ardoq_reference" "billing_depends_on_db" {
  source = ardoq_component.billing.id
  target = "64a1b2c3d4e5f6a7b8c9d0f2"
  type   = local.reference_types["Depends On"]
}

# API keys and types of the custom fields, to use in `custom_fields`.
output "fields" {
  value = { for f in data.ardoq_workspace_context.apps.fields : f.api_key => f.type }
}

output "tags" {
  value = data.ardoq_workspace_context.apps.tags
}
