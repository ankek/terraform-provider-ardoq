# Terraform Provider Ardoq

This provider lets Terraform interact with the Ardoq Public API.

## Features

Resources (full CRUD):
- ardoq_component
- ardoq_reference
- ardoq_component_set (many components in one transactional batch per apply)
- ardoq_reference_set (many references in one transactional batch per apply)

Full attribute reference: [`docs/`](docs/) (generated with `make generate`).

Data sources (read-only):
- ardoq_component / ardoq_components
- ardoq_reference / ardoq_references
- ardoq_workspace / ardoq_workspaces
- ardoq_workspace_context (component types, reference types, fields, tags)
- ardoq_report / ardoq_reports (report definitions)
- ardoq_report_result (run a report; rows as JSON)
- ardoq_attachment / ardoq_attachments (attachment metadata)
- ardoq_me (organization and user of the API token)

Components, references, workspaces, reports and attachments also expose
Ardoq's metadata as read-only attributes: `created`, `last_updated`,
`created_by` and `last_modified_by` (timestamps and user ids), plus
`created_by_name`, `created_by_email`, `last_modified_by_name` and
`last_modified_by_email` (user names and emails).

Two switches control the user names and emails (all four fields together):

| Setting | Effect |
|---------|--------|
| `include_user_details = false` in the provider block | The four fields are always empty; the values are removed from API responses and never reach state. Default `true`. |
| Environment variable `ARDOQ_SENSITIVE_USER_DETAILS=true` | The four fields are marked sensitive: redacted in plans and output, but stored in state and usable in configuration. |

Sensitivity is an environment variable rather than a provider attribute
because Terraform reads the provider schema, including which attributes are
sensitive, before it reads the provider configuration.

## API Coverage

The [Ardoq Public API v2](https://developer.ardoq.com) ([OpenAPI spec](https://developer.ardoq.com/api/v2/openapi.json)) only exposes CRUD for **components** and **references**. Workspaces have no write endpoints, and models and fields are not exposed at all (not in the incubating API either), so `ardoq_workspace`, `ardoq_field` and `ardoq_model` resources cannot be implemented.

| Entity | Read | Create | Update | Delete |
|--------|------|--------|--------|--------|
| Component | ✓ | ✓ | ✓ | ✓ |
| Reference | ✓ | ✓ | ✓ | ✓ |
| Workspace | ✓ (data source) | — | — | — |
| Workspace Context | ✓ (data source) | — | — | — |
| Report | ✓ (data source, incl. run) | — | — | — |
| Attachment | ✓ (metadata data source) | — | — | — |
| Current org / user (`/me`) | ✓ (data source) | — | — | — |

### Metamodel (component types, reference types, fields)

The Ardoq Public API does not expose endpoints to create, update, or delete component types, reference types, or custom fields. These must be configured in the Ardoq UI.

Use `data "ardoq_workspace_context"` to read the metamodel for a workspace:

```hcl
data "ardoq_workspace_context" "main" {
  workspace_id = "64a1b2c3d4e5f6a7b8c9d0e1"
}

# Access component types
output "component_types" {
  value = data.ardoq_workspace_context.main.component_types
}

# Access reference types
output "reference_types" {
  value = data.ardoq_workspace_context.main.reference_types
}

# Access custom fields
output "fields" {
  value = data.ardoq_workspace_context.main.fields
}
```

### Immutable fields (ForceNew)

These fields trigger resource recreation when changed (the API cannot change them):

- `ardoq_component`: `root_workspace`, `type_id`
- `ardoq_reference`: `type`

`ardoq_reference` `source` and `target` are updated in place.

### Clearing attributes

Removing an optional attribute from configuration clears it in Ardoq
(`description`, `parent`, `color`, `shape`, `icon`, `image`). The exception is
`ardoq_reference.display_text`: the Ardoq API rejects clearing it, so removing it
from configuration keeps the current value.
`custom_fields` only tracks the keys you set; keys removed from configuration are
cleared in Ardoq. All custom fields returned by Ardoq are available in the
read-only `custom_fields_all` attribute.

### Create-or-adopt (`unique_by`)

Set `unique_by` to create a component or reference with an Ardoq Batch API
**upsert**: if exactly one existing entity matches, Terraform adopts it and
applies your configuration instead of creating a duplicate.

| Resource | Supported `unique_by` |
|----------|-----------------------|
| `ardoq_component` | `["name", "root_workspace"]`, `["custom_fields.<field>", "root_workspace"]` |
| `ardoq_reference` | `["source", "type"]`, `["target", "type"]`, `["source", "target", "type"]`, `["custom_fields.<field>", "source.root_workspace"]` |

When the `unique_by` values are known at plan time, the plan runs a `/batch/expand`
dry run and warns which existing entity will be adopted. Nothing is written
during plan, and apply checks the match again.

Adopting an entity overwrites its configured fields, and `terraform destroy`
deletes it. Set `delete_on_destroy = false` to only remove it from state.

### Bulk resources (`ardoq_component_set`, `ardoq_reference_set`)

Use these to manage many components or references in one **transactional** Ardoq
Batch API request per apply: either every change in the apply succeeds or none
does. Each item has a key you choose. Within a set, `parent_key` points at
another key, so a whole hierarchy is created in one request. Read the OIDs from
`ids["<key>"]`. See `examples/resources/ardoq_component_set/resource.tf` and
`examples/resources/ardoq_reference_set/resource.tf`.

- `unique_by` adopts existing entities for new keys. The plan warns which keys
  will adopt which existing entity.
- `prune` (component set only, opt-in) deletes components in the workspace that
  match a `type_id` and/or custom field scope but are not in the set.
  Whole-workspace prune is rejected. The plan lists every component that will be
  deleted, including children, in `pending_prune` and as a warning.
- Deleting a component in Ardoq also deletes its children and references.
  References removed this way are re-created by `ardoq_reference_set`.
- Import is not supported.

**Large sets:** the API documents no size limit. In the sandbox, 3,000 creates
took about 5 s and the `/batch/expand` dry run accepted 20,000. The request
timeout for a batch is `timeout_seconds` plus 10 ms per operation, capped at
15 min. A batch write is never retried after a timeout, network error or 5xx,
because it may already have been committed. The error then says the outcome is
unknown, and you should check Ardoq before applying again.

### Concurrent edits

By default (`version_conflict_strategy = "strict"`) an update fails with 409 if the
entity was changed in Ardoq after Terraform last read it. Set
`version_conflict_strategy = "latest"` in the provider block to overwrite instead.

### Breaking changes (unreleased)

- `ardoq_component.component_key` is read-only. The API never accepted it on write; it was silently ignored.
- `ardoq_reference.root_workspace` and `target_workspace` are read-only (derived from `source`/`target` by Ardoq). Remove them from configuration.
- `ardoq_reference.source` / `target` no longer force replacement.
- REST creates and batch writes are no longer retried after a 5xx, network error, timeout or cancellation, because a retry could create duplicates. They fail with an "outcome unknown" error instead. Only 429 is still retried for them. Reads, updates, deletes and `/batch/expand` are retried as before.
- `custom_fields` now only tracks the keys present in configuration; after import it starts as `{}`. Existing state is migrated automatically (schema version 1): the first plan after upgrading shows your configured keys being re-applied with unchanged values, and other keys are left alone.

## Running Acceptance Tests

```bash
export TF_ACC=1
export ARDOQ_API_TOKEN="your-token"
export ARDOQ_API_HOST="https://app.ardoq.com"  # optional
export ARDOQ_TEST_WORKSPACE_ID="<existing workspace OID>"
export ARDOQ_TEST_TYPE_ID="<existing component type id>"
export ARDOQ_TEST_CUSTOM_FIELD="<Text field API key on that type>"  # optional, enables custom field tests
export ARDOQ_TEST_REPORT_ID="<report OID>"            # optional, enables report data source tests (report must cover the test workspace)

make testacc
```

Acceptance tests delete every `tf-acc-*` component in the test workspace during
cleanup. Never run two acceptance runs against the same workspace at the same
time.

## Development

```bash
make build       # compile binary
make install     # install to local terraform plugins dir
make test        # run unit tests
make testacc     # run acceptance tests
make lint        # go vet + go fmt
make generate    # generate docs via terraform-plugin-docs
```
