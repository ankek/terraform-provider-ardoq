data "ardoq_report" "apps" {
  name = "All applications"
}

data "ardoq_report_result" "apps" {
  report_id  = data.ardoq_report.apps.id
  format     = "objects" # or "tabular"
  key_format = "key"     # or "label"
}

output "application_rows" {
  value = jsondecode(data.ardoq_report_result.apps.rows_json)
}
