package provider

import (
	webclient "axual-webclient"
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ datasource.DataSource = &dataClassificationLevelDataSource{}

// dataClassificationLevelDataSource finds a confidentiality or an integrity level of the tenant by name.
type dataClassificationLevelDataSource struct {
	provider AxualProvider
	// kind is "confidentiality" or "integrity", path is the Platform Manager path of the list.
	kind string
	path string
}

type dataClassificationLevelData struct {
	Name        types.String `tfsdk:"name"`
	Id          types.String `tfsdk:"id"`
	Description types.String `tfsdk:"description"`
	Color       types.String `tfsdk:"color"`
}

func NewConfidentialityLevelDataSource(provider AxualProvider) datasource.DataSource {
	return &dataClassificationLevelDataSource{provider: provider, kind: "confidentiality", path: webclient.ConfidentialitiesPath}
}

func NewIntegrityLevelDataSource(provider AxualProvider) datasource.DataSource {
	return &dataClassificationLevelDataSource{provider: provider, kind: "integrity", path: webclient.IntegritiesPath}
}

func (d *dataClassificationLevelDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.kind + "_level"
}

func (d *dataClassificationLevelDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: fmt.Sprintf("A %[1]s level of the tenant, found by its name. Use its `id` as `%[1]s` of an `axual_topic`. "+
			"A Tenant Admin defines the levels in the Self-Service UI, and they are used when the tenant has data classification on. "+
			"Read more: https://docs.axual.io/axual/2026.1/self-service/topic-management.html", d.kind),
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				MarkdownDescription: fmt.Sprintf("The name of the %s level, as shown in the Self-Service UI. "+
					"Platform Manager stores it in lowercase, so the name is matched without regard to case.", d.kind),
				Required: true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: fmt.Sprintf("The ID of the %s level.", d.kind),
				Computed:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "The description of the level. `null` when it has none.",
				Computed:            true,
			},
			"color": schema.StringAttribute{
				MarkdownDescription: "The color of the level in the Self-Service UI, for example `#ff0000`. `null` when it has none.",
				Computed:            true,
			},
		},
	}
}

func (d *dataClassificationLevelDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data dataClassificationLevelData
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	level, err := d.provider.client.FindDataClassificationLevel(d.path, data.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read the %s levels, got error: %s", d.kind, err))
		return
	}
	if level == nil {
		addNotFoundError(&resp.Diagnostics, fmt.Sprintf("%s level", d.kind), "name", data.Name.ValueString())
		return
	}

	data.Id = types.StringValue(level.Uid)
	data.Description = stringOrNull(level.Description)
	data.Color = stringOrNull(level.Color)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
