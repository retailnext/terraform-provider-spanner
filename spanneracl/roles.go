// Copyright RetailNext, Inc. 2026

package spanneracl

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"cloud.google.com/go/spanner"
	databasepb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// GetRole looks up a database role by name via INFORMATION_SCHEMA.ROLES.
//
// INFORMATION_SCHEMA.ROLES returns the querying principal's current role
// plus any roles reachable through inheritance - it is not an unfiltered
// listing of every role in the database. This is a non-issue for a
// connection that isn't itself scoped to a fine-grained-access-control
// (FGAC) database role (e.g. one authenticated via a plain
// roles/spanner.databaseUser IAM grant, as documented in the README): such
// connections aren't subject to FGAC row filtering and see every role. It
// only matters if this client's credentials are ever bound into FGAC via an
// IAM-conditional roles/spanner.fineGrainedAccessUser grant.
//
// The Database Admin API's ListDatabaseRoles avoids that caveat entirely,
// but requires the spanner.databaseRoles.list permission, which is only
// granted by roles/spanner.admin - not roles/spanner.viewer or
// roles/spanner.databaseUser - so it was not used here.
func (c *Client) GetRole(ctx context.Context, roleName string) (Role, error) {
	stmt := spanner.Statement{
		SQL: `SELECT ROLE_NAME FROM INFORMATION_SCHEMA.ROLES WHERE ROLE_NAME = @role_name`,
		Params: map[string]any{
			"role_name": roleName,
		},
	}

	iter := c.DataClient.Single().Query(ctx, stmt)
	defer iter.Stop()

	row, err := iter.Next()
	if errors.Is(err, iterator.Done) {
		return Role{}, ErrRoleNotFound
	}
	if err != nil {
		return Role{}, fmt.Errorf("failed to query role %q: %w", roleName, err)
	}

	var role Role
	if err := row.Columns(&role.Name); err != nil {
		return Role{}, fmt.Errorf("failed to scan role %q: %w", roleName, err)
	}

	return role, nil
}

// ValidateRoleName reports whether name is a valid database role name:
// non-empty, letters, digits and underscores only. Exported so callers can
// check a role name before any network call, e.g. at plan time.
func ValidateRoleName(name string) error {
	if err := validateIdentifier(name); err != nil {
		return fmt.Errorf("invalid role name %q: %w", name, err)
	}
	return nil
}

// CreateRole creates a new database role.
func (c *Client) CreateRole(ctx context.Context, role Role) error {
	if err := ValidateRoleName(role.Name); err != nil {
		return err
	}

	return c.updateDatabaseDdl(ctx, fmt.Sprintf("CREATE ROLE `%s`", role.Name))
}

// DeleteRole drops a database role.
func (c *Client) DeleteRole(ctx context.Context, role Role) error {
	if err := ValidateRoleName(role.Name); err != nil {
		return err
	}

	return c.updateDatabaseDdl(ctx, fmt.Sprintf("DROP ROLE `%s`", role.Name))
}

// updateDatabaseDdl issues one or more DDL statements against the database as
// a single UpdateDatabaseDdl request and waits for its long-running operation
// to complete. Spanner's published quotas list no per-request statement count
// (only a 10 MiB size limit on a schema change), so statements are never split
// across requests.
//
// This is NOT atomic. Per the UpdateDatabaseDdl API docs, the server checks
// that every statement in the request is executable (syntax, referenced
// objects exist) before enqueueing any of them - so those failures reject the
// whole request with nothing applied - but statements are then applied "in
// order but not necessarily all at once", and if one fails at execution time
// the rest are cancelled while the ones before it stay applied.
//
// There is no transactional alternative. GRANT/REVOKE are DDL
// (https://docs.cloud.google.com/spanner/docs/fgac-about), and Spanner
// rejects DDL in a read-write transaction. The read
// of the current grants couldn't join such a transaction either, since
// INFORMATION_SCHEMA can't be queried in a read-write transaction.
//
// Each request carries a unique operation_id, so its long-running operation
// can be looked up by name (<database>/operations/<operation_id>) when the
// submit call fails without a definite answer.
func (c *Client) updateDatabaseDdl(ctx context.Context, statements ...string) error {
	operationID, err := newOperationID()
	if err != nil {
		return err
	}
	return c.updateDatabaseDdlWithOperationID(ctx, operationID, statements...)
}

// updateDatabaseDdlWithOperationID is updateDatabaseDdl with a caller-chosen
// operation_id.
func (c *Client) updateDatabaseDdlWithOperationID(ctx context.Context, operationID string, statements ...string) error {
	op, submitErr := c.AdminClient.UpdateDatabaseDdl(ctx, &databasepb.UpdateDatabaseDdlRequest{
		Database:    c.DatabasePath,
		Statements:  statements,
		OperationId: operationID,
	})
	if submitErr != nil {
		op = c.AdminClient.UpdateDatabaseDdlOperation(c.DatabasePath + "/operations/" + operationID)
		// Poll also fails for an operation that exists and has failed
		if lookupErr := op.Poll(ctx); lookupErr != nil && !op.Done() {
			if status.Code(lookupErr) == codes.NotFound && isDefiniteRejection(submitErr) {
				return fmt.Errorf("failed to submit ddl statements %q: %w", statements, submitErr)
			}
			return fmt.Errorf("failed to submit ddl statements %q as operation %s: %w: %w (operation lookup: %v)",
				statements, op.Name(), ErrDDLMayBePartiallyApplied, submitErr, lookupErr)
		}
	}

	// A Wait error can come after some leading statements already committed,
	// or because ctx ended while the operation keeps running server-side.
	if err := op.Wait(ctx); err != nil {
		return fmt.Errorf("failed to apply ddl statements %q as operation %s: %w: %w",
			statements, op.Name(), ErrDDLMayBePartiallyApplied, err)
	}

	return nil
}

// newOperationID returns a random operation_id.
func newOperationID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("failed to generate ddl operation id: %w", err)
	}
	return "tfspanner_" + hex.EncodeToString(b), nil
}

// isDefiniteRejection reports whether a submit error is the server refusing
// the request, as opposed to an error that leaves open whether the request
// was accepted (Unavailable, DeadlineExceeded, Canceled, Unknown, Internal,
// and AlreadyExists, which means an earlier attempt was accepted).
func isDefiniteRejection(err error) bool {
	switch status.Code(err) {
	case codes.InvalidArgument, codes.FailedPrecondition, codes.NotFound, codes.PermissionDenied,
		codes.Unauthenticated, codes.OutOfRange, codes.Unimplemented, codes.ResourceExhausted:
		return true
	default:
		return false
	}
}
