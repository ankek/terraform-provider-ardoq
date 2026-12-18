package provider

import (
	"context"
	"fmt"
	"maps"
	"sort"
	"strings"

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

// ardoq_component_set manages many components of one workspace with a
// single transactional Batch API request per apply, keyed by user-chosen
// keys (used as batchIds). Optionally prunes unmanaged components in a
// narrow scope.

var (
	_ resource.Resource                   = &componentSetResource{}
	_ resource.ResourceWithConfigure      = &componentSetResource{}
	_ resource.ResourceWithModifyPlan     = &componentSetResource{}
	_ resource.ResourceWithValidateConfig = &componentSetResource{}
)

func NewComponentSetResource() resource.Resource { return &componentSetResource{} }

type componentSetResource struct{ client *client.Client }

type componentSetModel struct {
	ID              types.String `tfsdk:"id"`
	RootWorkspace   types.String `tfsdk:"root_workspace"`
	Components      types.Map    `tfsdk:"components"`
	IDs             types.Map    `tfsdk:"ids"`
	UniqueBy        types.List   `tfsdk:"unique_by"`
	DeleteOnDestroy types.Bool   `tfsdk:"delete_on_destroy"`
	Prune           types.Object `tfsdk:"prune"`
	PendingPrune    types.List   `tfsdk:"pending_prune"`
}

type componentItem struct {
	Name         types.String `tfsdk:"name"`
	TypeID       types.String `tfsdk:"type_id"`
	Description  types.String `tfsdk:"description"`
	Parent       types.String `tfsdk:"parent"`
	ParentKey    types.String `tfsdk:"parent_key"`
	Color        types.String `tfsdk:"color"`
	Shape        types.String `tfsdk:"shape"`
	Icon         types.String `tfsdk:"icon"`
	Image        types.String `tfsdk:"image"`
	CustomFields types.String `tfsdk:"custom_fields"`
}

type pruneModel struct {
	Enabled          types.Bool   `tfsdk:"enabled"`
	TypeID           types.String `tfsdk:"type_id"`
	CustomField      types.String `tfsdk:"custom_field"`
	CustomFieldValue types.String `tfsdk:"custom_field_value"`
}

type pruneEntry struct {
	ID   types.String `tfsdk:"id"`
	Name types.String `tfsdk:"name"`
}

var (
	componentItemAttrTypes = map[string]attr.Type{
		"name": types.StringType, "type_id": types.StringType, "description": types.StringType,
		"parent": types.StringType, "parent_key": types.StringType, "color": types.StringType,
		"shape": types.StringType, "icon": types.StringType, "image": types.StringType,
		"custom_fields": types.StringType,
	}
	pruneEntryAttrTypes = map[string]attr.Type{"id": types.StringType, "name": types.StringType}
)

func (r *componentSetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_component_set"
}

func (r *componentSetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	str := func(desc string) rschema.StringAttribute {
		return rschema.StringAttribute{Optional: true, MarkdownDescription: desc}
	}
	resp.Schema = rschema.Schema{
		MarkdownDescription: "Manages many components of one workspace in a single transactional Ardoq Batch API " +
			"request per apply. Components are keyed by your own keys; use `ids[\"key\"]` to reference them. " +
			"Deleting a component in Ardoq also deletes its children and its references. Import is not supported.",
		Attributes: map[string]rschema.Attribute{
			"id": rschema.StringAttribute{
				Computed: true, MarkdownDescription: "Identifier of this set (not an Ardoq id).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"root_workspace": rschema.StringAttribute{
				Required: true, MarkdownDescription: "Workspace OID of all components. Changing it recreates the set.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"components": rschema.MapNestedAttribute{
				Required:            true,
				MarkdownDescription: "Components keyed by a stable key of your choice.",
				NestedObject: rschema.NestedAttributeObject{Attributes: map[string]rschema.Attribute{
					"name":          rschema.StringAttribute{Required: true, MarkdownDescription: "Component name."},
					"type_id":       rschema.StringAttribute{Required: true, MarkdownDescription: "Component type id. Changing it deletes and re-creates the component (new OID); managed children are re-parented in the same request."},
					"description":   str("Removing it clears the value in Ardoq."),
					"parent":        str("Parent component OID outside this set. Conflicts with `parent_key`."),
					"parent_key":    str("Key of the parent component in this set. Conflicts with `parent`."),
					"color":         str("Component color, overriding the default of the component type."),
					"shape":         str("Component shape, overriding the default of the component type."),
					"icon":          str("Component icon, overriding the default of the component type."),
					"image":         str("Component image, overriding the default of the component type."),
					"custom_fields": str("Managed custom fields as a JSON object (use `jsonencode`). Keys removed from configuration are cleared in Ardoq."),
				}},
			},
			"ids": rschema.MapAttribute{
				Computed: true, ElementType: types.StringType,
				MarkdownDescription: "Ardoq OID of each component, by key.",
			},
			"unique_by": rschema.ListAttribute{
				Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Create-or-adopt for new keys: `[\"name\", \"root_workspace\"]` or " +
					"`[\"custom_fields.<field>\", \"root_workspace\"]`. A new key matching exactly one existing component adopts it.",
			},
			"delete_on_destroy": rschema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Whether destroying the set deletes its components in Ardoq.",
			},
			"prune": rschema.SingleNestedAttribute{
				Optional: true,
				MarkdownDescription: "Delete components in `root_workspace` that match this scope but are not in `components`. " +
					"At least one of `type_id` or `custom_field` must be set; whole-workspace prune is not allowed. " +
					"The plan lists every component that will be deleted (including children, which Ardoq deletes with their parent) in `pending_prune`; " +
					"apply only deletes components that were listed in the plan.",
				Attributes: map[string]rschema.Attribute{
					"enabled":            rschema.BoolAttribute{Required: true, MarkdownDescription: "Must be `true` to prune."},
					"type_id":            str("Only prune components of this type."),
					"custom_field":       str("Only prune components whose custom field has `custom_field_value`."),
					"custom_field_value": str("Value of `custom_field` to match."),
				},
			},
			"pending_prune": rschema.ListNestedAttribute{
				Computed: true,
				MarkdownDescription: "When this attribute changes in a plan, it lists the components that apply will delete because of `prune` " +
					"(the plan also shows a warning). After apply it keeps listing the components deleted by the last prune.",
				NestedObject: rschema.NestedAttributeObject{Attributes: map[string]rschema.Attribute{
					"id":   rschema.StringAttribute{Computed: true, MarkdownDescription: "OID of the component."},
					"name": rschema.StringAttribute{Computed: true, MarkdownDescription: "Name of the component."},
				}},
			},
		},
	}
}

func (r *componentSetResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c := configureClient(req, resp); c != nil {
		r.client = c
	}
}

// --- model helpers ---

func (m *componentSetModel) items(ctx context.Context) (map[string]componentItem, diag.Diagnostics) {
	out := map[string]componentItem{}
	if m.Components.IsNull() || m.Components.IsUnknown() {
		return out, nil
	}
	diags := m.Components.ElementsAs(ctx, &out, false)
	return out, diags
}

func (m *componentSetModel) idMap(ctx context.Context) map[string]string {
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

func (m *componentSetModel) uniqueBy(ctx context.Context) ([]string, diag.Diagnostics) {
	if m.UniqueBy.IsNull() || m.UniqueBy.IsUnknown() {
		return nil, nil
	}
	var raw []string
	diags := m.UniqueBy.ElementsAs(ctx, &raw, false)
	if diags.HasError() || len(raw) == 0 {
		return nil, diags
	}
	api, _, err := normalizeUniqueBy("component", raw)
	if err != nil {
		diags.AddAttributeError(path.Root("unique_by"), "Invalid unique_by", err.Error())
	}
	return api, diags
}

func (m *componentSetModel) prune(ctx context.Context) (*pruneModel, diag.Diagnostics) {
	if m.Prune.IsNull() || m.Prune.IsUnknown() {
		return nil, nil
	}
	var p pruneModel
	diags := m.Prune.As(ctx, &p, objectAsOptions)
	if diags.HasError() || !p.Enabled.ValueBool() {
		return nil, diags
	}
	return &p, diags
}

func emptyPruneList() types.List {
	return types.ListValueMust(types.ObjectType{AttrTypes: pruneEntryAttrTypes}, []attr.Value{})
}

func pruneList(entries []pruneEntry) (types.List, diag.Diagnostics) {
	vals := make([]attr.Value, 0, len(entries))
	for _, e := range entries {
		vals = append(vals, types.ObjectValueMust(pruneEntryAttrTypes, map[string]attr.Value{"id": e.ID, "name": e.Name}))
	}
	return types.ListValue(types.ObjectType{AttrTypes: pruneEntryAttrTypes}, vals)
}

// --- validation ---

func (r *componentSetResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m componentSetModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(m.RootWorkspace) && !oidRegex.MatchString(m.RootWorkspace.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("root_workspace"), "Invalid OID", "root_workspace must be a valid Ardoq OID (24 hex chars)")
	}
	_, d := m.uniqueBy(ctx)
	resp.Diagnostics.Append(d...)

	if !m.Prune.IsNull() && !m.Prune.IsUnknown() {
		var p pruneModel
		resp.Diagnostics.Append(m.Prune.As(ctx, &p, objectAsOptions)...)
		hasType := known(p.TypeID) && p.TypeID.ValueString() != ""
		hasField := known(p.CustomField) && p.CustomField.ValueString() != ""
		if !p.TypeID.IsUnknown() && !p.CustomField.IsUnknown() && !hasType && !hasField {
			resp.Diagnostics.AddAttributeError(path.Root("prune"), "Prune scope too wide",
				"Set prune.type_id and/or prune.custom_field; pruning a whole workspace is not allowed.")
		}
		if hasField && p.CustomFieldValue.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("prune").AtName("custom_field_value"), "Missing value", "custom_field_value is required with custom_field.")
		}
	}

	items, d := m.items(ctx)
	resp.Diagnostics.Append(d...)
	for key, it := range items {
		p := path.Root("components").AtMapKey(key)
		if known(it.Parent) && it.Parent.ValueString() != "" {
			if known(it.ParentKey) && it.ParentKey.ValueString() != "" {
				resp.Diagnostics.AddAttributeError(p, "Conflicting parent", "Set either parent (an OID outside this set) or parent_key (a key in this set), not both.")
			}
			if !oidRegex.MatchString(it.Parent.ValueString()) {
				resp.Diagnostics.AddAttributeError(p.AtName("parent"), "Invalid OID", "parent must be a 24-character Ardoq OID. To point at a component in this set, use parent_key instead.")
			}
		}
		if known(it.ParentKey) && it.ParentKey.ValueString() != "" {
			pk := it.ParentKey.ValueString()
			if pk == key {
				resp.Diagnostics.AddAttributeError(p.AtName("parent_key"), "Invalid parent_key", "A component cannot be its own parent. Set parent_key to another key, or remove it.")
			} else if _, ok := items[pk]; !ok {
				resp.Diagnostics.AddAttributeError(p.AtName("parent_key"), "Unknown parent_key", fmt.Sprintf("There is no component with key %q in this set. Fix the key, or add that component to components.", pk))
			}
		}
		if known(it.CustomFields) {
			if _, err := parseJSONObject(it.CustomFields.ValueString()); err != nil {
				resp.Diagnostics.AddAttributeError(p.AtName("custom_fields"), "Invalid JSON", err.Error())
			}
		}
	}
	// Cycle detection over parent_key.
	for key := range items {
		seen := map[string]bool{key: true}
		cur := key
		for {
			it := items[cur]
			if !known(it.ParentKey) || it.ParentKey.ValueString() == "" {
				break
			}
			cur = it.ParentKey.ValueString()
			if _, ok := items[cur]; !ok {
				break
			}
			if seen[cur] {
				resp.Diagnostics.AddAttributeError(path.Root("components").AtMapKey(key).AtName("parent_key"), "Parent cycle", "parent_key values form a loop (for example a -> b -> a). Remove parent_key from one of them.")
				break
			}
			seen[cur] = true
		}
	}
}

// --- plan ---

func (r *componentSetResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return // destroy
	}
	var plan, state componentSetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	hasState := !req.State.Raw.IsNull()
	if hasState {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}

	planItems, d := plan.items(ctx)
	resp.Diagnostics.Append(d...)
	stateItems, _ := state.items(ctx)
	stateIDs := state.idMap(ctx)
	replacing := hasState && known(plan.RootWorkspace) && plan.RootWorkspace.ValueString() != state.RootWorkspace.ValueString()

	// ids: known for keys that keep their component, unknown for new or
	// re-created ones.
	if plan.Components.IsUnknown() {
		plan.IDs = types.MapUnknown(types.StringType)
	} else {
		idVals := map[string]attr.Value{}
		for key, it := range planItems {
			old, inState := stateItems[key]
			id, hasID := stateIDs[key]
			if !replacing && inState && hasID && known(it.TypeID) && it.TypeID.ValueString() == old.TypeID.ValueString() {
				idVals[key] = types.StringValue(id)
			} else {
				idVals[key] = types.StringUnknown()
			}
		}
		plan.IDs = types.MapValueMust(types.StringType, idVals)
	}

	// unique_by: every new item must carry the unique values.
	if uniqueBy, d := plan.uniqueBy(ctx); !d.HasError() && len(uniqueBy) > 0 {
		for _, f := range uniqueBy {
			if !strings.HasPrefix(f, "customFields.") {
				continue
			}
			field := strings.TrimPrefix(f, "customFields.")
			for key, it := range planItems {
				if _, existing := stateIDs[key]; existing || !known(it.CustomFields) {
					continue
				}
				cf, _ := parseJSONObject(it.CustomFields.ValueString())
				if _, ok := cf[field]; !ok {
					resp.Diagnostics.AddAttributeError(path.Root("components").AtMapKey(key).AtName("custom_fields"),
						"Missing unique_by field", fmt.Sprintf("unique_by uses custom field %q, which must be set in custom_fields", field))
				}
			}
		}
		// Preview which new keys adopt an existing component. Keys are new
		// when apply creates them: not in state, type changed, or the set
		// is being replaced. Keys with unknown values are skipped.
		if !resp.Diagnostics.HasError() && known(plan.RootWorkspace) {
			bodies := map[string]map[string]any{}
			for key, it := range planItems {
				_, inState := stateIDs[key]
				isNew := replacing || !inState || !hasState ||
					(known(it.TypeID) && it.TypeID.ValueString() != stateItems[key].TypeID.ValueString())
				if !isNew || !known(it.Name) || !known(it.TypeID) || it.CustomFields.IsUnknown() {
					continue
				}
				if b, err := componentCreateBody(plan.RootWorkspace.ValueString(), it); err == nil {
					bodies[key] = b
				}
			}
			warnAdoptions(ctx, r.client, "component", uniqueBy, bodies, &resp.Diagnostics)
		}
	}

	// pending_prune preview.
	p, d := plan.prune(ctx)
	resp.Diagnostics.Append(d...)
	switch {
	case p == nil:
		plan.PendingPrune = emptyPruneList()
	case r.client == nil || !known(plan.RootWorkspace) || replacing || pruneHasUnknown(p):
		plan.PendingPrune = types.ListUnknown(types.ObjectType{AttrTypes: pruneEntryAttrTypes})
	default:
		keep := []string{}
		for key := range planItems {
			if id, ok := stateIDs[key]; ok {
				keep = append(keep, id)
			}
		}
		entries, err := r.pruneCandidates(ctx, plan.RootWorkspace.ValueString(), p, keep)
		if err != nil {
			resp.Diagnostics.AddError("Failed to compute prune preview", withHint(err))
			return
		}
		if len(entries) == 0 && hasState && known(state.PendingPrune) {
			// Nothing new to prune: keep the previous value (the components
			// deleted by the last prune) so the plan stays empty.
			plan.PendingPrune = state.PendingPrune
			break
		}
		l, d := pruneList(entries)
		resp.Diagnostics.Append(d...)
		plan.PendingPrune = l
		if len(entries) > 0 {
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, fmt.Sprintf("%s (%s)", e.Name.ValueString(), e.ID.ValueString()))
			}
			resp.Diagnostics.AddWarning("prune will delete components",
				fmt.Sprintf("Applying this plan deletes %d component(s) in workspace %s that are not managed by this set:\n  %s",
					len(entries), plan.RootWorkspace.ValueString(), strings.Join(names, "\n  ")))
		}
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

func pruneHasUnknown(p *pruneModel) bool {
	return p.TypeID.IsUnknown() || p.CustomField.IsUnknown() || p.CustomFieldValue.IsUnknown()
}

// pruneCandidates returns the components a prune would delete: components
// matching the scope (resolved by a /batch/expand dry run that also updates
// every managed component, so the API protects them and their ancestors),
// plus all their descendants, which Ardoq deletes together with a parent.
func (r *componentSetResource) pruneCandidates(ctx context.Context, ws string, p *pruneModel, keepIDs []string) ([]pruneEntry, error) {
	all, err := r.client.ListEntities(ctx, "/api/v2/components", map[string]string{"rootWorkspace": ws})
	if err != nil {
		return nil, err
	}
	byID := map[string]map[string]any{}
	children := map[string][]string{}
	for _, e := range all {
		id := stringOrEmpty(e["_id"])
		byID[id] = e
		if parent := stringOrEmpty(e["parent"]); parent != "" {
			children[parent] = append(children[parent], id)
		}
	}
	keep := map[string]bool{}
	ops := &client.BatchOperations{}
	for _, id := range keepIDs {
		if _, exists := byID[id]; exists {
			keep[id] = true
			ops.Update = append(ops.Update, client.BatchUpdate{ID: id, IfVersionMatch: client.IfVersionMatchLatest, Body: map[string]any{}})
		}
	}
	match := map[string]any{"rootWorkspace": ws}
	if known(p.TypeID) && p.TypeID.ValueString() != "" {
		match["typeId"] = p.TypeID.ValueString()
	}
	if known(p.CustomField) && p.CustomField.ValueString() != "" {
		match["customFields"] = map[string]any{p.CustomField.ValueString(): p.CustomFieldValue.ValueString()}
	}
	if len(match) < 2 {
		return nil, fmt.Errorf("prune would cover the whole workspace, which is not allowed; set prune.type_id and/or prune.custom_field")
	}
	ops.Delete = []client.BatchDelete{{Match: match}}
	exp, err := r.client.BatchExpand(ctx, &client.BatchRequest{Components: ops})
	if err != nil {
		return nil, fmt.Errorf("/batch/expand: %w", err)
	}

	selected := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		if selected[id] {
			return
		}
		selected[id] = true
		for _, child := range children[id] {
			walk(child)
		}
	}
	if exp.Components != nil {
		for _, del := range exp.Components.Delete {
			if del.ID != "" {
				walk(del.ID)
			}
		}
	}
	for id := range keep {
		if selected[id] {
			return nil, fmt.Errorf("prune would delete component %s, which this set manages, because its parent matches the prune scope; narrow the prune scope or move the component to another parent", id)
		}
	}
	out := make([]pruneEntry, 0, len(selected))
	for id := range selected {
		out = append(out, pruneEntry{ID: types.StringValue(id), Name: types.StringValue(stringOrEmpty(byID[id]["name"]))})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name.ValueString() != out[j].Name.ValueString() {
			return out[i].Name.ValueString() < out[j].Name.ValueString()
		}
		return out[i].ID.ValueString() < out[j].ID.ValueString()
	})
	return out, nil
}

// --- apply ---

func componentCreateBody(ws string, it componentItem) (map[string]any, error) {
	body := map[string]any{"rootWorkspace": ws, "name": it.Name.ValueString(), "typeId": it.TypeID.ValueString()}
	putString(body, "description", it.Description)
	putString(body, "color", it.Color)
	putString(body, "shape", it.Shape)
	putString(body, "icon", it.Icon)
	putString(body, "image", it.Image)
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

func componentUpdateBody(old, new componentItem) (map[string]any, error) {
	body := map[string]any{}
	diffString(body, "name", old.Name, new.Name, false)
	diffString(body, "description", old.Description, new.Description, false)
	diffString(body, "color", old.Color, new.Color, false)
	diffString(body, "shape", old.Shape, new.Shape, false)
	diffString(body, "icon", old.Icon, new.Icon, false)
	diffString(body, "image", old.Image, new.Image, false)
	cf, changed, err := customFieldsDiff(old.CustomFields, new.CustomFields)
	if err != nil {
		return nil, err
	}
	if changed {
		body["customFields"] = cf
	}
	return body, nil
}

func (r *componentSetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan componentSetModel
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

func (r *componentSetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state componentSetModel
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

// apply computes the difference between state and plan and sends it as one
// transactional batch request. On success plan.IDs is fully known; the new
// entity versions are returned.
func (r *componentSetResource) apply(ctx context.Context, plan, state *componentSetModel, versions map[string]int64, diags *diag.Diagnostics) map[string]int64 {
	ws := plan.RootWorkspace.ValueString()
	planItems, d := plan.items(ctx)
	diags.Append(d...)
	var stateItems map[string]componentItem
	stateIDs := map[string]string{}
	if state != nil {
		stateItems, _ = state.items(ctx)
		stateIDs = state.idMap(ctx)
	}
	uniqueBy, d := plan.uniqueBy(ctx)
	diags.Append(d...)
	if diags.HasError() {
		return nil
	}

	// Classify keys.
	ids := map[string]string{}      // final key -> id (known after this apply)
	createKeys := map[string]bool{} // keys created in this request
	var deletes []client.BatchDelete
	for key, oldID := range stateIDs {
		it, keep := planItems[key]
		if !keep {
			deletes = append(deletes, client.BatchDelete{ID: oldID})
			continue
		}
		if it.TypeID.ValueString() != stateItems[key].TypeID.ValueString() {
			deletes = append(deletes, client.BatchDelete{ID: oldID}) // type cannot change: re-create
			createKeys[key] = true
			continue
		}
		ids[key] = oldID
	}
	for key := range planItems {
		if _, ok := ids[key]; !ok {
			createKeys[key] = true
		}
	}

	// Create bodies (parents resolved below).
	bodies := map[string]map[string]any{}
	for key := range createKeys {
		b, err := componentCreateBody(ws, planItems[key])
		if err != nil {
			diags.AddAttributeError(path.Root("components").AtMapKey(key).AtName("custom_fields"), "Invalid custom_fields", err.Error())
			return nil
		}
		bodies[key] = b
	}

	// Adoption of existing components for new keys.
	adopted := map[string]adoption{}
	if len(uniqueBy) > 0 && len(bodies) > 0 {
		var err error
		// Parents are left out while resolving: they may point to batchIds.
		adopted, err = resolveUpserts(ctx, r.client, "component", uniqueBy, bodies)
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
				diags.AddError("unique_by conflict", fmt.Sprintf("key %q matches component %s, which this set already manages as %q. Give the two keys different unique_by values, or remove one of them.", key, a.ID, other))
				return nil
			}
			adoptedIDs = append(adoptedIDs, a.ID)
		}
		existing, err := getMany(ctx, r.client, "/api/v2/components", adoptedIDs)
		if err != nil {
			diags.AddError("Reading adopted components failed", withHint(err))
			return nil
		}
		for key, a := range adopted {
			if e, ok := existing[a.ID]; ok && stringOrEmpty(e["typeId"]) != planItems[key].TypeID.ValueString() {
				diags.AddError("unique_by type mismatch", fmt.Sprintf("key %q matches component %s of type %s, but type_id is %s. Ardoq cannot change a component's type: set type_id to match, or change the unique_by value so it matches a different component.",
					key, a.ID, stringOrEmpty(e["typeId"]), planItems[key].TypeID.ValueString()))
				return nil
			}
			ids[key] = a.ID
			delete(createKeys, key)
		}
	}

	// parent reference for a key: a batchId for keys created in this
	// request, otherwise the OID.
	parentRef := func(it componentItem) any {
		if known(it.ParentKey) && it.ParentKey.ValueString() != "" {
			pk := it.ParentKey.ValueString()
			if createKeys[pk] {
				return pk
			}
			return ids[pk]
		}
		if known(it.Parent) && it.Parent.ValueString() != "" {
			return it.Parent.ValueString()
		}
		return nil
	}
	parentChanged := func(key string) bool {
		if stateItems == nil {
			return true
		}
		old, ok := stateItems[key]
		if !ok {
			return true
		}
		n := planItems[key]
		if n.Parent.ValueString() != old.Parent.ValueString() || n.ParentKey.ValueString() != old.ParentKey.ValueString() {
			return true
		}
		// Parent re-created in this request: must point at the new batchId,
		// otherwise Ardoq deletes this component with the old parent.
		return known(n.ParentKey) && createKeys[n.ParentKey.ValueString()]
	}

	ops := &client.BatchOperations{}
	idToKey := map[string]string{}
	for _, key := range sortedKeys(planItems) {
		it := planItems[key]
		switch {
		case createKeys[key]:
			body := bodies[key]
			if p := parentRef(it); p != nil {
				body["parent"] = p
			}
			ops.Create = append(ops.Create, client.BatchCreate{BatchID: key, Body: body})
		case adopted[key].ID != "":
			body := bodies[key]
			delete(body, "rootWorkspace")
			delete(body, "typeId")
			body["parent"] = parentRef(it)
			ops.Update = append(ops.Update, client.BatchUpdate{ID: ids[key], IfVersionMatch: client.IfVersionMatchLatest, Body: body})
			idToKey[ids[key]] = key
		default:
			body, err := componentUpdateBody(stateItems[key], it)
			if err != nil {
				diags.AddAttributeError(path.Root("components").AtMapKey(key).AtName("custom_fields"), "Invalid custom_fields", err.Error())
				return nil
			}
			if parentChanged(key) {
				body["parent"] = parentRef(it)
			}
			if len(body) > 0 {
				ops.Update = append(ops.Update, client.BatchUpdate{ID: ids[key], IfVersionMatch: ifVersionMatchFor(r.client, versions, key), Body: body})
				idToKey[ids[key]] = key
			}
		}
	}
	ops.Delete = deletes

	// Prune: delete only what the plan listed and still matches now.
	if p, d := plan.prune(ctx); p != nil && !d.HasError() && known(plan.PendingPrune) {
		var planned []pruneEntry
		diags.Append(plan.PendingPrune.ElementsAs(ctx, &planned, false)...)
		if len(planned) > 0 {
			keep := []string{}
			for _, id := range ids {
				keep = append(keep, id)
			}
			now, err := r.pruneCandidates(ctx, ws, p, keep)
			if err != nil {
				diags.AddError("Failed to compute prune deletions", withHint(err))
				return nil
			}
			current := map[string]bool{}
			for _, e := range now {
				current[e.ID.ValueString()] = true
			}
			for _, e := range planned {
				if current[e.ID.ValueString()] {
					ops.Delete = append(ops.Delete, client.BatchDelete{ID: e.ID.ValueString()})
				}
			}
		}
	}

	newVersions := map[string]int64{}
	for k, v := range versions {
		if _, ok := planItems[k]; ok && !createKeys[k] {
			newVersions[k] = v
		}
	}
	if len(ops.Create)+len(ops.Update)+len(ops.Delete) > 0 {
		resp, err := r.client.Batch(ctx, &client.BatchRequest{Options: &client.BatchOptions{RespondWithEntities: true}, Components: ops})
		if err != nil {
			diags.AddError("Ardoq batch request failed", batchFailureDetail(err))
			return nil
		}
		gotIDs, gotVersions := batchResultIndex(resp.Components, idToKey)
		maps.Copy(ids, gotIDs)
		maps.Copy(newVersions, gotVersions)
	}
	for key := range planItems {
		if ids[key] == "" {
			diags.AddError("Missing component id", fmt.Sprintf("Ardoq's response did not contain an id for key %q. Run terraform plan to check the state; if this keeps happening, report it as a provider bug.", key))
			return nil
		}
	}
	idVals := map[string]attr.Value{}
	for k, id := range ids {
		if _, ok := planItems[k]; ok {
			idVals[k] = types.StringValue(id)
		}
	}
	plan.IDs = types.MapValueMust(types.StringType, idVals)
	if plan.PendingPrune.IsUnknown() {
		plan.PendingPrune = emptyPruneList()
	}
	return newVersions
}

// --- read ---

func (r *componentSetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state componentSetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	items, d := state.items(ctx)
	resp.Diagnostics.Append(d...)
	ids := state.idMap(ctx)

	all, err := r.client.ListEntities(ctx, "/api/v2/components", map[string]string{"rootWorkspace": state.RootWorkspace.ValueString()})
	if err != nil {
		resp.Diagnostics.AddError("Failed to list components", withHint(err))
		return
	}
	byID := map[string]map[string]any{}
	for _, e := range all {
		byID[stringOrEmpty(e["_id"])] = e
	}
	keyByID := map[string]string{}
	for k, id := range ids {
		keyByID[id] = k
	}

	versions := map[string]int64{}
	newItems := map[string]componentItem{}
	newIDs := map[string]attr.Value{}
	for key, it := range items {
		id, ok := ids[key]
		e, exists := byID[id]
		if !ok || !exists {
			continue // deleted outside Terraform: will be re-created
		}
		it.Name = types.StringValue(stringOrEmpty(e["name"]))
		it.TypeID = types.StringValue(stringOrEmpty(e["typeId"]))
		it.Description = strFromServer(it.Description, e["description"])
		it.Color = strFromServer(it.Color, e["color"])
		it.Shape = strFromServer(it.Shape, e["shape"])
		it.Icon = strFromServer(it.Icon, e["icon"])
		it.Image = strFromServer(it.Image, e["image"])
		it.CustomFields = customFieldsFromServer(it.CustomFields, e["customFields"])
		parent := stringOrEmpty(e["parent"])
		switch {
		case parent == "":
			if it.Parent.ValueString() != "" {
				it.Parent = types.StringNull()
			}
			if it.ParentKey.ValueString() != "" {
				it.ParentKey = types.StringNull()
			}
		case it.ParentKey.ValueString() != "" && ids[it.ParentKey.ValueString()] == parent:
		case it.Parent.ValueString() == parent:
		case it.ParentKey.ValueString() != "" && keyByID[parent] != "":
			it.ParentKey = types.StringValue(keyByID[parent])
		default:
			it.Parent = types.StringValue(parent)
			it.ParentKey = types.StringNull()
		}
		newItems[key] = it
		newIDs[key] = types.StringValue(id)
		if v, ok := versionOf(e); ok {
			versions[key] = v
		}
	}
	m, d := types.MapValueFrom(ctx, types.ObjectType{AttrTypes: componentItemAttrTypes}, newItems)
	resp.Diagnostics.Append(d...)
	state.Components = m
	state.IDs = types.MapValueMust(types.StringType, newIDs)
	if state.PendingPrune.IsNull() || state.PendingPrune.IsUnknown() {
		state.PendingPrune = emptyPruneList()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	resp.Diagnostics.Append(setVersions(ctx, resp.Private, versions)...)
}

// --- delete ---

func (r *componentSetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state componentSetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !state.DeleteOnDestroy.IsNull() && !state.DeleteOnDestroy.ValueBool() {
		resp.Diagnostics.AddWarning("Components kept in Ardoq", "delete_on_destroy is false: the set was removed from state only.")
		return
	}
	ids := state.idMap(ctx)
	all, err := r.client.ListEntities(ctx, "/api/v2/components", map[string]string{"rootWorkspace": state.RootWorkspace.ValueString()})
	if err != nil {
		resp.Diagnostics.AddError("Failed to list components", withHint(err))
		return
	}
	exists := map[string]bool{}
	for _, e := range all {
		exists[stringOrEmpty(e["_id"])] = true
	}
	ops := &client.BatchOperations{}
	for _, key := range sortedKeys(ids) {
		if exists[ids[key]] {
			ops.Delete = append(ops.Delete, client.BatchDelete{ID: ids[key]})
		}
	}
	if len(ops.Delete) == 0 {
		return
	}
	if _, err := r.client.Batch(ctx, &client.BatchRequest{Components: ops}); err != nil {
		resp.Diagnostics.AddError("Ardoq batch delete failed", withHint(err))
	}
}
