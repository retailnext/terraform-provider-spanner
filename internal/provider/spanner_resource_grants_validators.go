// Copyright RetailNext, Inc. 2026

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/retailnext/terraform-provider-spanner/spanneracl"
)

// roleNameValidator rejects a string that isn't a valid database role name
// (spanneracl.ValidateRoleName), so a bad role reports at plan time instead of
// during apply. Used on the keys of the grants map. Unknown or null values are
// skipped.
type roleNameValidator struct{}

// Description returns a plain-text description of the validator.
func (roleNameValidator) Description(_ context.Context) string {
	return "Must be a database role name: letters, digits and underscores only."
}

// MarkdownDescription returns a Markdown description of the validator.
func (v roleNameValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

// ValidateString reports an error if the value isn't a valid role name.
func (roleNameValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsUnknown() || req.ConfigValue.IsNull() {
		return
	}
	if err := spanneracl.ValidateRoleName(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Role Name", err.Error())
	}
}

// emptySetPlanModifier always plans a computed set attribute as an empty set,
// for attributes that report state the resource always removes on apply (e.g.
// column_level_grants). A non-empty value from Read then differs from the plan,
// so Terraform plans an update that removes it. Destroy plans are left alone.
type emptySetPlanModifier struct{}

// Description returns a plain-text description of the plan modifier.
func (emptySetPlanModifier) Description(_ context.Context) string {
	return "Always planned as an empty set; any value found on refresh is removed by the next apply."
}

// MarkdownDescription returns a Markdown description of the plan modifier.
func (m emptySetPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

// PlanModifySet sets the planned value to an empty set, unless the resource is
// being destroyed.
func (emptySetPlanModifier) PlanModifySet(ctx context.Context, req planmodifier.SetRequest, resp *planmodifier.SetResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	resp.PlanValue = types.SetValueMust(req.PlanValue.ElementType(ctx), []attr.Value{})
}
