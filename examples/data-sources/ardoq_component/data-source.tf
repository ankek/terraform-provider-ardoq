# Look up a component by OID.
data "ardoq_component" "by_id" {
  id = "63358ba552e1f10001b09027"
}

# Look up a component by name within a workspace. The lookup fails unless
# exactly one component matches: add `type_id` or `parent` when names repeat.
data "ardoq_component" "billing" {
  name           = "Billing Platform"
  root_workspace = "63358ba552e1f10001b09027"
  type_id        = "p7343097242684"
}

# Point a Terraform-managed reference at a component that Terraform does not manage.
resource "ardoq_reference" "checkout_uses_billing" {
  source = "63358ba552e1f10001b09031"
  target = data.ardoq_component.billing.id
  type   = 2
}

# Read a custom field (null when the component has no value for it).
output "billing_owner" {
  value = lookup(jsondecode(data.ardoq_component.billing.custom_fields), "owner", null)
}
