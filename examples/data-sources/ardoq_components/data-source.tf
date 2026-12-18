# Every component of a workspace.
data "ardoq_components" "workspace" {
  root_workspace = "63358ba552e1f10001b09027"
}

# Only the components of one type. Filters are combined with AND.
data "ardoq_components" "applications" {
  root_workspace = "63358ba552e1f10001b09027"
  type_id        = "p7343097242684"
}

# The direct children of a component.
data "ardoq_components" "children" {
  parent = "63358ba552e1f10001b09027"
}

output "application_names" {
  value = data.ardoq_components.applications.components[*].name
}

# Name => OID, to refer to existing components by name elsewhere.
# The "..." groups duplicates, so each value is a list of OIDs.
locals {
  application_ids = {
    for c in data.ardoq_components.applications.components : c.name => c.id...
  }
}
