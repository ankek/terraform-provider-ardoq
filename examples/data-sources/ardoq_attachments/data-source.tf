# Metadata of every attachment the API token can read.
data "ardoq_attachments" "all" {}

# Attachments in one folder.
data "ardoq_attachments" "diagrams" {
  folder = "65f0a1b2c3d4e5f6a7b8c9d2"
}

output "attachment_files" {
  value = data.ardoq_attachments.all.attachments[*].filename
}
