# The organization and user that the API token belongs to.
data "ardoq_me" "this" {}

output "ardoq_org" {
  value = data.ardoq_me.this.org_label
}
