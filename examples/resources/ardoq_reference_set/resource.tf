# Many references in a single transactional Ardoq Batch API request per apply.
# Source and target can change in place; changing `type` re-creates the reference.
resource "ardoq_reference_set" "platform" {
  references = {
    api_uses_db = {
      source       = ardoq_component_set.platform.ids["api"]
      target       = ardoq_component_set.platform.ids["db"]
      type         = 4
      display_text = "reads/writes"
    }
  }
}
