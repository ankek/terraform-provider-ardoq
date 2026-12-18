package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

// createUnmanagedReference creates two components and a type-2 reference
// between them outside Terraform, in one batch. The components are named
// tf-acc-unmanaged-* so cleanupWorkspace removes them (and, by cascade, the
// reference) without reporting them as leftovers of managed resources.
func createUnmanagedReference(t *testing.T, workspace, typeID, prefix string) (sourceID, targetID, refID string) {
	t.Helper()
	c := testAccClient()
	comp := func(batchID string) client.BatchCreate {
		return client.BatchCreate{BatchID: batchID, Body: map[string]interface{}{
			"rootWorkspace": workspace, "typeId": typeID, "name": "tf-acc-unmanaged-" + prefix + "-" + batchID,
		}}
	}
	resp, err := c.Batch(context.Background(), &client.BatchRequest{
		Components: &client.BatchOperations{Create: []client.BatchCreate{comp("src"), comp("tgt")}},
		References: &client.BatchOperations{Create: []client.BatchCreate{{
			BatchID: "ref",
			Body:    map[string]interface{}{"source": "src", "target": "tgt", "type": 2},
		}}},
	})
	if err != nil {
		t.Fatalf("creating unmanaged components and reference: %v", err)
	}
	for _, it := range resp.Components.Created {
		switch it.BatchID {
		case "src":
			sourceID = it.ID
		case "tgt":
			targetID = it.ID
		}
	}
	for _, it := range resp.References.Created {
		if it.BatchID == "ref" {
			refID = it.ID
		}
	}
	if len(resp.References.Created) == 1 && refID == "" {
		refID = resp.References.Created[0].ID
	}
	// Safety net if the test aborts before CheckDestroy runs. Deleting the
	// components cascades to the reference; 404s are ignored.
	t.Cleanup(func() {
		for _, id := range []string{sourceID, targetID} {
			if id != "" {
				_ = c.DeleteEntity(context.Background(), "/api/v2/components", id)
			}
		}
	})
	if sourceID == "" || targetID == "" || refID == "" {
		t.Fatalf("batch response missing ids: source=%q target=%q reference=%q", sourceID, targetID, refID)
	}
	return
}

func referenceByID(id string) (map[string]interface{}, error) {
	return testAccClient().GetEntity(context.Background(), "/api/v2/references", id)
}

func checkReferenceGone(id string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		_, err := referenceByID(id)
		if apiErr, ok := err.(*client.APIError); ok && apiErr.StatusCode == 404 {
			return nil
		}
		return fmt.Errorf("reference %s should have been deleted (err=%v)", id, err)
	}
}

func TestAccArdoqReference_uniqueByAdopt(t *testing.T) {
	workspace, typeID := testAccSetEnv(t)
	sourceID, targetID, refID := createUnmanagedReference(t, workspace, typeID, "ref")

	config := fmt.Sprintf(`
resource "ardoq_reference" "adopted" {
  source       = %q
  target       = %q
  type         = 2
  description  = "adopted via unique_by"
  unique_by    = ["source", "target", "type"]
}
`, sourceID, targetID)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeTestCheckFunc(
			// delete_on_destroy defaults to true: the adopted reference is deleted.
			checkReferenceGone(refID),
			cleanupWorkspace(workspace),
		),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("ardoq_reference.adopted", "id", refID),
					resource.TestCheckResourceAttr("ardoq_reference.adopted", "root_workspace", workspace),
					func(*terraform.State) error {
						e, err := referenceByID(refID)
						if err != nil {
							return err
						}
						if d := stringOrEmpty(e["description"]); d != "adopted via unique_by" {
							return fmt.Errorf("adopted reference description = %q", d)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestAccArdoqReferenceSet_uniqueByAdopt(t *testing.T) {
	workspace, typeID := testAccSetEnv(t)
	sourceID, targetID, refID := createUnmanagedReference(t, workspace, typeID, "refset")

	config := fmt.Sprintf(`
resource "ardoq_reference_set" "test" {
  unique_by         = ["source", "target", "type"]
  delete_on_destroy = false

  references = {
    adopted = { source = %q, target = %q, type = 2, description = "adopted by the set" }
  }
}
`, sourceID, targetID)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeTestCheckFunc(
			// delete_on_destroy = false: the reference survives destroy.
			func(*terraform.State) error {
				_, err := referenceByID(refID)
				if err != nil {
					return fmt.Errorf("reference %s should survive destroy with delete_on_destroy = false: %v", refID, err)
				}
				return nil
			},
			cleanupWorkspace(workspace),
		),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("ardoq_reference_set.test", "ids.adopted", refID),
					func(*terraform.State) error {
						e, err := referenceByID(refID)
						if err != nil {
							return err
						}
						if d := stringOrEmpty(e["description"]); d != "adopted by the set" {
							return fmt.Errorf("adopted reference description = %q", d)
						}
						return nil
					},
				),
			},
		},
	})
}
