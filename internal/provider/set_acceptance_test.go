package provider

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

func testAccSetEnv(t *testing.T) (workspace, typeID string) {
	t.Helper()
	testAccPreCheck(t)
	workspace = os.Getenv("ARDOQ_TEST_WORKSPACE_ID")
	typeID = os.Getenv("ARDOQ_TEST_TYPE_ID")
	if workspace == "" || typeID == "" {
		t.Skip("ARDOQ_TEST_WORKSPACE_ID and ARDOQ_TEST_TYPE_ID must be set")
	}
	return
}

func componentByID(id string) (map[string]interface{}, error) {
	return testAccClient().GetEntity(context.Background(), "/api/v2/components", id)
}

func setID(s *terraform.State, res, key string) (string, error) {
	rs, ok := s.RootModule().Resources[res]
	if !ok {
		return "", fmt.Errorf("%s not in state", res)
	}
	id := rs.Primary.Attributes["ids."+key]
	if id == "" {
		return "", fmt.Errorf("%s has no id for key %q", res, key)
	}
	return id, nil
}

// checkParent asserts in Ardoq that component key's parent is parentKey
// ("" for a root component).
func checkParent(res, key, parentKey string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := setID(s, res, key)
		if err != nil {
			return err
		}
		e, err := componentByID(id)
		if err != nil {
			return err
		}
		want := ""
		if parentKey != "" {
			if want, err = setID(s, res, parentKey); err != nil {
				return err
			}
		}
		if got := stringOrEmpty(e["parent"]); got != want {
			return fmt.Errorf("%s parent = %q, want %q", key, got, want)
		}
		return nil
	}
}

func captureSetID(res, key string, into *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := setID(s, res, key)
		*into = id
		return err
	}
}

func checkSetIDUnchanged(res, key string, was *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := setID(s, res, key)
		if err != nil {
			return err
		}
		if id != *was {
			return fmt.Errorf("%s[%s] was re-created: %s -> %s", res, key, *was, id)
		}
		return nil
	}
}

func checkGone(id *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		_, err := componentByID(*id)
		if apiErr, ok := err.(*client.APIError); ok && apiErr.StatusCode == 404 {
			return nil
		}
		return fmt.Errorf("component %s should have been deleted (err=%v)", *id, err)
	}
}

func checkExists(id *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		_, err := componentByID(*id)
		return err
	}
}

// cleanupWorkspace deletes any test leftovers (names starting with tf-acc-)
// and fails if Terraform-managed components were not deleted.
func cleanupWorkspace(workspace string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		c := testAccClient()
		all, err := c.ListEntities(context.Background(), "/api/v2/components", map[string]string{"rootWorkspace": workspace})
		if err != nil {
			return err
		}
		var leftovers []string
		ops := &client.BatchOperations{}
		for _, e := range all {
			name := stringOrEmpty(e["name"])
			if strings.HasPrefix(name, "tf-acc-") {
				ops.Delete = append(ops.Delete, client.BatchDelete{ID: stringOrEmpty(e["_id"])})
				if !strings.HasPrefix(name, "tf-acc-unmanaged") {
					leftovers = append(leftovers, name)
				}
			}
		}
		if len(ops.Delete) > 0 {
			if _, err := c.Batch(context.Background(), &client.BatchRequest{Components: ops}); err != nil {
				return err
			}
		}
		if len(leftovers) > 0 {
			return fmt.Errorf("managed components not deleted on destroy: %v", leftovers)
		}
		return nil
	}
}

func TestAccArdoqComponentSet_lifecycle(t *testing.T) {
	workspace, typeID := testAccSetEnv(t)

	cfg := func(components, references string) string {
		return fmt.Sprintf(`
resource "ardoq_component_set" "test" {
  root_workspace = %q
  components = {
%s
  }
}

resource "ardoq_reference_set" "test" {
  references = {
%s
  }
}
`, workspace, components, references)
	}
	comp := func(key, name, extra string) string {
		return fmt.Sprintf("    %s = { name = %q, type_id = %q %s }\n", key, name, typeID, extra)
	}
	ids := `ardoq_component_set.test.ids`

	var dbID, cacheID, refID string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             cleanupWorkspace(workspace),
		Steps: []resource.TestStep{
			{
				// Hierarchy created in one batch (parent via batchId) plus a reference.
				Config: cfg(
					comp("app", "tf-acc-set-app", `, description = "the app"`)+
						comp("db", "tf-acc-set-db", `, parent_key = "app"`)+
						comp("cache", "tf-acc-set-cache", `, parent_key = "app"`),
					fmt.Sprintf(`    app_db = { source = %s["app"], target = %s["db"], type = 4, display_text = "uses" }`, ids, ids)),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("ardoq_component_set.test", "ids.%", "3"),
					resource.TestCheckResourceAttr("ardoq_component_set.test", "pending_prune.#", "0"),
					checkParent("ardoq_component_set.test", "db", "app"),
					checkParent("ardoq_component_set.test", "cache", "app"),
					captureSetID("ardoq_component_set.test", "db", &dbID),
					captureSetID("ardoq_component_set.test", "cache", &cacheID),
					captureSetID("ardoq_reference_set.test", "app_db", &refID),
				),
			},
			{
				// Single-field change: updated in place, ids stable.
				Config: cfg(
					comp("app", "tf-acc-set-app", "")+
						comp("db", "tf-acc-set-database", `, parent_key = "app"`)+
						comp("cache", "tf-acc-set-cache", `, parent_key = "app"`),
					fmt.Sprintf(`    app_db = { source = %s["app"], target = %s["db"], type = 4, display_text = "uses" }`, ids, ids)),
				Check: resource.ComposeTestCheckFunc(
					checkSetIDUnchanged("ardoq_component_set.test", "db", &dbID),
					checkSetIDUnchanged("ardoq_reference_set.test", "app_db", &refID),
					func(s *terraform.State) error {
						e, err := componentByID(dbID)
						if err != nil {
							return err
						}
						if e["name"] != "tf-acc-set-database" {
							return fmt.Errorf("name not updated: %v", e["name"])
						}
						app, _ := setID(s, "ardoq_component_set.test", "app")
						a, err := componentByID(app)
						if err != nil {
							return err
						}
						if d := stringOrEmpty(a["description"]); d != "" {
							return fmt.Errorf("description not cleared: %q", d)
						}
						return nil
					},
				),
			},
			{
				// Remove the parent while re-parenting its children in the same
				// apply: children survive (Ardoq would cascade-delete them
				// otherwise). The reference to the removed component is
				// cascade-deleted by Ardoq and re-created by the reference set.
				Config: cfg(
					comp("db", "tf-acc-set-database", "")+
						comp("cache", "tf-acc-set-cache", `, parent_key = "db"`),
					fmt.Sprintf(`    app_db = { source = %s["cache"], target = %s["db"], type = 4, display_text = "uses" }`, ids, ids)),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("ardoq_component_set.test", "ids.%", "2"),
					checkSetIDUnchanged("ardoq_component_set.test", "db", &dbID),
					checkSetIDUnchanged("ardoq_component_set.test", "cache", &cacheID),
					checkParent("ardoq_component_set.test", "db", ""),
					checkParent("ardoq_component_set.test", "cache", "db"),
					resource.TestCheckResourceAttrPair("ardoq_reference_set.test", "references.app_db.source", "ardoq_component_set.test", "ids.cache"),
				),
			},
		},
	})
}

func TestAccArdoqComponentSet_uniqueByAndPrune(t *testing.T) {
	workspace, typeID := testAccSetEnv(t)
	field := os.Getenv("ARDOQ_TEST_CUSTOM_FIELD")
	if field == "" {
		t.Skip("ARDOQ_TEST_CUSTOM_FIELD must be set")
	}

	var existingID, victimID, victimChildID, bystanderID string
	createUnmanaged := func() {
		c := testAccClient()
		body := func(batchID, name, text, parent string) client.BatchCreate {
			b := map[string]interface{}{"rootWorkspace": workspace, "typeId": typeID, "name": name}
			if text != "" {
				b["customFields"] = map[string]interface{}{field: text}
			}
			if parent != "" {
				b["parent"] = parent
			}
			return client.BatchCreate{BatchID: batchID, Body: b}
		}
		resp, err := c.Batch(context.Background(), &client.BatchRequest{Components: &client.BatchOperations{Create: []client.BatchCreate{
			body("existing", "tf-acc-unmanaged-existing", "tf-acc-adopt", ""),
			body("victim", "tf-acc-unmanaged-victim", "tf-acc-prune", ""),
			body("child", "tf-acc-unmanaged-victim-child", "", "victim"),
			body("bystander", "tf-acc-unmanaged-bystander", "tf-acc-other", ""),
		}}})
		if err != nil {
			t.Fatalf("creating unmanaged components: %v", err)
		}
		for _, it := range resp.Components.Created {
			switch it.BatchID {
			case "existing":
				existingID = it.ID
			case "victim":
				victimID = it.ID
			case "child":
				victimChildID = it.ID
			case "bystander":
				bystanderID = it.ID
			}
		}
	}

	config := fmt.Sprintf(`
resource "ardoq_component_set" "test" {
  root_workspace = %[1]q
  unique_by      = ["name", "root_workspace"]

  components = {
    adopted = { name = "tf-acc-unmanaged-existing", type_id = %[2]q, description = "adopted by the set" }
    kept    = { name = "tf-acc-set-kept",    type_id = %[2]q, custom_fields = jsonencode({ %[3]s = "tf-acc-prune" }) }
  }

  prune = {
    enabled            = true
    custom_field       = %[3]q
    custom_field_value = "tf-acc-prune"
  }
}
`, workspace, typeID, field)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             cleanupWorkspace(workspace),
		Steps: []resource.TestStep{
			{
				PreConfig: createUnmanaged,
				Config:    config,
				Check: resource.ComposeTestCheckFunc(
					// Adoption: the existing component was taken over, not duplicated.
					func(s *terraform.State) error {
						id, err := setID(s, "ardoq_component_set.test", "adopted")
						if err != nil {
							return err
						}
						if id != existingID {
							return fmt.Errorf("adopted id %s, want existing %s", id, existingID)
						}
						return nil
					},
					// The plan listed the matched component and its child.
					resource.TestCheckResourceAttr("ardoq_component_set.test", "pending_prune.#", "2"),
					checkGone(&victimID),
					checkGone(&victimChildID),
					checkExists(&bystanderID),
					func(s *terraform.State) error {
						id, err := setID(s, "ardoq_component_set.test", "kept")
						if err != nil {
							return err
						}
						return checkExists(&id)(s)
					},
				),
			},
		},
	})
}
