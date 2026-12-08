// Copyright RetailNext, Inc. 2026

package spanneracl

import (
	"context"
	"fmt"
	"testing"

	"cloud.google.com/go/spanner"
	database "cloud.google.com/go/spanner/admin/database/apiv1"
	databasepb "cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	instance "cloud.google.com/go/spanner/admin/instance/apiv1"
	instancepb "cloud.google.com/go/spanner/admin/instance/apiv1/instancepb"
	"github.com/retailnext/terraform-provider-spanner/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/option"
	"google.golang.org/api/option/internaloption"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

const (
	testInstanceID = "test-instance"
	testDatabaseID = "test-db"
)

// newTestClient starts a Cloud Spanner emulator, provisions a test
// instance and database inside it, and returns a Client connected to that
// database.
func newTestClient(t *testing.T) *Client {
	ctx := context.Background()

	uri, projectID := testutil.NewTestSpannerContainer(t)

	opts := []option.ClientOption{
		option.WithEndpoint(uri),
		option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
		option.WithoutAuthentication(),
		internaloption.SkipDialSettingsValidation(),
	}

	instanceAdmin, err := instance.NewInstanceAdminClient(ctx, opts...)
	require.NoError(t, err)
	defer instanceAdmin.Close()

	instanceOp, err := instanceAdmin.CreateInstance(ctx, &instancepb.CreateInstanceRequest{
		Parent:     fmt.Sprintf("projects/%s", projectID),
		InstanceId: testInstanceID,
		Instance:   &instancepb.Instance{DisplayName: testInstanceID},
	})
	require.NoError(t, err)
	_, err = instanceOp.Wait(ctx)
	require.NoError(t, err)

	databaseAdmin, err := database.NewDatabaseAdminClient(ctx, opts...)
	require.NoError(t, err)
	defer databaseAdmin.Close()

	databaseOp, err := databaseAdmin.CreateDatabase(ctx, &databasepb.CreateDatabaseRequest{
		Parent:          fmt.Sprintf("projects/%s/instances/%s", projectID, testInstanceID),
		CreateStatement: fmt.Sprintf("CREATE DATABASE `%s`", testDatabaseID),
	})
	require.NoError(t, err)
	_, err = databaseOp.Wait(ctx)
	require.NoError(t, err)

	databasePath := fmt.Sprintf("projects/%s/instances/%s/databases/%s", projectID, testInstanceID, testDatabaseID)

	client, err := NewClient(ctx, databasePath, opts...)
	require.NoError(t, err)
	t.Cleanup(client.Close)

	return client
}

// skipGetRoleEmulatorGap marks a test as skipped due to a known
// cloud-spanner-emulator limitation: CREATE ROLE/DROP ROLE DDL is accepted,
// but the emulator never surfaces roles back out again, through
// INFORMATION_SCHEMA.DATABASE_ROLES, GetDatabaseDdl, or the
// databaseRoles.list API. GetRole is written against real Spanner's
// documented INFORMATION_SCHEMA behavior; unskip these once the upstream
// issue is resolved.
//
// https://github.com/GoogleCloudPlatform/cloud-spanner-emulator/issues/350
func skipGetRoleEmulatorGap(t *testing.T) {
	t.Skip("cloud-spanner-emulator does not implement INFORMATION_SCHEMA.DATABASE_ROLES: " +
		"https://github.com/GoogleCloudPlatform/cloud-spanner-emulator/issues/350")
}

func TestCreateRoleInvalidName(t *testing.T) {
	// Validation happens before any network call, so no emulator is needed.
	client := &Client{}

	err := client.CreateRole(context.Background(), Role{Name: "bad role!"})
	assert.Error(t, err)
}

func TestGetRoleNotFound(t *testing.T) {
	skipGetRoleEmulatorGap(t)

	client := newTestClient(t)
	ctx := context.Background()

	_, err := client.GetRole(ctx, "it_should_not_exist")
	assert.ErrorIs(t, err, ErrRoleNotFound)
}

func TestCreateRole(t *testing.T) {
	client := newTestClient(t)
	ctx := context.Background()

	inputRole := Role{Name: "test_role"}

	require.NoError(t, client.CreateRole(ctx, inputRole))

	// On real Spanner, re-creating the same role fails since there is no
	// "CREATE ROLE IF NOT EXISTS". The emulator doesn't track role
	// metadata at all (see skipGetRoleEmulatorGap), so it lets this
	// through as a silent no-op instead of erroring - that's an emulator
	// gap, not asserted here.
}

func TestGetRoleAfterCreate(t *testing.T) {
	skipGetRoleEmulatorGap(t)

	client := newTestClient(t)
	ctx := context.Background()

	inputRole := Role{Name: "test_role"}
	require.NoError(t, client.CreateRole(ctx, inputRole))

	role, err := client.GetRole(ctx, inputRole.Name)
	require.NoError(t, err)
	assert.Equal(t, inputRole, role)
}

func TestDeleteRole(t *testing.T) {
	client := newTestClient(t)
	ctx := context.Background()

	inputRole := Role{Name: "test_role"}

	require.NoError(t, client.CreateRole(ctx, inputRole))
	require.NoError(t, client.DeleteRole(ctx, inputRole))
}

// ddlTestTables returns n CREATE TABLE statements for tables ddltest_<i>.
func ddlTestTables(n int) []string {
	statements := make([]string, n)
	for i := range n {
		statements[i] = fmt.Sprintf("CREATE TABLE `ddltest_%02d` (id INT64) PRIMARY KEY (id)", i)
	}
	return statements
}

// listDdlTestTables returns the names of every ddltest_* table, sorted.
func listDdlTestTables(t *testing.T, client *Client) []string {
	iter := client.DataClient.Single().Query(context.Background(), spanner.Statement{
		SQL: `SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES
				WHERE TABLE_SCHEMA = '' AND STARTS_WITH(TABLE_NAME, 'ddltest_') ORDER BY TABLE_NAME`,
	})
	defer iter.Stop()

	var names []string
	require.NoError(t, iter.Do(func(row *spanner.Row) error {
		var name string
		if err := row.Columns(&name); err != nil {
			return err
		}
		names = append(names, name)
		return nil
	}))
	return names
}

// TestUpdateDatabaseDdlLargeBatch checks that a request of well over 20
// statements is applied in full, in one UpdateDatabaseDdl request.
func TestUpdateDatabaseDdlLargeBatch(t *testing.T) {
	client := newTestClient(t)
	statements := ddlTestTables(45)

	require.NoError(t, client.updateDatabaseDdl(context.Background(), statements...))

	names := listDdlTestTables(t, client)
	assert.Len(t, names, len(statements))
}

// TestUpdateDatabaseDdlRejectedRequestAppliesNothing checks that a statement
// failing server-side validation (a duplicate CREATE TABLE) at the end of a
// large request rejects the whole request, leaving none of the valid
// statements before it applied.
func TestUpdateDatabaseDdlRejectedRequestAppliesNothing(t *testing.T) {
	client := newTestClient(t)
	statements := ddlTestTables(25)
	statements = append(statements, statements[0])

	err := client.updateDatabaseDdl(context.Background(), statements...)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrDDLMayBePartiallyApplied)

	assert.Empty(t, listDdlTestTables(t, client))
}

// TestUpdateDatabaseDdlExecutionFailureMayBePartiallyApplied checks that a
// statement passing server-side validation but failing at execution time (a
// unique index over duplicate values) is reported as
// ErrDDLMayBePartiallyApplied, with the statement before it left applied.
func TestUpdateDatabaseDdlExecutionFailureMayBePartiallyApplied(t *testing.T) {
	ctx := context.Background()
	client := newTestClient(t)
	require.NoError(t, client.updateDatabaseDdl(ctx,
		"CREATE TABLE `ddltest_dups` (id INT64, v INT64) PRIMARY KEY (id)"))
	_, err := client.DataClient.Apply(ctx, []*spanner.Mutation{
		spanner.Insert("ddltest_dups", []string{"id", "v"}, []any{1, 7}),
		spanner.Insert("ddltest_dups", []string{"id", "v"}, []any{2, 7}),
	})
	require.NoError(t, err)

	err = client.updateDatabaseDdl(ctx,
		"CREATE TABLE `ddltest_00` (id INT64) PRIMARY KEY (id)",
		"CREATE UNIQUE INDEX `ddltest_dups_v` ON `ddltest_dups` (v)",
	)
	require.ErrorIs(t, err, ErrDDLMayBePartiallyApplied)

	assert.Equal(t, []string{"ddltest_00", "ddltest_dups"}, listDdlTestTables(t, client))
}

// TestUpdateDatabaseDdlReplayedRequest checks that a request sent again with
// the same operation_id - what the client's own retry does after a lost
// response - gets the outcome of the operation the first attempt started,
// instead of an error or a second application.
func TestUpdateDatabaseDdlReplayedRequest(t *testing.T) {
	ctx := context.Background()
	client := newTestClient(t)
	statements := ddlTestTables(2)

	require.NoError(t, client.updateDatabaseDdlWithOperationID(ctx, "ddltest_replay", statements...))

	// The raw replay is refused because the operation_id is taken...
	_, err := client.AdminClient.UpdateDatabaseDdl(ctx, &databasepb.UpdateDatabaseDdlRequest{
		Database: client.DatabasePath, Statements: statements, OperationId: "ddltest_replay",
	})
	require.Equal(t, codes.AlreadyExists, status.Code(err), "%v", err)
	// ...and updateDatabaseDdl turns that into the first attempt's result.
	require.NoError(t, client.updateDatabaseDdlWithOperationID(ctx, "ddltest_replay", statements...))
	assert.Equal(t, []string{"ddltest_00", "ddltest_01"}, listDdlTestTables(t, client))
}

// TestUpdateDatabaseDdlReplayedFailedRequest checks that replaying a request
// whose operation failed at execution time reports that failure as
// ErrDDLMayBePartiallyApplied.
func TestUpdateDatabaseDdlReplayedFailedRequest(t *testing.T) {
	ctx := context.Background()
	client := newTestClient(t)
	require.NoError(t, client.updateDatabaseDdl(ctx,
		"CREATE TABLE `ddltest_dups` (id INT64, v INT64) PRIMARY KEY (id)"))
	_, err := client.DataClient.Apply(ctx, []*spanner.Mutation{
		spanner.Insert("ddltest_dups", []string{"id", "v"}, []any{1, 7}),
		spanner.Insert("ddltest_dups", []string{"id", "v"}, []any{2, 7}),
	})
	require.NoError(t, err)
	statement := "CREATE UNIQUE INDEX `ddltest_dups_v` ON `ddltest_dups` (v)"

	require.ErrorIs(t, client.updateDatabaseDdlWithOperationID(ctx, "ddltest_replay_failed", statement), ErrDDLMayBePartiallyApplied)
	require.ErrorIs(t, client.updateDatabaseDdlWithOperationID(ctx, "ddltest_replay_failed", statement), ErrDDLMayBePartiallyApplied)
}
