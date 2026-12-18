# The organization and user that the API token belongs to.
data "ardoq_me" "this" {}

output "ardoq_org" {
  value = data.ardoq_me.this.org_label
}

# Guard against applying to the wrong organization.
check "right_organization" {
  assert {
    condition     = data.ardoq_me.this.org_label == "mycompany"
    error_message = "The API token belongs to ${data.ardoq_me.this.org_label}, not mycompany."
  }
}
