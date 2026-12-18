package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	rschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

// ardoq_reference_set manages many references with a single transactional
// Batch API request per apply, keyed by user-chosen keys.

var (
	_ resource.Resource                   = &referenceSetResource{}
	_ resource.ResourceWithConfigure      = &referenceSetResource{}
	_ resource.ResourceWithModifyPlan     = &referenceSetResource{}
	_ resource.ResourceWithValidateConfig = &referenceSetResource{}
)

func NewReferenceSetResource() resource.Resource { return &referenceSetResource{} }

type referenceSetResource struct{ client *client.Client }

type referenceSetModel struct {
	ID              types.String `tfsdk:"id"`
	References      types.Map    `tfsdk:"references"`
	IDs             types.Map    `tfsdk:"ids"`
	UniqueBy        types.List   `tfsdk:"unique_by"`
	DeleteOnDestroy types.Bool   `tfsdk:"delete_on_destroy"`
}

type referenceItem struct {
	Source       types.String `tfsdk:"source"`
	Target       types.String `tfsdk:"target"`
	Type         types.Int64  `tfsdk:"type"`
	DisplayText  types.String `tfsdk:"display_text"`
	Description  types.String `tfsdk:"description"`
	CustomFields types.String `tfsdk:"custom_fields"`
}

var referenceItemAttrTypes = map[string]attr.Type{
	"source": types.StringType, "target": types.StringType, "type": types.Int64Type,
	"display_text": types.StringType, "description": types.StringType, "custom_fields": types.StringType,
}

const referencesPath = "/api/v2/references"

func (r *referenceSetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_reference_set"
}

func (r *referenceSetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = rschema.Schema{
		MarkdownDescription: "Manages many references in a single transactional Ardoq Batch API request per apply. " +
			"References are keyed by your own keys. References deleted in Ardoq (for example because a source or target " +
			"component was deleted) are re-created. Import is not supported.",
		Attributes: map[string]rschema.Attribute{
			"id": rschema.StringAttribute{
				Computed: true, MarkdownDescription: "Identifier of this set (not an Ardoq id).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"references": rschema.MapNestedAttribute{
				Required:            true,
				MarkdownDescription: "References keyed by a stable key of your choice.",
				NestedObject: rschema.NestedAttributeObject{Attributes: map[string]rschema.Attribute{
					"source": rschema.StringAttribute{Required: true, MarkdownDescription: "Source component OID. Can change in place."},
					"target": rschema.StringAttribute{Required: true, MarkdownDescription: "Target component OID. Can change in place."},
					"type":   rschema.Int64Attribute{Required: true, MarkdownDescription: "Reference type. Changing it deletes and re-creates the reference."},
					"display_text": rschema.StringAttribute{Optional: true,
						MarkdownDescription: "Display label. The Ardoq API cannot clear it: when unset, the value in Ardoq is not managed."},
					"description":   rschema.StringAttribute{Optional: true, MarkdownDescription: "Removing it clears the value in Ardoq."},
					"custom_fields": rschema.StringAttribute{Optional: true, MarkdownDescription: "Managed custom fields as a JSON object. Keys removed from configuration are cleared in Ardoq."},
				}},
			},
			"ids": rschema.MapAttribute{
				Computed: true, ElementType: types.StringType,
				MarkdownDescription: "Ardoq OID of each reference, by key.",
			},
			"unique_by": rschema.ListAttribute{
				Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Create-or-adopt for new keys: `[\"source\", \"type\"]`, `[\"target\", \"type\"]`, " +
					"`[\"source\", \"target\", \"type\"]` or `[\"custom_fields.<field>\", \"source.root_workspace\"]`.",
			},
			"delete_on_destroy": rschema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Whether destroying the set deletes its references in Ardoq.",
			},
		},
	}
}

func (r *referenceSetResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c := configureClient(req, resp); c != nil {
		r.client = c
	}
}

func (m *referenceSetModel) items(ctx context.Context) (map[string]referenceItem, diag.Diagnostics) {
	out := map[string]referenceItem{}
	if m.References.IsNull() || m.References.IsUnknown() {
		return out, nil
	}
	diags := m.References.ElementsAs(ctx, &out, false)
	return out, diags
}

func (m *referenceSetModel) idMap() map[string]string {
	out := map[string]string{}
	if m.IDs.IsNull() || m.IDs.IsUnknown() {
		return out
	}
	for k, v := range m.IDs.Elements() {
		if s, ok := v.(types.String); ok && known(s) {
			out[k] = s.ValueString()
		}
	}
	return out
}

func (m *referenceSetModel) uniqueBy(ctx context.Context) ([]string, diag.Diagnostics) {
	if m.UniqueBy.IsNull() || m.UniqueBy.IsUnknown() {
		return nil, nil
	}
	var raw []string
	diags := m.UniqueBy.ElementsAs(ctx, &raw, false)
	if diags.HasError() || len(raw) == 0 {
		return nil, diags
	}
	api, _, err := normalizeUniqueBy("reference", raw)
	if err != nil {
		diags.AddAttributeError(path.Root("unique_by"), "Invalid unique_by", err.Error())
	}
	return api, diags
}

func (r *referenceSetResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m referenceSetModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, d := m.uniqueBy(ctx)
	resp.Diagnostics.Append(d...)
	items, d := m.items(ctx)
	resp.Diagnostics.Append(d...)
	for key, it := range items {
		p := path.Root("references").AtMapKey(key)
		for name, v := range map[string]types.String{"source": it.Source, "target": it.Target} {
			if known(v) && !oidRegex.MatchString(v.ValueString()) {
				resp.Diagnostics.AddAttributeError(p.AtName(name), "Invalid OID", name+" must be a valid Ardoq OID (24 hex chars)")
			}
		}
		if known(it.CustomFields) {
			if _, err := parseJSONObject(it.CustomFields.ValueString()); err != nil {
				resp.Diagnostics.AddAttributeError(p.AtName("custom_fields"), "Invalid JSON", err.Error())
			}
		}
	}
}

func (r *referenceSetResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan, state referenceSetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.References.IsUnknown() {
		plan.IDs = types.MapUnknown(types.StringType)
		resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
		return
	}
	planItems, d := plan.items(ctx)
	resp.Diagnostics.Append(d...)
	stateItems, _ := state.items(ctx)
	stateIDs := state.idMap()
	idVals := map[string]attr.Value{}
	for key, it := range planItems {
		old, inState := stateItems[key]
		id, hasID := stateIDs[key]
		// The id is only certain if source and target stay the same: a
		// changed or unknown endpoint may mean the old component is deleted
		// in this apply, and Ardoq deletes its references with it, so the
		// reference is re-created with a new id.
		if inState && hasID && known(it.Type) && it.Type.ValueInt64() == old.Type.ValueInt64() &&
			known(it.Source) && it.Source.ValueString() == old.Source.ValueString() &&
			known(it.Target) && it.Target.ValueString() == old.Target.ValueString() {
			idVals[key] = types.StringValue(id)
		} else {
			idVals[key] = types.StringUnknown()
		}
	}
	plan.IDs = types.MapValueMust(types.StringType, idVals)

	// Preview which new keys adopt an existing reference. Keys with unknown
	// endpoints (for example components created in this apply) are skipped.
	if uniqueBy, d := plan.uniqueBy(ctx); !d.HasError() && len(uniqueBy) > 0 {
		bodies := map[string]map[string]interface{}{}
		for key, it := range planItems {
			old, inState := stateItems[key]
			_, hasID := stateIDs[key]
			isNew := !inState || !hasID || (known(it.Type) && it.Type.ValueInt64() != old.Type.ValueInt64())
			if !isNew || !known(it.Source) || !known(it.Target) || !known(it.Type) || it.CustomFields.IsUnknown() {
				continue
			}
			if b, err := referenceCreateBody(it); err == nil {
				bodies[key] = b
			}
		}
		warnAdoptions(ctx, r.client, "reference", uniqueBy, bodies, &resp.Diagnostics)
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

func referenceCreateBody(it referenceItem) (map[string]interface{}, error) {
	body := map[string]interface{}{
		"source": it.Source.ValueString(),
		"target": it.Target.ValueString(),
		"type":   it.Type.ValueInt64(),
	}
	putString(body, "displayText", it.DisplayText)
	putString(body, "description", it.Description)
	if known(it.CustomFields) {
		cf, err := parseJSONObject(it.CustomFields.ValueString())
		if err != nil {
			return nil, err
		}
		if len(cf) > 0 {
			body["customFields"] = cf
		}
	}
	return body, nil
}

func referenceUpdateBody(old, new referenceItem) (map[string]interface{}, error) {
	body := map[string]interface{}{}
	diffString(body, "source", old.Source, new.Source, true)
	diffString(body, "target", old.Target, new.Target, true)
	diffString(body, "displayText", old.DisplayText, new.DisplayText, true) // cannot be cleared
	diffString(body, "description", old.Description, new.Description, false)
	cf, changed, err := customFieldsDiff(old.CustomFields, new.CustomFields)
	if err != nil {
		return nil, err
	}
	if changed {
		body["customFields"] = cf
	}
	return body, nil
}

func (r *referenceSetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan referenceSetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = types.StringValue(randomID())
	versions := r.apply(ctx, &plan, nil, map[string]int64{}, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(setVersions(ctx, resp.Private, versions)...)
}

func (r *referenceSetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state referenceSetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = state.ID
	versions := r.apply(ctx, &plan, &state, getVersions(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	resp.Diagnostics.Append(setVersions(ctx, resp.Private, versions)...)
}

func (r *referenceSetResource) apply(ctx context.Context, plan, state *referenceSetModel, versions map[string]int64, diags *diag.Diagnostics) map[string]int64 {
	planItems, d := plan.items(ctx)
	diags.Append(d...)
	var stateItems map[string]referenceItem
	stateIDs := map[string]string{}
	if state != nil {
		stateItems, _ = state.items(ctx)
		stateIDs = state.idMap()
	}
	uniqueBy, d := plan.uniqueBy(ctx)
	diags.Append(d...)
	if diags.HasError() {
		return nil
	}

	// References disappear when their source or target component is
	// deleted (possibly earlier in this apply): only keep ids that exist.
	existing, err := getMany(ctx, r.client, referencesPath, sortedValues(stateIDs))
	if err != nil {
		diags.AddError("Failed to read references", withHint(err))
		return nil
	}

	ids := map[string]string{}
	createKeys := map[string]bool{}
	var deletes []client.BatchDelete
	for key, oldID := range stateIDs {
		_, alive := existing[oldID]
		it, keep := planItems[key]
		switch {
		case !keep:
			if alive {
				deletes = append(deletes, client.BatchDelete{ID: oldID})
			}
		case !alive:
			createKeys[key] = true
		case it.Type.ValueInt64() != stateItems[key].Type.ValueInt64():
			deletes = append(deletes, client.BatchDelete{ID: oldID})
			createKeys[key] = true
		default:
			ids[key] = oldID
		}
	}
	for key := range planItems {
		if _, ok := ids[key]; !ok {
			createKeys[key] = true
		}
	}

	bodies := map[string]map[string]interface{}{}
	for key := range createKeys {
		b, err := referenceCreateBody(planItems[key])
		if err != nil {
			diags.AddAttributeError(path.Root("references").AtMapKey(key).AtName("custom_fields"), "Invalid custom_fields", err.Error())
			return nil
		}
		bodies[key] = b
	}

	adopted := map[string]adoption{}
	if len(uniqueBy) > 0 && len(bodies) > 0 {
		adopted, err = resolveUpserts(ctx, r.client, "reference", uniqueBy, bodies)
		if err != nil {
			diags.AddError("unique_by resolution failed", withHint(err))
			return nil
		}
		managed := map[string]string{}
		for k, id := range ids {
			managed[id] = k
		}
		adoptedIDs := []string{}
		for key, a := range adopted {
			if other, ok := managed[a.ID]; ok {
				diags.AddError("unique_by conflict", fmt.Sprintf("key %q matches reference %s, which this set already manages as %q. Give the two keys different unique_by values, or remove one of them.", key, a.ID, other))
				return nil
			}
			adoptedIDs = append(adoptedIDs, a.ID)
		}
		found, err := getMany(ctx, r.client, referencesPath, adoptedIDs)
		if err != nil {
			diags.AddError("Reading adopted references failed", withHint(err))
			return nil
		}
		for key, a := range adopted {
			if e, ok := found[a.ID]; ok && int64(intOrZero(e["type"])) != planItems[key].Type.ValueInt64() {
				diags.AddError("unique_by type mismatch", fmt.Sprintf("key %q matches reference %s of type %d, but type is %d. Ardoq cannot change a reference's type: set type to match, or change the unique_by values.",
					key, a.ID, intOrZero(e["type"]), planItems[key].Type.ValueInt64()))
				return nil
			}
			ids[key] = a.ID
			delete(createKeys, key)
		}
	}

	ops := &client.BatchOperations{Delete: deletes}
	idToKey := map[string]string{}
	for _, key := range sortedKeys(planItems) {
		it := planItems[key]
		switch {
		case createKeys[key]:
			ops.Create = append(ops.Create, client.BatchCreate{BatchID: key, Body: bodies[key]})
		case adopted[key].ID != "":
			body := bodies[key]
			delete(body, "type")
			ops.Update = append(ops.Update, client.BatchUpdate{ID: ids[key], IfVersionMatch: client.IfVersionMatchLatest, Body: body})
			idToKey[ids[key]] = key
		default:
			body, err := referenceUpdateBody(stateItems[key], it)
			if err != nil {
				diags.AddAttributeError(path.Root("references").AtMapKey(key).AtName("custom_fields"), "Invalid custom_fields", err.Error())
				return nil
			}
			if len(body) > 0 {
				ops.Update = append(ops.Update, client.BatchUpdate{ID: ids[key], IfVersionMatch: ifVersionMatchFor(r.client, versions, key), Body: body})
				idToKey[ids[key]] = key
			}
		}
	}

	newVersions := map[string]int64{}
	for k, v := range versions {
		if _, ok := ids[k]; ok {
			newVersions[k] = v
		}
	}
	if len(ops.Create)+len(ops.Update)+len(ops.Delete) > 0 {
		resp, err := r.client.Batch(ctx, &client.BatchRequest{Options: &client.BatchOptions{RespondWithEntities: true}, References: ops})
		if err != nil {
			diags.AddError("Ardoq batch request failed", batchFailureDetail(err))
			return nil
		}
		gotIDs, gotVersions := batchResultIndex(resp.References, idToKey)
		for k, id := range gotIDs {
			ids[k] = id
		}
		for k, v := range gotVersions {
			newVersions[k] = v
		}
	}
	idVals := map[string]attr.Value{}
	for key := range planItems {
		if ids[key] == "" {
			diags.AddError("Missing reference id", fmt.Sprintf("Ardoq's response did not contain an id for key %q. Run terraform plan to check the state; if this keeps happening, report it as a provider bug.", key))
			return nil
		}
		idVals[key] = types.StringValue(ids[key])
	}
	plan.IDs = types.MapValueMust(types.StringType, idVals)
	return newVersions
}

func (r *referenceSetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state referenceSetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	items, d := state.items(ctx)
	resp.Diagnostics.Append(d...)
	ids := state.idMap()
	found, err := getMany(ctx, r.client, referencesPath, sortedValues(ids))
	if err != nil {
		resp.Diagnostics.AddError("Failed to read references", withHint(err))
		return
	}
	versions := map[string]int64{}
	newItems := map[string]referenceItem{}
	newIDs := map[string]attr.Value{}
	for key, it := range items {
		e, ok := found[ids[key]]
		if !ok {
			continue // deleted outside Terraform (or with its component): re-created on apply
		}
		it.Source = types.StringValue(stringOrEmpty(e["source"]))
		it.Target = types.StringValue(stringOrEmpty(e["target"]))
		it.Type = types.Int64Value(int64(intOrZero(e["type"])))
		if !it.DisplayText.IsNull() {
			it.DisplayText = strFromServer(it.DisplayText, e["displayText"])
		}
		it.Description = strFromServer(it.Description, e["description"])
		it.CustomFields = customFieldsFromServer(it.CustomFields, e["customFields"])
		newItems[key] = it
		newIDs[key] = types.StringValue(ids[key])
		if v, ok := versionOf(e); ok {
			versions[key] = v
		}
	}
	m, d := types.MapValueFrom(ctx, types.ObjectType{AttrTypes: referenceItemAttrTypes}, newItems)
	resp.Diagnostics.Append(d...)
	state.References = m
	state.IDs = types.MapValueMust(types.StringType, newIDs)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	resp.Diagnostics.Append(setVersions(ctx, resp.Private, versions)...)
}

func (r *referenceSetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state referenceSetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !state.DeleteOnDestroy.IsNull() && !state.DeleteOnDestroy.ValueBool() {
		resp.Diagnostics.AddWarning("References kept in Ardoq", "delete_on_destroy is false: the set was removed from state only.")
		return
	}
	ids := state.idMap()
	found, err := getMany(ctx, r.client, referencesPath, sortedValues(ids))
	if err != nil {
		resp.Diagnostics.AddError("Failed to read references", withHint(err))
		return
	}
	ops := &client.BatchOperations{}
	for _, key := range sortedKeys(ids) {
		if _, ok := found[ids[key]]; ok {
			ops.Delete = append(ops.Delete, client.BatchDelete{ID: ids[key]})
		}
	}
	if len(ops.Delete) == 0 {
		return
	}
	if _, err := r.client.Batch(ctx, &client.BatchRequest{References: ops}); err != nil {
		resp.Diagnostics.AddError("Ardoq batch delete failed", withHint(err))
	}
}

func sortedValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, k := range sortedKeys(m) {
		out = append(out, m[k])
	}
	return out
}
