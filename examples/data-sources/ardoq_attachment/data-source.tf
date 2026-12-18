# Look up an attachment by filename. Add `folder` when the same filename
# exists in several folders; the lookup must match exactly one attachment.
data "ardoq_attachment" "logo" {
  filename = "logo.png"
}

# Or by OID.
data "ardoq_attachment" "by_id" {
  id = "65f0a1b2c3d4e5f6a7b8c9d1"
}

output "logo_scope" {
  value = "${data.ardoq_attachment.logo.resource_type}/${data.ardoq_attachment.logo.resource_id}"
}
