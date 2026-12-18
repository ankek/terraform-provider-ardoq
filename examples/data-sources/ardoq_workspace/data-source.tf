# Look up a workspace by OID.
data "ardoq_workspace" "by_id" {
  id = "63358ba552e1f10001b09030"
}

# Look up a workspace by name. The lookup fails unless exactly one matches.
data "ardoq_workspace" "applications" {
  name = "Application Portfolio"
}

# Create components in the workspace without hard-coding its OID.
resource "ardoq_component" "billing" {
  name           = "Billing Platform"
  root_workspace = data.ardoq_workspace.applications.id
  type_id        = "p7343097242684"
}
