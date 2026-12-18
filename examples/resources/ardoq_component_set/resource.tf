# Many components of one workspace, created/updated/deleted in a single
# transactional Ardoq Batch API request per apply.
resource "ardoq_component_set" "platform" {
  root_workspace = "63358ba552e1f10001b09027"

  components = {
    app = {
      name        = "Billing Platform"
      type_id     = "p7343097242684"
      description = "Managed by Terraform"
    }
    # parent_key points at another key in this set; the hierarchy is created
    # in the same request.
    api = {
      name       = "Billing API"
      type_id    = "p7343097242684"
      parent_key = "app"
      custom_fields = jsonencode({
        external_id = "billing-api"
      })
    }
    db = {
      name       = "Billing DB"
      type_id    = "p7343097242684"
      parent_key = "app"
      custom_fields = jsonencode({
        external_id = "billing-db"
      })
    }
  }

  # Optional create-or-adopt for new keys.
  # unique_by = ["custom_fields.external_id", "root_workspace"]
}

# Opt-in prune: delete components in the workspace that match the scope but are
# not in `components`. The plan lists every deletion in `pending_prune` and as a
# warning; whole-workspace prune is not allowed.
resource "ardoq_component_set" "inventory" {
  root_workspace = "63358ba552e1f10001b09027"

  components = {
    svc_a = {
      name          = "Service A"
      type_id       = "p7343097242684"
      custom_fields = jsonencode({ source = "terraform" })
    }
  }

  prune = {
    enabled            = true
    custom_field       = "source"
    custom_field_value = "terraform"
  }
}
