package provider

import "testing"

func TestProviderRegistration(t *testing.T) {
	p := New("test")()

	resources := []string{
		"ardoq_component",
		"ardoq_reference",
	}
	for _, name := range resources {
		if _, ok := p.ResourcesMap[name]; !ok {
			t.Fatalf("missing resource %s", name)
		}
	}

	dataSources := []string{
		"ardoq_component",
		"ardoq_components",
		"ardoq_reference",
		"ardoq_references",
		"ardoq_workspace",
		"ardoq_workspaces",
		"ardoq_workspace_context",
		"ardoq_report",
		"ardoq_reports",
		"ardoq_report_result",
		"ardoq_attachment",
		"ardoq_attachments",
		"ardoq_me",
	}
	for _, name := range dataSources {
		if _, ok := p.DataSourcesMap[name]; !ok {
			t.Fatalf("missing data source %s", name)
		}
	}
}

func TestProviderSchemaKeys(t *testing.T) {
	p := New("test")()
	keys := []string{"token", "base_url", "org_label", "user_agent", "timeout_seconds", "retry_max_attempts", "version_conflict_strategy"}
	for _, key := range keys {
		if _, ok := p.Schema[key]; !ok {
			t.Fatalf("missing provider schema key %s", key)
		}
	}
}

func TestProviderInternalValidate(t *testing.T) {
	if err := New("test")().InternalValidate(); err != nil {
		t.Fatal(err)
	}
}
