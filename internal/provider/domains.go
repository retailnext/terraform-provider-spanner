// Copyright RetailNext, Inc. 2026

package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// grantsElementType is the element type of the grants map: the set of
// privileges one role holds.
var grantsElementType = types.SetType{ElemType: types.StringType}

// grantPermissionMapToGrants converts a role -> privileges map, as returned by
// spanneracl.GetAllRolePermissionsPerId, into the grants map attribute. An
// empty map gives an empty map value, not null.
func grantPermissionMapToGrants(ctx context.Context, permissionMap map[string][]string) (types.Map, diag.Diagnostics) {
	if permissionMap == nil {
		permissionMap = map[string][]string{}
	}
	return types.MapValueFrom(ctx, grantsElementType, permissionMap)
}

// columnLevelGrantsToSet formats a role -> privilege -> columns map, as returned
// by spanneracl.GetColumnLevelOnlyPermissionsPerId, as a set of
// "role:PRIVILEGE(col1,col2)" strings, with columns sorted so the same grant
// always formats the same way.
func columnLevelGrantsToSet(ctx context.Context, permissions map[string]map[string][]string) (types.Set, diag.Diagnostics) {
	var grants []string
	for role, privileges := range permissions {
		for privilege, columns := range privileges {
			sorted := slices.Clone(columns)
			slices.Sort(sorted)
			grants = append(grants, fmt.Sprintf("%s:%s(%s)", role, privilege, strings.Join(sorted, ",")))
		}
	}
	slices.Sort(grants)
	if grants == nil {
		grants = []string{}
	}
	return types.SetValueFrom(ctx, types.StringType, grants)
}
