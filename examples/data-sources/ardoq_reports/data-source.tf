# Every report the API token can read.
data "ardoq_reports" "all" {}

# Reports with a given name.
data "ardoq_reports" "applications" {
  name = "All applications"
}

output "report_ids" {
  value = { for r in data.ardoq_reports.all.reports : r.name => r.id... }
}
