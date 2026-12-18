# Every outgoing reference of a component.
data "ardoq_references" "outgoing" {
  source = "63358ba552e1f10001b09027"
}

# Every incoming reference of one type. Filters are combined with AND.
data "ardoq_references" "incoming_depends_on" {
  target = "63358ba552e1f10001b09027"
  type   = 2
}

# References that cross from one workspace into another.
data "ardoq_references" "cross_workspace" {
  root_workspace   = "63358ba552e1f10001b09030"
  target_workspace = "63358ba552e1f10001b09040"
}

output "dependency_targets" {
  value = data.ardoq_references.outgoing.references[*].target
}
