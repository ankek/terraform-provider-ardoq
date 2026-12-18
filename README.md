<div align="center">

# Terraform Provider for Ardoq

Manage your [Ardoq](https://www.ardoq.com/) architecture as code: components, references and whole hierarchies, through the [Ardoq Public API v2](https://developer.ardoq.com).

[![Terraform](https://img.shields.io/badge/Terraform-%E2%89%A5%201.0-7B42BC?logo=terraform&logoColor=white)](https://developer.hashicorp.com/terraform)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![Plugin protocol](https://img.shields.io/badge/plugin%20protocol-v6-555)](terraform-registry-manifest.json)

[Quick start](#quick-start) ·
[What you can manage](#what-you-can-manage) ·
[Key features](#key-features) ·
[Limitations](#limitations) ·
[Development](#development) ·
[Full docs](docs/)

</div>

---

## Highlights

- **Full CRUD** for Ardoq components and references, with import.
- **Bulk sets** that write hundreds or thousands of components in one transactional request. Either every change applies or none does.
- **Create-or-adopt** (`unique_by`) takes over entities that already exist instead of creating duplicates, and the plan tells you which ones it will adopt.
- **Safe pruning** removes components that are no longer in your configuration. You choose the scope, and the plan lists every deletion first.
- **Conflict protection**: by default an update fails if someone changed the entity in Ardoq since Terraform last read it.
- **Read-only data sources** for workspaces, the metamodel, reports (including running them), attachments and the current user.

## Quick start

### 1. Install

```hcl
terraform {
  required_providers {
    ardoq = {
      source  = "ankek/ardoq"
      version = "~> 0.0.1"
    }
  }
}
```

Then run `terraform init`.

> [!TIP]
> To test a local build instead of a registry release, see [`builder/local-build.md`](builder/local-build.md).

### 2. Authenticate

Create an API token in your Ardoq user settings. You can pass it as a variable, but an environment variable keeps it out of your files:

```bash
export ARDOQ_API_TOKEN="..."
export ARDOQ_API_HOST="https://yourcompany.ardoq.com"   # optional, defaults to https://app.ardoq.com
export ARDOQ_ORG_LABEL="yourcompany"                    # optional, sent as the X-org header
```

```hcl
provider "ardoq" {}
```

### 3. Manage something

```hcl
resource "ardoq_component" "billing" {
  name           = "Billing Platform"
  root_workspace = "63358ba552e1f10001b09027"
  type_id        = "p7343097242684"
  description    = "Managed by Terraform"

  custom_fields = jsonencode({
    environment = "prod"
  })
}

resource "ardoq_reference" "depends_on" {
  source = ardoq_component.billing.id
  target = "63358ba552e1f10001b09028"
  type   = 2
}
```

```bash
terraform plan
terraform apply
```

Not sure which type IDs and fields your workspace has? Read them with [`ardoq_workspace_context`](#read-the-metamodel).

## Provider configuration

| Argument | Environment variable | Default | Description |
|----------|---------------------|---------|-------------|
| `token` | `ARDOQ_API_TOKEN` | (none, required) | Ardoq API token. Sensitive. |
| `base_url` | `ARDOQ_API_HOST` | `https://app.ardoq.com` | Your Ardoq host or custom domain. |
| `org_label` | `ARDOQ_ORG_LABEL` | (none) | Organization label for the `X-org` header. |
| `timeout_seconds` | | `30` | HTTP timeout. |
| `retry_max_attempts` | | `4` | Retries for transient errors and 429 responses. |
| `version_conflict_strategy` | | `strict` | `strict` or `latest`. See [Concurrent edits](#concurrent-edits). |
| `include_user_details` | | `true` | Read creator and modifier names and emails. See [User details](#user-names-and-emails). |
| `user_agent` | | `terraform-provider-ardoq/<version>` | Custom User-Agent. |

## What you can manage

### Resources

| Resource | Purpose |
|----------|---------|
| [`ardoq_component`](docs/resources/component.md) | A single component. |
| [`ardoq_reference`](docs/resources/reference.md) | A single reference between two components. |
| [`ardoq_component_set`](docs/resources/component_set.md) | Many components, including a hierarchy, in one transactional batch per apply. |
| [`ardoq_reference_set`](docs/resources/reference_set.md) | Many references in one transactional batch per apply. |

### Data sources

| Data source | Returns |
|-------------|---------|
| [`ardoq_component`](docs/data-sources/component.md) / [`ardoq_components`](docs/data-sources/components.md) | Components |
| [`ardoq_reference`](docs/data-sources/reference.md) / [`ardoq_references`](docs/data-sources/references.md) | References |
| [`ardoq_workspace`](docs/data-sources/workspace.md) / [`ardoq_workspaces`](docs/data-sources/workspaces.md) | Workspaces |
| [`ardoq_workspace_context`](docs/data-sources/workspace_context.md) | Component types, reference types, fields and tags of a workspace |
| [`ardoq_report`](docs/data-sources/report.md) / [`ardoq_reports`](docs/data-sources/reports.md) | Report definitions |
| [`ardoq_report_result`](docs/data-sources/report_result.md) | Runs a report and returns its rows as JSON |
| [`ardoq_attachment`](docs/data-sources/attachment.md) / [`ardoq_attachments`](docs/data-sources/attachments.md) | Attachment metadata |
| [`ardoq_me`](docs/data-sources/me.md) | The organization and user that own the API token |

You'll find more examples in [`examples/`](examples/).

## Key features

### Bulk sets

`ardoq_component_set` and `ardoq_reference_set` send every change of an apply in one **transactional** Ardoq Batch API request. Each item has a key you choose, `parent_key` builds a hierarchy within the same request, and `ids["<key>"]` gives you the created OIDs.

```hcl
resource "ardoq_component_set" "platform" {
  root_workspace = "63358ba552e1f10001b09027"

  components = {
    app = { name = "Billing Platform", type_id = "p7343097242684" }
    api = { name = "Billing API",      type_id = "p7343097242684", parent_key = "app" }
    db  = { name = "Billing DB",       type_id = "p7343097242684", parent_key = "app" }
  }
}

output "api_id" {
  value = ardoq_component_set.platform.ids["api"]
}
```

- `unique_by` adopts existing entities for new keys, and the plan warns which keys will adopt which entity.
- `prune` (component sets only, opt-in) deletes components in the workspace that match a `type_id` and/or custom field scope but are not in the set. Whole-workspace prune is rejected. The plan lists every component it will delete, children included, in `pending_prune` and as a warning.
- Deleting a component in Ardoq also deletes its children and their references. `ardoq_reference_set` re-creates references removed that way.
- Import is not supported for sets.

<details>
<summary><b>Large sets and timeouts</b></summary>

The API documents no size limit. In the sandbox, 3,000 creates took about 5 seconds and the `/batch/expand` dry run accepted 20,000 operations.

The request timeout for a batch is `timeout_seconds` plus 10 ms per operation, capped at 15 minutes. A batch write is **never retried** after a timeout, network error or 5xx, because Ardoq may already have committed it. The error then says the outcome is unknown: check Ardoq before you apply again.

</details>

### Create-or-adopt (`unique_by`)

Set `unique_by` and the provider creates the entity with an Ardoq Batch API **upsert**. If exactly one existing entity matches, Terraform adopts it and applies your configuration instead of creating a duplicate.

```hcl
resource "ardoq_component" "billing_api" {
  name           = "Billing API"
  root_workspace = "63358ba552e1f10001b09027"
  type_id        = "p7343097242684"
  custom_fields  = jsonencode({ external_id = "billing-api" })

  unique_by         = ["custom_fields.external_id", "root_workspace"]
  delete_on_destroy = false   # keep it in Ardoq when removed from Terraform
}
```

| Resource | Supported `unique_by` |
|----------|-----------------------|
| `ardoq_component` | `["name", "root_workspace"]`, `["custom_fields.<field>", "root_workspace"]` |
| `ardoq_reference` | `["source", "type"]`, `["target", "type"]`, `["source", "target", "type"]`, `["custom_fields.<field>", "source.root_workspace"]` |

When the `unique_by` values are known at plan time, the plan runs a `/batch/expand` dry run and warns which entity it will adopt. Nothing is written during plan, and apply checks the match again.

> [!WARNING]
> Adopting an entity overwrites its configured fields, and `terraform destroy` deletes it. Set `delete_on_destroy = false` to only remove it from state.

### Concurrent edits

With the default `version_conflict_strategy = "strict"`, an update fails with 409 if the entity was changed in Ardoq after Terraform last read it. Run `terraform apply` again to see the change, or set `version_conflict_strategy = "latest"` in the provider block to overwrite such changes instead.

### Read the metamodel

Component types, reference types and custom fields can't be managed through the API, but you can read them:

```hcl
data "ardoq_workspace_context" "main" {
  workspace_id = "64a1b2c3d4e5f6a7b8c9d0e1"
}

output "component_types" { value = data.ardoq_workspace_context.main.component_types }
output "reference_types" { value = data.ardoq_workspace_context.main.reference_types }
output "fields"          { value = data.ardoq_workspace_context.main.fields }
```

### Attribute behavior

<details>
<summary><b>Fields that force replacement</b></summary>

The API cannot change these fields, so changing them in configuration recreates the resource:

- `ardoq_component`: `root_workspace`, `type_id`
- `ardoq_reference`: `type`

`ardoq_reference` `source` and `target` are updated in place.

</details>

<details>
<summary><b>Clearing attributes and custom fields</b></summary>

Removing an optional attribute from configuration clears it in Ardoq (`description`, `parent`, `color`, `shape`, `icon`, `image`). The exception is `ardoq_reference.display_text`: the Ardoq API rejects clearing it, so removing it from configuration keeps the current value.

`custom_fields` only tracks the keys you set. Keys you remove from configuration are cleared in Ardoq. Every custom field Ardoq returns is available in the read-only `custom_fields_all` attribute.

</details>

<details>
<summary><b id="user-names-and-emails">Metadata, user names and emails</b></summary>

Components, references, workspaces, reports and attachments expose Ardoq's metadata as read-only attributes: `created`, `last_updated`, `created_by` and `last_modified_by` (timestamps and user IDs), plus `created_by_name`, `created_by_email`, `last_modified_by_name` and `last_modified_by_email`.

Two switches control the four name and email fields together:

| Setting | Effect |
|---------|--------|
| `include_user_details = false` in the provider block | The four fields are always empty. The values are removed from API responses and never reach state. Default `true`. |
| Environment variable `ARDOQ_SENSITIVE_USER_DETAILS=true` | The four fields are marked sensitive: redacted in plans and output, but stored in state and usable in configuration. |

Sensitivity is an environment variable rather than a provider argument because Terraform reads the provider schema, including which attributes are sensitive, before it reads the provider configuration.

</details>

## Limitations

The Ardoq Public API v2 ([OpenAPI spec](https://developer.ardoq.com/api/v2/openapi.json)) only offers write endpoints for **components** and **references**. Workspaces, models, component types, reference types and fields have to be managed in the Ardoq UI, so there are no resources for them.

| Entity | Read | Create | Update | Delete |
|--------|:----:|:------:|:------:|:------:|
| Component | ✅ | ✅ | ✅ | ✅ |
| Reference | ✅ | ✅ | ✅ | ✅ |
| Workspace | ✅ data source | ❌ | ❌ | ❌ |
| Workspace context (metamodel) | ✅ data source | ❌ | ❌ | ❌ |
| Report | ✅ data source, incl. run | ❌ | ❌ | ❌ |
| Attachment | ✅ metadata only | ❌ | ❌ | ❌ |
| Current org / user (`/me`) | ✅ data source | ❌ | ❌ | ❌ |

## Upgrade notes (unreleased)

> [!IMPORTANT]
> These changes can affect existing configurations.

- `ardoq_component.component_key` is read-only. The API never accepted it on write; it was silently ignored.
- `ardoq_reference.root_workspace` and `target_workspace` are read-only (Ardoq derives them from `source` and `target`). Remove them from configuration.
- `ardoq_reference.source` and `target` no longer force replacement.
- REST creates and batch writes are no longer retried after a 5xx, network error, timeout or cancellation, because a retry could create duplicates. They fail with an "outcome unknown" error instead. Only 429 is still retried for them. Reads, updates, deletes and `/batch/expand` are retried as before.
- `custom_fields` only tracks the keys present in configuration, and after import it starts as `{}`. Existing state is migrated automatically (schema version 1): the first plan after upgrading shows your configured keys being re-applied with unchanged values, and other keys are left alone.

## Development

Requires Go (see [`go.mod`](go.mod)) and Terraform 1.0 or newer.

```bash
make build       # compile the binary
make install     # install into the local Terraform plugins directory
make test        # unit tests
make testacc     # acceptance tests (write to Ardoq, see below)
make lint        # go vet + go fmt
make generate    # regenerate docs/ with terraform-plugin-docs
```

<details>
<summary><b>Running acceptance tests</b></summary>

Acceptance tests create and delete real entities. Use a sandbox workspace.

```bash
export TF_ACC=1
export ARDOQ_API_TOKEN="your-token"
export ARDOQ_API_HOST="https://app.ardoq.com"        # optional
export ARDOQ_TEST_WORKSPACE_ID="<existing workspace OID>"
export ARDOQ_TEST_TYPE_ID="<existing component type id>"
export ARDOQ_TEST_CUSTOM_FIELD="<Text field API key on that type>"  # optional, enables custom field tests
export ARDOQ_TEST_REPORT_ID="<report OID>"            # optional, enables report tests (the report must cover the test workspace)

make testacc
```

> [!CAUTION]
> Cleanup deletes every `tf-acc-*` component in the test workspace. Never run two acceptance runs against the same workspace at the same time.

</details>

Building and releasing are covered in [`build.md`](build.md). Local testing with a development build is in [`builder/local-build.md`](builder/local-build.md).
