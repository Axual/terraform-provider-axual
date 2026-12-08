package provider

import (
	webclient "axual-webclient"
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &schemaMaskedFieldsResource{}
var _ resource.ResourceWithImportState = &schemaMaskedFieldsResource{}
var _ resource.ResourceWithModifyPlan = &schemaMaskedFieldsResource{}

func NewSchemaMaskedFieldsResource(provider AxualProvider) resource.Resource {
	return &schemaMaskedFieldsResource{provider: provider}
}

type schemaMaskedFieldsResource struct {
	provider AxualProvider
}

type schemaMaskedFieldsResourceData struct {
	Schema types.String `tfsdk:"schema"`
	Fields types.Map    `tfsdk:"fields"`
}

func (r *schemaMaskedFieldsResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_schema_masked_fields"
}

func (r *schemaMaskedFieldsResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Sets the fields of a schema that are masked when a user browses a topic that uses the schema. " +
			"The fields are masked on every topic config with this schema, in every environment. Masking changes only what browsing shows, not the data in Kafka. " +
			"Use one `axual_schema_masked_fields` per schema: it owns all masked fields of the schema.",
		Attributes: map[string]schema.Attribute{
			"schema": schema.StringAttribute{
				MarkdownDescription: "ID of the schema, for example `axual_schema_version.example.schema_id`.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"fields": schema.MapNestedAttribute{
				MarkdownDescription: "Fields to mask. The map key is the field name, as Self-Service shows it. Each name must be a field of a version of the schema. " +
					"Set `{}` to mask no field.",
				Required:     true,
				NestedObject: maskedFieldsNestedObject(),
			},
		},
	}
}

func (r *schemaMaskedFieldsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data schemaMaskedFieldsResourceData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(&data, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *schemaMaskedFieldsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data schemaMaskedFieldsResourceData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.write(&data, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *schemaMaskedFieldsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data schemaMaskedFieldsResourceData
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fields, err := r.provider.client.GetSchemaFields(data.Schema.ValueString())
	if isGone(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading the masked fields of the schema", err.Error())
		return
	}
	data.Fields = maskedFieldsToMap(schemaMaskedFields(fields))
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *schemaMaskedFieldsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data schemaMaskedFieldsResourceData
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := ignoreGone(r.provider.client.SetSchemaMaskedFields(data.Schema.ValueString(), nil)); err != nil {
		resp.Diagnostics.AddError("Error removing the masked fields of the schema", err.Error())
	}
}

func (r *schemaMaskedFieldsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("schema"), req, resp)
}

// ModifyPlan checks new or changed fields against the fields of the schema, so a wrong name fails the plan
// and not the apply. It does not check while the schema ID is unknown: a new schema version may add the field.
func (r *schemaMaskedFieldsResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.provider.client == nil {
		return
	}
	var plan, state schemaMaskedFieldsResourceData
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if resp.Diagnostics.HasError() || plan.Schema.IsUnknown() || !fullyKnownMap(plan.Fields) || len(plan.Fields.Elements()) == 0 ||
		(plan.Schema.Equal(state.Schema) && plan.Fields.Equal(state.Fields)) {
		return
	}
	schemaFields, err := r.provider.client.GetSchemaFields(plan.Schema.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("schema"), "Reading the fields of the schema failed", err.Error())
		return
	}
	checkMaskedFieldsAgainstSchema(&resp.Diagnostics, path.Root("fields"), maskedFieldsFromMap(plan.Fields), schemaFields, noStrictCheck)
}

// write checks the planned names against the fields of the schema, stores them and reads them back.
func (r *schemaMaskedFieldsResource) write(data *schemaMaskedFieldsResourceData, diags *diag.Diagnostics) {
	schemaID := data.Schema.ValueString()
	planned := maskedFieldsFromMap(data.Fields)
	if len(planned) > 0 {
		schemaFields, err := r.provider.client.GetSchemaFields(schemaID)
		if err != nil {
			diags.AddError("Error reading the fields of the schema", err.Error())
			return
		}
		checkMaskedFieldsAgainstSchema(diags, path.Root("fields"), planned, schemaFields, noStrictCheck)
		if diags.HasError() {
			return
		}
	}
	if err := r.provider.client.SetSchemaMaskedFields(schemaID, planned); err != nil {
		diags.AddError("Error storing the masked fields of the schema", err.Error())
		return
	}
	fields, err := r.provider.client.GetSchemaFields(schemaID)
	if err != nil {
		diags.AddError("Error reading the masked fields of the schema", err.Error())
		return
	}
	data.Fields = maskedFieldsToMap(schemaMaskedFields(fields))
}

// schemaMaskedFields picks the masked fields from the answer of GET /schemas/{id}/fields.
func schemaMaskedFields(fields []webclient.SchemaField) []webclient.MaskedField {
	var out []webclient.MaskedField
	for _, f := range fields {
		if f.IsMasked {
			out = append(out, webclient.MaskedField{Name: f.Name, IsStrict: f.IsStrict})
		}
	}
	return out
}
