resource "ardoq_component" "example" {
  name           = "Example Component"
  root_workspace = "63358ba552e1f10001b09027"
  type_id        = "p7343097242684"
  description    = "Managed by Terraform"

  # JSON object; only these keys are managed by Terraform.
  custom_fields = jsonencode({
    environment = "prod"
  })
}

# Create-or-adopt: if a component with this external id already exists in the
# workspace it is adopted (and updated) instead of creating a duplicate.
resource "ardoq_component" "adopted" {
  name           = "Billing API"
  root_workspace = "63358ba552e1f10001b09027"
  type_id        = "p7343097242684"

  custom_fields = jsonencode({
    external_id = "billing-api"
  })

  unique_by = ["custom_fields.external_id", "root_workspace"]

  # Keep the component in Ardoq when it is removed from Terraform.
  delete_on_destroy = false
}
