# Look up a report definition by name (must match exactly one report).
data "ardoq_report" "apps" {
  name = "All applications"
}

# Or by OID.
data "ardoq_report" "by_id" {
  id = "65f0a1b2c3d4e5f6a7b8c9d0"
}

# Column keys and labels of the report.
output "columns" {
  value = { for c in data.ardoq_report.apps.columns : c.key => c.label }
}
