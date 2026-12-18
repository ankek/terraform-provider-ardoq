variable "ardoq_api_token" {
  type      = string
  sensitive = true
}

variable "ardoq_api_host" {
  type    = string
  default = "https://app.ardoq.com"
}

variable "ardoq_org_label" {
  type    = string
  default = null
}
