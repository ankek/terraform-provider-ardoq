data "ardoq_report" "apps" {
  name = "All applications"
}

# Rows as JSON objects keyed by column key:
# [{"name": "Billing API", "type": "Application", ...}, ...]
data "ardoq_report_result" "apps" {
  report_id  = data.ardoq_report.apps.id
  format     = "objects" # or "tabular"
  key_format = "key"     # or "label"
}

locals {
  applications = jsondecode(data.ardoq_report_result.apps.rows_json)
}

output "application_count" {
  value = data.ardoq_report_result.apps.row_count
}

output "application_names" {
  value = [for row in local.applications : row["name"]]
}

# Rows as arrays in column order: [["Billing API", "Application", ...], ...]
data "ardoq_report_result" "apps_tabular" {
  report_id = data.ardoq_report.apps.id
  format    = "tabular"
}
