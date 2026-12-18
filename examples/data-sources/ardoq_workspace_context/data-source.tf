# Read the metamodel (component types, reference types, fields) for a workspace.
data "ardoq_workspace_context" "example" {
  workspace_id = "64a1b2c3d4e5f6a7b8c9d0e1"
}

# Use component type IDs when creating components
output "component_types" {
  value = data.ardoq_workspace_context.example.component_types
}

# Use reference type IDs when creating references
output "reference_types" {
  value = data.ardoq_workspace_context.example.reference_types
}

# View available custom fields
output "fields" {
  value = data.ardoq_workspace_context.example.fields
}

# View tags
output "tags" {
  value = data.ardoq_workspace_context.example.tags
}
