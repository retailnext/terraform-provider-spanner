// Copyright RetailNext, Inc. 2026

package spanneracl

import (
	"errors"
	"fmt"
	"unicode"
)

// ErrRoleNotFound is returned when a database role does not exist.
var ErrRoleNotFound = errors.New("role not found")

// ErrResourceNotFound is returned when a table or view that a grant targets does not exist,
// including when the name exists only as the other kind.
var ErrResourceNotFound = errors.New("resource not found")

// ErrDDLMayBePartiallyApplied is returned when a DDL request may have been
// accepted by the server but its outcome is unknown or a failure: waiting for
// it failed (including when ctx was cancelled, which does not cancel the
// server-side operation), or the submit failed without a definite rejection
// and the operation couldn't be found. Some or all of its statements may have
// been applied. An error without it means the request was rejected before any
// statement was applied.
var ErrDDLMayBePartiallyApplied = errors.New("ddl statements may be partially applied")

// authGrantResourceTypes and authGrantPrivilegesByType deliberately exclude SCHEMA:
// see the "Out of Scope" doc comment at the top of authoritative_grant.go for why (no confirmed
// INFORMATION_SCHEMA view exists to read schema-level USAGE grants back, so
// GetAllRolePermissionsPerId could never detect one - the same class of gap that got
// SEQUENCE/SCHEMA/TABLE FUNCTION dropped from validResourceTypes below).
var authGrantResourceTypes = []string{"TABLE", "VIEW"}
var authGrantPrivilegesByType = map[string][]string{
	"TABLE": {"SELECT", "INSERT", "UPDATE", "DELETE"},
	"VIEW":  {"SELECT"},
}

// Role represents a Spanner database role used for fine-grained access
// control (FGAC). Unlike ScyllaDB roles, Spanner database roles carry no
// attributes of their own (no login/superuser flags): they are purely
// named containers that privileges and other roles get granted to.
type Role struct {
	Name string
}

// Grant represents a single privilege grant to a Spanner database role.
//
// DDL: https://docs.cloud.google.com/spanner/docs/reference/standard-sql/data-definition-language#grant_and_revoke_statements
// Note:
// 1. Each Grant maps to exactly one privilege on exactly one resource, matching
// scylladb.Grant's one-call-per-grant shape rather than Spanner's native
// comma-separated multi-privilege/multi-target GRANT syntax.
// 2. Granting role to another role is not considered in this provider.
// 3. ResourceType is narrower than Spanner's full grant vocabulary - see
// validResourceTypes in grant.go for why SEQUENCE, SCHEMA, and TABLE
// FUNCTION are deliberately not supported yet (no confirmed
// INFORMATION_SCHEMA privilege view to read a grant back with).
type Grant struct {
	RoleName     string   // grantee role name
	Privilege    string   // SELECT, INSERT, UPDATE, DELETE, EXECUTE, USAGE
	ResourceType string   // TABLE, VIEW, or CHANGE STREAM - see validResourceTypes in grant.go
	Resource     string   // resource name, optionally schema-qualified as "schema.name"
	Columns      []string // optional: column-level SELECT/INSERT/UPDATE on TABLE only
}

// validateIdentifier reports whether name is a well-formed unquoted Spanner
// identifier: non-empty, and only letters, digits, and underscores. Shared
// by every unquoted identifier this package validates before interpolating
// it into DDL - role names (roles.go) and grant resource/schema/column
// names (grant.go alike) all follow the same rule, so there is exactly one
// definition of it. Callers should wrap the returned error with context
// (e.g. "invalid role name %q: %w") since this doesn't know what kind of
// identifier it was given.
func validateIdentifier(name string) error {
	if name == "" {
		return errors.New("identifier must not be empty")
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return fmt.Errorf("invalid character in identifier: %q", r)
		}
	}
	return nil
}
