# Every workspace the API token can read.
data "ardoq_workspaces" "all" {}

# Workspaces with a given name.
data "ardoq_workspaces" "by_name" {
  name = "My Workspace"
}

# All workspaces that use a given model (metamodel).
data "ardoq_workspaces" "by_model" {
  component_model = "4b131856bb51f7fa1aace0db"
}

# Name => OID of every workspace.
output "workspace_ids" {
  value = { for w in data.ardoq_workspaces.all.workspaces : w.name => w.id... }
}
