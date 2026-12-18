The required actions are split into two lists:
- Once, before the first release:
  - Create a GitHub token with write access to the repo's contents, or run gh auth login instead.
  - Set up a GPG signing key if you plan to publish to the Terraform Registry; it rejects releases without a signature.
  - Rename the repo to terraform-provider-ardoq before publishing there. Otherwise the provider registers as ardoq-dev.
  - Run release.sh from Git Bash, not from bash in PowerShell.
- Before every release:
  - Commit everything and push it.
  - Pick a new vX.Y.Z tag.
  - Set GITHUB_TOKEN, plus GPG_FINGERPRINT if you're signing.

The file also covers:
- Prerequisites: a table of the tools each script needs.
- Usage: both scripts, all their options, and the rule that the version must start with v.
- What the scripts do: the steps from validating the version through to publishing.
- Output: the dist/ folder layout, and which files get uploaded to the release.
- If a release fails: what to do before and after the tag is pushed, including the rollback commands.
- Common errors: a table of error messages and their fixes.



Here's how to test locally on Windows:

# Step 1: Build and install the provider
```
cd c:\gh\terraform-provider-ardoq
go build -o terraform-provider-ardoq.exe
```
Then copy it to the local plugin directory:
```
$version = "0.1.0"
$pluginDir = "$env:APPDATA\terraform.d\plugins\ardoq.com\terraform\ardoq\$version\windows_amd64"
New-Item -ItemType Directory -Force -Path $pluginDir
Copy-Item terraform-provider-ardoq.exe "$pluginDir\terraform-provider-ardoq_v$version.exe"
```
# Step 2: Create a test configuration
Create a folder (e.g. [c:\gh\terraform-provider-ardoq\test-local](http://_vscodecontentref_/0)) with these files:

main.tf:
```
terraform {
  required_providers {
    ardoq = {
      source  = "ardoq.com/terraform/ardoq"
      version = "0.1.0"
    }
  }
}

provider "ardoq" {
  # token comes from ARDOQ_API_TOKEN env var
  # base_url comes from ARDOQ_API_HOST env var (defaults to https://app.ardoq.com)
}

# Try a simple read operation first:
data "ardoq_workspaces" "all" {}

output "workspace_count" {
  value = length(data.ardoq_workspaces.all.workspaces)
}
```

# Step 3: Load settings from builder/.env and run
Put `ARDOQ_API_TOKEN`, `ARDOQ_API_HOST` and, if needed, `ARDOQ_ORG_LABEL` in `builder/.env` (copy `builder/.env.example`; the file is git-ignored). Then load it into the current shell:
```
cd c:\gh\terraform-provider-ardoq
. .\builder\env.ps1; Import-DotEnv          # PowerShell
# source builder/env.sh && load_env        # Git Bash

cd test-local
terraform init
terraform plan
```
# Step 4: Test a resource (once data sources work)
Add to main.tf:
```
# Requires a valid workspace ID and type ID from your instance
data "ardoq_workspaces" "all" {}

resource "ardoq_component" "test" {
  name           = "Terraform Test Component"
  root_workspace = "<paste a workspace OID here>"
  type_id        = "<paste a type ID here>"
  description    = "Created by local Terraform test"
}
```

Then terraform apply and terraform destroy to verify full lifecycle.

# Quick troubleshooting
Issue	Fix
"could not find provider"	Check the plugin path matches exactly ardoq.com/terraform/ardoq/0.1.0/windows_amd64/
401 error	Verify your token is valid and not expired
403 error	Check if your Ardoq instance requires org_label — set ARDOQ_ORG_LABEL in builder/.env
404/405 on workspace create	Write endpoints may not be available — use data sources only for workspace/model/field
Want me to create the test-local directory with the config files for you?
