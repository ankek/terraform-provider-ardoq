resource "ardoq_reference" "example" {
  source = "63358ba552e1f10001b09027"
  target = "63358ba552e1f10001b09028" # can be changed in place
  type   = 2

  display_text = "Depends on"
  description  = "Terraform-managed reference"

  # Optional create-or-adopt on source + target + type.
  unique_by = ["source", "target", "type"]
}
