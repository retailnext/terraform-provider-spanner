// Copyright RetailNext, Inc. 2026

package provider

import (
	"context"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tableGrantsSchemaResponse returns spanner_table_grants' schema.
func tableGrantsSchemaResponse(t *testing.T) fwresource.SchemaResponse {
	t.Helper()
	var resp fwresource.SchemaResponse
	(&tableGrantsResource{}).Schema(context.Background(), fwresource.SchemaRequest{}, &resp)
	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
	return resp
}

// grantMap builds the grants map attribute holding grants.
func grantMap(t *testing.T, grants map[string][]string) types.Map {
	t.Helper()
	m, diags := types.MapValueFrom(context.Background(), grantsElementType, grants)
	require.False(t, diags.HasError(), diags)
	return m
}

// tableGrantsPlan encodes model as a plan for spanner_table_grants' schema.
func tableGrantsPlan(t *testing.T, model tableGrantsResourceModel) tfsdk.Plan {
	t.Helper()
	ctx := context.Background()
	s := tableGrantsSchemaResponse(t).Schema
	if model.Grants.ElementType(ctx) == nil {
		model.Grants = types.MapNull(grantsElementType)
	}
	if model.ColumnLevelGrants.ElementType(ctx) == nil {
		model.ColumnLevelGrants = types.SetNull(types.StringType)
	}
	plan := tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	diags := plan.Set(ctx, &model)
	require.False(t, diags.HasError(), diags)
	return plan
}

// The model's struct tags must match the schema's attribute names,
// or every plan/state read fails at runtime.
func TestTableGrantsModelRoundTripsThroughSchema(t *testing.T) {
	want := tableGrantsResourceModel{
		ID:     types.StringValue("my_schema.orders"),
		Table:  types.StringValue("orders"),
		Schema: types.StringValue("my_schema"),
		Grants: grantMap(t, map[string][]string{"reader": {"SELECT"}, "writer": {"INSERT", "UPDATE"}}),
		ColumnLevelGrants: types.SetValueMust(types.StringType, []attr.Value{
			types.StringValue("other:UPDATE(name)"),
		}),
	}
	plan := tableGrantsPlan(t, want)

	var got tableGrantsResourceModel
	diags := plan.Get(context.Background(), &got)
	require.False(t, diags.HasError(), diags)
	assert.Equal(t, want.ID, got.ID)
	assert.Equal(t, want.Table, got.Table)
	assert.Equal(t, want.Schema, got.Schema)
	assert.True(t, want.Grants.Equal(got.Grants), "grants: want %v, got %v", want.Grants, got.Grants)
	assert.Equal(t, want.ColumnLevelGrants, got.ColumnLevelGrants)
}

func TestTableGrantsExtractPlanData(t *testing.T) {
	plan := tableGrantsResourceModel{
		Table:  types.StringValue("orders"),
		Schema: types.StringValue("my_schema"),
		Grants: grantMap(t, map[string][]string{"reader": {"SELECT"}, "writer": {"INSERT", "UPDATE"}}),
	}

	id, bindings, diags := (&tableGrantsResource{}).extractPlanData(context.Background(), &plan)
	require.False(t, diags.HasError(), diags)
	assert.Equal(t, "my_schema.orders", id)
	require.Len(t, bindings, 2)
	got := map[string][]string{}
	for _, b := range bindings {
		require.NotNil(t, b)
		got[b.Role] = b.Privileges
	}
	assert.ElementsMatch(t, []string{"SELECT"}, got["reader"])
	assert.ElementsMatch(t, []string{"INSERT", "UPDATE"}, got["writer"])
}

func TestTableGrantsExtractPlanDataDefaultSchema(t *testing.T) {
	plan := tableGrantsResourceModel{
		Table:  types.StringValue("orders"),
		Schema: types.StringNull(),
		Grants: grantMap(t, map[string][]string{"reader": {"SELECT"}}),
	}

	id, _, diags := (&tableGrantsResource{}).extractPlanData(context.Background(), &plan)
	require.False(t, diags.HasError(), diags)
	assert.Equal(t, "orders", id)
}

func TestTableGrantsIdentifier(t *testing.T) {
	for _, tc := range []struct {
		name, table, schema, want, wantErr string
	}{
		{name: "default schema", table: "orders", want: "orders"},
		{name: "named schema", table: "orders", schema: "my_schema", want: "my_schema.orders"},
		{name: "schema prefix in table", table: "my_schema.orders", wantErr: "must not contain a schema prefix"},
		{name: "invalid table name", table: "bad-table", wantErr: "invalid resource identifier"},
		{name: "invalid schema name", table: "orders", schema: "bad schema", wantErr: "invalid schema identifier"},
		{name: "empty table", table: "", wantErr: "invalid resource identifier"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tableGrantsIdentifier(tc.table, tc.schema)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// A table in the default schema must import with a null schema, matching a
// configuration that omits it - an empty string would differ from null and
// force replacement on the first plan.
func TestTableGrantsFromImportID(t *testing.T) {
	tg, err := tableGrantsFromImportID("orders")
	require.NoError(t, err)
	assert.Equal(t, types.StringValue("orders"), tg.ID)
	assert.Equal(t, types.StringValue("orders"), tg.Table)
	assert.True(t, tg.Schema.IsNull())

	tg, err = tableGrantsFromImportID("my_schema.orders")
	require.NoError(t, err)
	assert.Equal(t, types.StringValue("my_schema.orders"), tg.ID)
	assert.Equal(t, types.StringValue("orders"), tg.Table)
	assert.Equal(t, types.StringValue("my_schema"), tg.Schema)

	_, err = tableGrantsFromImportID("a.b.c")
	assert.Error(t, err)
}

func TestGrantPermissionMapToGrants(t *testing.T) {
	grants, diags := grantPermissionMapToGrants(context.Background(), map[string][]string{
		"writer": {"INSERT", "UPDATE"},
		"reader": {"SELECT"},
	})
	require.False(t, diags.HasError(), diags)
	want := grantMap(t, map[string][]string{"reader": {"SELECT"}, "writer": {"INSERT", "UPDATE"}})
	assert.True(t, want.Equal(grants), "want %v, got %v", want, grants)

	grants, diags = grantPermissionMapToGrants(context.Background(), map[string][]string{})
	require.False(t, diags.HasError(), diags)
	assert.False(t, grants.IsNull())
	assert.False(t, grants.IsUnknown())
	assert.Empty(t, grants.Elements())
}

func TestColumnLevelGrantsToSet(t *testing.T) {
	ctx := context.Background()
	got, diags := columnLevelGrantsToSet(ctx, map[string]map[string][]string{
		"writer": {"UPDATE": {"name", "id"}, "INSERT": {"name"}},
		"reader": {"SELECT": {"name"}},
	})
	require.False(t, diags.HasError(), diags)
	var elems []string
	require.False(t, got.ElementsAs(ctx, &elems, false).HasError())
	// Columns are sorted, so the same grant always formats the same way.
	assert.ElementsMatch(t, []string{"reader:SELECT(name)", "writer:INSERT(name)", "writer:UPDATE(id,name)"}, elems)

	// No column-level grants is an empty set, not null, so it matches the
	// always-empty plan.
	got, diags = columnLevelGrantsToSet(ctx, map[string]map[string][]string{})
	require.False(t, diags.HasError(), diags)
	assert.False(t, got.IsNull())
	assert.Empty(t, got.Elements())
}

func TestEmptySetPlanModifier(t *testing.T) {
	ctx := context.Background()
	s := tableGrantsSchemaResponse(t).Schema
	objType := s.Type().TerraformType(ctx)
	nonEmpty := types.SetValueMust(types.StringType, []attr.Value{types.StringValue("reader:SELECT(name)")})

	// Create/update: whatever the state holds, the plan is empty.
	resp := &planmodifier.SetResponse{PlanValue: types.SetUnknown(types.StringType)}
	emptySetPlanModifier{}.PlanModifySet(ctx, planmodifier.SetRequest{
		Plan:       tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(objType, tftypes.UnknownValue)},
		StateValue: nonEmpty,
		PlanValue:  types.SetUnknown(types.StringType),
	}, resp)
	assert.Equal(t, types.SetValueMust(types.StringType, []attr.Value{}), resp.PlanValue)

	// Destroy: the plan is left alone.
	resp = &planmodifier.SetResponse{PlanValue: types.SetNull(types.StringType)}
	emptySetPlanModifier{}.PlanModifySet(ctx, planmodifier.SetRequest{
		Plan:       tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(objType, nil)},
		StateValue: nonEmpty,
		PlanValue:  types.SetNull(types.StringType),
	}, resp)
	assert.True(t, resp.PlanValue.IsNull())
}

// grantsElementType is written out by hand, so it must be kept in step with
// the grants attribute in the schema.
func TestGrantsElementTypeMatchesSchema(t *testing.T) {
	grantsType, ok := tableGrantsSchemaResponse(t).Schema.Attributes["grants"].GetType().(types.MapType)
	require.True(t, ok, "grants should be a map")
	assert.True(t, grantsElementType.Equal(grantsType.ElemType), "schema element type: %v", grantsType.ElemType)
}

// An empty grants map is valid: it declares that the table has no grants.
// Terraform runs the schema's validators itself, so they're run here directly.
func TestGrantsValidatorsAcceptEmptyMap(t *testing.T) {
	ctx := context.Background()
	grants, ok := tableGrantsSchemaResponse(t).Schema.Attributes["grants"].(schema.MapAttribute)
	require.True(t, ok, "grants should be a MapAttribute")
	for _, v := range grants.Validators {
		var resp validator.MapResponse
		v.ValidateMap(ctx, validator.MapRequest{
			Path:        path.Root("grants"),
			ConfigValue: grantMap(t, map[string][]string{}),
		}, &resp)
		assert.False(t, resp.Diagnostics.HasError(), "%s: %v", v.Description(ctx), resp.Diagnostics)
	}
}

func TestRoleNameValidator(t *testing.T) {
	ctx := context.Background()
	validate := func(value types.String) bool {
		var resp validator.StringResponse
		roleNameValidator{}.ValidateString(ctx, validator.StringRequest{Path: path.Root("grants"), ConfigValue: value}, &resp)
		return resp.Diagnostics.HasError()
	}

	assert.False(t, validate(types.StringValue("reader_1")))
	assert.True(t, validate(types.StringValue("bad-role")))
	assert.True(t, validate(types.StringValue("")))
	assert.False(t, validate(types.StringUnknown()))
	assert.False(t, validate(types.StringNull()))
}

func TestTableGrantsValidateConfig(t *testing.T) {
	validate := func(model tableGrantsResourceModel) *fwresource.ValidateConfigResponse {
		plan := tableGrantsPlan(t, model)
		resp := &fwresource.ValidateConfigResponse{}
		(&tableGrantsResource{}).ValidateConfig(context.Background(),
			fwresource.ValidateConfigRequest{Config: tfsdk.Config(plan)}, resp)
		return resp
	}
	grants := grantMap(t, map[string][]string{"reader": {"SELECT"}})

	resp := validate(tableGrantsResourceModel{
		ID: types.StringUnknown(), Table: types.StringValue("orders"), Schema: types.StringNull(), Grants: grants,
	})
	assert.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

	resp = validate(tableGrantsResourceModel{
		ID: types.StringUnknown(), Table: types.StringValue("my_schema.orders"), Schema: types.StringNull(), Grants: grants,
	})
	assert.True(t, resp.Diagnostics.HasError())

	// An unknown table name (e.g. another resource's output) can't be checked yet.
	resp = validate(tableGrantsResourceModel{
		ID: types.StringUnknown(), Table: types.StringUnknown(), Schema: types.StringNull(), Grants: grants,
	})
	assert.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

	// Grants from another resource's output can be unknown at validation; the
	// table name is still checked.
	unknownGrants := types.MapUnknown(grantsElementType)
	resp = validate(tableGrantsResourceModel{
		ID: types.StringUnknown(), Table: types.StringValue("orders"), Schema: types.StringNull(), Grants: unknownGrants,
	})
	assert.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
	resp = validate(tableGrantsResourceModel{
		ID: types.StringUnknown(), Table: types.StringValue("my_schema.orders"), Schema: types.StringNull(), Grants: unknownGrants,
	})
	assert.True(t, resp.Diagnostics.HasError())
}

// tableGrantsTestProviderConfig is a provider block for plan-time validation
// tests; it's never used to reach a real database.
const tableGrantsTestProviderConfig = `
provider "spanner" {
  project  = "test-project"
  instance = "test-instance"
  database = "test-db"
}
`

// Plan-time validation errors surface through Terraform itself. These steps
// only assert errors, so they don't need working credentials.
func TestAccTableGrantsResourceValidateConfigInvalidGrants(t *testing.T) {
	for _, tc := range []struct {
		name, grants, wantErr string
	}{
		{name: "invalid role name", grants: `{ "bad-role" = ["SELECT"] }`, wantErr: `Invalid Role Name`},
		{name: "role without privileges", grants: `{ reader = [] }`, wantErr: `set must contain at least 1 elements`},
		{name: "null privileges", grants: `{ reader = null }`, wantErr: `Null Map Value`},
		{name: "lowercase privilege", grants: `{ reader = ["select"] }`, wantErr: `value must be one of`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config: tableGrantsTestProviderConfig + `
resource "spanner_table_grants" "test" {
  table  = "orders"
  grants = ` + tc.grants + `
}
`,
					ExpectError: regexp.MustCompile(tc.wantErr),
				}},
			})
		})
	}
}

func TestAccTableGrantsResourceValidateConfigInvalidTable(t *testing.T) {
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: tableGrantsTestProviderConfig + `
resource "spanner_table_grants" "test" {
  table  = "my_schema.orders"
  grants = { reader = ["SELECT"] }
}
`,
			ExpectError: regexp.MustCompile(`Invalid Table Identifier`),
		}},
	})
}
