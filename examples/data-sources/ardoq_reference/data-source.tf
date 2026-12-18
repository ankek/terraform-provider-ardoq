# Look up a reference by OID.
data "ardoq_reference" "by_id" {
  id = "63358ba552e1f10001b09029"
}

# Look up the reference of a given type between two components.
# The lookup fails unless exactly one reference matches.
data "ardoq_reference" "api_to_db" {
  source = "63358ba552e1f10001b09027"
  target = "63358ba552e1f10001b09028"
  type   = 2
}

output "api_to_db_label" {
  value = data.ardoq_reference.api_to_db.display_text
}
