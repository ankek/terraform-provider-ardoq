package provider

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

// Acceptance tests run against the real muxed protocol 6 server (SDKv2 +
// plugin-framework), exactly as Terraform runs the provider.
var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"ardoq": func() (tfprotov6.ProviderServer, error) {
		return NewMuxServer(context.Background(), "test")
	},
}

var (
	testAccClientOnce sync.Once
	testAccClientVal  *client.Client
)

// testAccClient is an API client for test checks, configured from the same
// environment variables as the provider.
func testAccClient() *client.Client {
	testAccClientOnce.Do(func() {
		host := os.Getenv("ARDOQ_API_HOST")
		if host == "" {
			host = "https://app.ardoq.com"
		}
		c, err := client.New(host, os.Getenv("ARDOQ_API_TOKEN"), os.Getenv("ARDOQ_ORG_LABEL"), "terraform-provider-ardoq/acctest", 30*time.Second, 4)
		if err != nil {
			panic(err)
		}
		testAccClientVal = c
	})
	return testAccClientVal
}

func testAccPreCheck(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run acceptance tests")
	}
	if os.Getenv("ARDOQ_API_TOKEN") == "" {
		t.Fatal("ARDOQ_API_TOKEN must be set for acceptance tests")
	}
}

// --- Component Tests ---

func TestAccArdoqComponent_basic(t *testing.T) {
	testAccPreCheck(t)
	workspace := os.Getenv("ARDOQ_TEST_WORKSPACE_ID")
	typeID := os.Getenv("ARDOQ_TEST_TYPE_ID")
	if workspace == "" || typeID == "" {
		t.Skip("ARDOQ_TEST_WORKSPACE_ID and ARDOQ_TEST_TYPE_ID must be set")
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckArdoqComponentDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccArdoqComponentConfig(workspace, typeID, "tf-acc-test-component", "Acceptance test component"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("ardoq_component.test", "description", "Acceptance test component"),
					resource.TestCheckResourceAttr("ardoq_component.test", "name", "tf-acc-test-component"),
					resource.TestCheckResourceAttr("ardoq_component.test", "root_workspace", workspace),
					resource.TestCheckResourceAttr("ardoq_component.test", "type_id", typeID),
					resource.TestCheckResourceAttrSet("ardoq_component.test", "id"),
					resource.TestCheckResourceAttrSet("ardoq_component.test", "version"),
					resource.TestCheckResourceAttrSet("ardoq_component.test", "type_name"),
					resource.TestCheckResourceAttrSet("ardoq_component.test", "created"),
					resource.TestCheckResourceAttrSet("ardoq_component.test", "created_by"),
					resource.TestCheckResourceAttrSet("ardoq_component.test", "last_updated"),
					resource.TestCheckResourceAttrSet("ardoq_component.test", "last_modified_by"),
					resource.TestCheckResourceAttrSet("ardoq_component.test", "created_by_name"),
					resource.TestCheckResourceAttrSet("ardoq_component.test", "created_by_email"),
					resource.TestCheckResourceAttrSet("ardoq_component.test", "last_modified_by_email"),
				),
			},
			{
				// Rename and remove the description: it must be cleared in Ardoq.
				Config: testAccArdoqComponentConfig(workspace, typeID, "tf-acc-test-component-updated", ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("ardoq_component.test", "name", "tf-acc-test-component-updated"),
					resource.TestCheckResourceAttr("ardoq_component.test", "description", ""),
				),
			},
			{
				ResourceName:            "ardoq_component.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"custom_fields"},
			},
		},
	})
}

func testAccArdoqComponentConfig(workspace, typeID, name, description string) string {
	desc := ""
	if description != "" {
		desc = fmt.Sprintf("description = %q", description)
	}
	return fmt.Sprintf(`
resource "ardoq_component" "test" {
  name           = %q
  root_workspace = %q
  type_id        = %q
  %s
}
`, name, workspace, typeID, desc)
}

// captureID stores a resource id so a later step can assert it did not change.
func captureID(name string, id *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not found in state", name)
		}
		*id = rs.Primary.ID
		return nil
	}
}

func checkIDUnchanged(name string, id *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not found in state", name)
		}
		if rs.Primary.ID != *id {
			return fmt.Errorf("%s was replaced: id %s -> %s", name, *id, rs.Primary.ID)
		}
		return nil
	}
}

func TestAccArdoqComponent_uniqueByAdopt(t *testing.T) {
	testAccPreCheck(t)
	workspace := os.Getenv("ARDOQ_TEST_WORKSPACE_ID")
	typeID := os.Getenv("ARDOQ_TEST_TYPE_ID")
	if workspace == "" || typeID == "" {
		t.Skip("ARDOQ_TEST_WORKSPACE_ID and ARDOQ_TEST_TYPE_ID must be set")
	}

	existing := fmt.Sprintf(`
resource "ardoq_component" "existing" {
  name           = "tf-acc-upsert"
  root_workspace = %q
  type_id        = %q
}
`, workspace, typeID)
	adopted := existing + fmt.Sprintf(`
resource "ardoq_component" "adopted" {
  name              = ardoq_component.existing.name
  root_workspace    = %q
  type_id           = %q
  description       = "adopted via unique_by"
  unique_by         = ["name", "root_workspace"]
  delete_on_destroy = false
}
`, workspace, typeID)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckArdoqComponentDestroy,
		Steps: []resource.TestStep{
			{Config: existing},
			{
				// The upsert must adopt the existing component, not create a duplicate.
				Config: adopted,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("ardoq_component.adopted", "id", "ardoq_component.existing", "id"),
					resource.TestCheckResourceAttr("ardoq_component.adopted", "description", "adopted via unique_by"),
				),
				// "existing" still has no description in config, so a re-plan
				// shows it clearing the value the adopter set.
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func testAccCheckArdoqComponentDestroy(s *terraform.State) error {
	c := testAccClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "ardoq_component" {
			continue
		}
		_, err := c.GetEntity(context.Background(), "/api/v2/components", rs.Primary.ID)
		if err == nil {
			return fmt.Errorf("ardoq_component %s still exists", rs.Primary.ID)
		}
		if apiErr, ok := err.(*client.APIError); ok && apiErr.StatusCode != 404 {
			return fmt.Errorf("unexpected error checking ardoq_component %s: %s", rs.Primary.ID, err)
		}
	}
	return nil
}

func testAccCheckArdoqReferenceDestroy(s *terraform.State) error {
	c := testAccClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "ardoq_reference" {
			continue
		}
		_, err := c.GetEntity(context.Background(), "/api/v2/references", rs.Primary.ID)
		if err == nil {
			return fmt.Errorf("ardoq_reference %s still exists", rs.Primary.ID)
		}
		if apiErr, ok := err.(*client.APIError); ok && apiErr.StatusCode != 404 {
			return fmt.Errorf("unexpected error checking ardoq_reference %s: %s", rs.Primary.ID, err)
		}
	}
	return nil
}

// --- Reference Tests ---

func TestAccArdoqReference_basic(t *testing.T) {
	testAccPreCheck(t)
	workspace := os.Getenv("ARDOQ_TEST_WORKSPACE_ID")
	typeID := os.Getenv("ARDOQ_TEST_TYPE_ID")
	if workspace == "" || typeID == "" {
		t.Skip("ARDOQ_TEST_WORKSPACE_ID and ARDOQ_TEST_TYPE_ID must be set")
	}

	var refID string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckArdoqReferenceDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccArdoqReferenceConfig(workspace, typeID, "target", `display_text = "tf-acc-ref"`),
				Check: resource.ComposeTestCheckFunc(
					captureID("ardoq_reference.test", &refID),
					resource.TestCheckResourceAttr("ardoq_reference.test", "root_workspace", workspace),
					resource.TestCheckResourceAttrSet("ardoq_reference.test", "id"),
					resource.TestCheckResourceAttr("ardoq_reference.test", "type", "2"),
					resource.TestCheckResourceAttr("ardoq_reference.test", "display_text", "tf-acc-ref"),
					resource.TestCheckResourceAttrSet("ardoq_reference.test", "created"),
					resource.TestCheckResourceAttrSet("ardoq_reference.test", "last_updated"),
				),
			},
			{
				// Re-point the target in place. Removing display_text keeps the
				// value, because the Ardoq API cannot clear it.
				Config: testAccArdoqReferenceConfig(workspace, typeID, "target2", ""),
				Check: resource.ComposeTestCheckFunc(
					checkIDUnchanged("ardoq_reference.test", &refID),
					resource.TestCheckResourceAttrPair("ardoq_reference.test", "target", "ardoq_component.target2", "id"),
					resource.TestCheckResourceAttr("ardoq_reference.test", "display_text", "tf-acc-ref"),
				),
			},
			{
				ResourceName:            "ardoq_reference.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"custom_fields"},
			},
		},
	})
}

func testAccArdoqReferenceConfig(workspace, typeID, target, extra string) string {
	return fmt.Sprintf(`
resource "ardoq_component" "source" {
  name           = "tf-acc-ref-source"
  root_workspace = %q
  type_id        = %q
}

resource "ardoq_component" "target" {
  name           = "tf-acc-ref-target"
  root_workspace = %q
  type_id        = %q
}

resource "ardoq_component" "target2" {
  name           = "tf-acc-ref-target2"
  root_workspace = %q
  type_id        = %q
}

resource "ardoq_reference" "test" {
  source = ardoq_component.source.id
  target = ardoq_component.%s.id
  type   = 2
  %s
}
`, workspace, typeID, workspace, typeID, workspace, typeID, target, extra)
}

// --- Data Source Tests ---

func TestAccArdoqDataSourceMe_basic(t *testing.T) {
	testAccPreCheck(t)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `data "ardoq_me" "this" {}`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttrSet("data.ardoq_me.this", "org_label"),
				resource.TestCheckResourceAttrSet("data.ardoq_me.this", "org_name"),
				resource.TestCheckResourceAttrSet("data.ardoq_me.this", "user_email"),
			),
		}},
	})
}

func TestAccArdoqDataSourceComponent_basic(t *testing.T) {
	testAccPreCheck(t)
	workspace := os.Getenv("ARDOQ_TEST_WORKSPACE_ID")
	typeID := os.Getenv("ARDOQ_TEST_TYPE_ID")
	if workspace == "" || typeID == "" {
		t.Skip("ARDOQ_TEST_WORKSPACE_ID and ARDOQ_TEST_TYPE_ID must be set")
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "ardoq_component" "ds_test" {
  name           = "tf-acc-ds-component"
  root_workspace = %q
  type_id        = %q
}

data "ardoq_component" "test" {
  id = ardoq_component.ds_test.id
}
`, workspace, typeID),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("data.ardoq_component.test", "name", "tf-acc-ds-component"),
				),
			},
		},
	})
}

func TestAccArdoqDataSourceComponents_basic(t *testing.T) {
	testAccPreCheck(t)
	workspace := os.Getenv("ARDOQ_TEST_WORKSPACE_ID")
	if workspace == "" {
		t.Skip("ARDOQ_TEST_WORKSPACE_ID must be set")
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
data "ardoq_components" "test" {
  root_workspace = %q
}
`, workspace),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("data.ardoq_components.test", "components.#"),
				),
			},
		},
	})
}

func TestAccArdoqDataSourceWorkspaces_basic(t *testing.T) {
	testAccPreCheck(t)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `data "ardoq_workspaces" "test" {}`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("data.ardoq_workspaces.test", "workspaces.#"),
				),
			},
		},
	})
}

func TestAccArdoqDataSourceWorkspaceContext_basic(t *testing.T) {
	testAccPreCheck(t)
	workspace := os.Getenv("ARDOQ_TEST_WORKSPACE_ID")
	if workspace == "" {
		t.Skip("ARDOQ_TEST_WORKSPACE_ID must be set")
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
data "ardoq_workspace_context" "test" {
  workspace_id = %q
}
`, workspace),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("data.ardoq_workspace_context.test", "root_workspace"),
					resource.TestCheckResourceAttrSet("data.ardoq_workspace_context.test", "component_types.#"),
					resource.TestCheckResourceAttrSet("data.ardoq_workspace_context.test", "reference_types.#"),
					resource.TestCheckResourceAttrSet("data.ardoq_workspace_context.test", "fields.#"),
					resource.TestCheckResourceAttrSet("data.ardoq_workspace_context.test", "tags.#"),
					resource.TestCheckResourceAttrSet("data.ardoq_workspace_context.test", "raw"),
				),
			},
		},
	})
}

func TestAccArdoqDataSourceReportResult_basic(t *testing.T) {
	testAccPreCheck(t)
	reportID := os.Getenv("ARDOQ_TEST_REPORT_ID")
	if reportID == "" {
		t.Skip("ARDOQ_TEST_REPORT_ID must be set")
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
data "ardoq_report" "test" {
  id = %q
}

data "ardoq_report_result" "test" {
  report_id = data.ardoq_report.test.id
  format    = "tabular"
}
`, reportID),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("data.ardoq_report.test", "name"),
					resource.TestCheckResourceAttrSet("data.ardoq_report.test", "columns.#"),
					resource.TestCheckResourceAttrSet("data.ardoq_report_result.test", "rows_json"),
					resource.TestCheckResourceAttrSet("data.ardoq_report_result.test", "columns.#"),
				),
			},
		},
	})
}

// Runs the report after creating a component in the workspace the report
// covers (ARDOQ_TEST_REPORT_ID must report on ARDOQ_TEST_WORKSPACE_ID).
func TestAccArdoqDataSourceReportResult_rows(t *testing.T) {
	testAccPreCheck(t)
	reportID := os.Getenv("ARDOQ_TEST_REPORT_ID")
	workspace := os.Getenv("ARDOQ_TEST_WORKSPACE_ID")
	typeID := os.Getenv("ARDOQ_TEST_TYPE_ID")
	if reportID == "" || workspace == "" || typeID == "" {
		t.Skip("ARDOQ_TEST_REPORT_ID, ARDOQ_TEST_WORKSPACE_ID and ARDOQ_TEST_TYPE_ID must be set")
	}
	component := fmt.Sprintf(`
resource "ardoq_component" "report_row" {
  name           = "tf-acc-report-row"
  root_workspace = %q
  type_id        = %q
}
`, workspace, typeID)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckArdoqComponentDestroy,
		Steps: []resource.TestStep{
			{Config: component},
			{
				// Report results come from Ardoq's search index, which lags
				// writes by several seconds: wait until the row is visible.
				PreConfig: func() { waitForReportRows(t, reportID, 1, 60*time.Second) },
				Config: component + fmt.Sprintf(`
data "ardoq_report_result" "test" {
  report_id  = %q
  format     = "objects"
  key_format = "key"
  depends_on = [ardoq_component.report_row]
}
`, reportID),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("data.ardoq_report_result.test", "row_count", "1"),
					resource.TestMatchResourceAttr("data.ardoq_report_result.test", "rows_json", regexp.MustCompile(`"name":"tf-acc-report-row"`)),
				),
			},
		},
	})
}

func TestAccArdoqDataSourceAttachments_basic(t *testing.T) {
	testAccPreCheck(t)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `data "ardoq_attachments" "test" {}`,
				Check:  resource.TestCheckResourceAttrSet("data.ardoq_attachments.test", "attachments.#"),
			},
		},
	})
}

// checkComponentCustomFieldCleared reads the component directly from Ardoq and
// fails if the custom field still has a value.
func checkComponentCustomFieldCleared(name, field string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not found in state", name)
		}
		c := testAccClient()
		e, err := c.GetEntity(context.Background(), "/api/v2/components", rs.Primary.ID)
		if err != nil {
			return err
		}
		cf, _ := e["customFields"].(map[string]interface{})
		if v, ok := cf[field]; ok && v != nil && v != "" {
			return fmt.Errorf("custom field %s was not cleared in Ardoq: %v", field, v)
		}
		return nil
	}
}

func testAccCustomFieldEnv(t *testing.T) (workspace, typeID, field string) {
	t.Helper()
	workspace = os.Getenv("ARDOQ_TEST_WORKSPACE_ID")
	typeID = os.Getenv("ARDOQ_TEST_TYPE_ID")
	field = os.Getenv("ARDOQ_TEST_CUSTOM_FIELD")
	if workspace == "" || typeID == "" || field == "" {
		t.Skip("ARDOQ_TEST_WORKSPACE_ID, ARDOQ_TEST_TYPE_ID and ARDOQ_TEST_CUSTOM_FIELD (a Text field on that type) must be set")
	}
	return
}

func TestAccArdoqComponent_customFieldsClear(t *testing.T) {
	testAccPreCheck(t)
	workspace, typeID, field := testAccCustomFieldEnv(t)

	cfg := func(customFields string) string {
		return fmt.Sprintf(`
resource "ardoq_component" "cf" {
  name           = "tf-acc-custom-fields"
  root_workspace = %q
  type_id        = %q
  %s
}
`, workspace, typeID, customFields)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckArdoqComponentDestroy,
		Steps: []resource.TestStep{
			{
				Config: cfg(fmt.Sprintf(`custom_fields = jsonencode({ %s = "tf-acc-value" })`, field)),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("ardoq_component.cf", "custom_fields", fmt.Sprintf(`{"%s":"tf-acc-value"}`, field)),
					resource.TestMatchResourceAttr("ardoq_component.cf", "custom_fields_all", regexp.MustCompile(`tf-acc-value`)),
				),
			},
			{
				// Removing the key must clear the value in Ardoq.
				Config: cfg(""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("ardoq_component.cf", "custom_fields", "{}"),
					checkComponentCustomFieldCleared("ardoq_component.cf", field),
				),
			},
		},
	})
}

func TestAccArdoqComponent_uniqueByCustomField(t *testing.T) {
	testAccPreCheck(t)
	workspace, typeID, field := testAccCustomFieldEnv(t)

	existing := fmt.Sprintf(`
resource "ardoq_component" "existing" {
  name           = "tf-acc-upsert-cf"
  root_workspace = %q
  type_id        = %q
  custom_fields  = jsonencode({ %s = "tf-acc-ext-1" })
}
`, workspace, typeID, field)
	adopted := existing + fmt.Sprintf(`
resource "ardoq_component" "adopted" {
  name              = ardoq_component.existing.name
  root_workspace    = %q
  type_id           = %q
  custom_fields     = jsonencode({ %s = "tf-acc-ext-1" })
  unique_by         = ["custom_fields.%s", "root_workspace"]
  delete_on_destroy = false
}
`, workspace, typeID, field, field)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckArdoqComponentDestroy,
		Steps: []resource.TestStep{
			{Config: existing},
			{
				Config: adopted,
				Check:  resource.TestCheckResourceAttrPair("ardoq_component.adopted", "id", "ardoq_component.existing", "id"),
			},
		},
	})
}

func waitForReportRows(t *testing.T, reportID string, min int, timeout time.Duration) {
	t.Helper()
	c := testAccClient()
	deadline := time.Now().Add(timeout)
	for {
		rows, _, err := c.ListRaw(context.Background(), "/api/v2/reports/"+reportID+"/run/tabular", nil)
		if err == nil && len(rows) >= min {
			return
		}
		if time.Now().After(deadline) {
			t.Logf("report %s still has fewer than %d rows after %s (err=%v)", reportID, min, timeout, err)
			return
		}
		time.Sleep(2 * time.Second)
	}
}
