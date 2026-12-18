data "ardoq_workspaces" "all" {
  name = "My Workspace"
}

# All workspaces that use a given model (metamodel).
data "ardoq_workspaces" "by_model" {
  component_model = "4b131856bb51f7fa1aace0db"
}
