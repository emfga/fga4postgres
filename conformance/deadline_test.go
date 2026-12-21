package conformance

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"

	"github.com/emfga/fga4postgres/internal/sqlclient"
	"github.com/emfga/fga4postgres/internal/testdb"
	"github.com/emfga/fga4postgres/internal/uuidmap"
)

// A deadline ends a request with an error, never with an answer.
// Upstream's GHSA-637h-v79h-mvqf (fixed in v1.23.0): a Check or
// ListObjects that reached its server-side deadline while
// evaluating `and`, `or` or `but not` could settle the unfinished
// operand as false and answer, and a cancelled check could cache
// that answer. The engine has no deadline of its own and no cache
// across calls; the deadline a caller has is PostgreSQL's
// statement_timeout (or a cancel), which aborts the statement:
// the resolver catches only its own YF errors, never 57014. This
// pins that for each API, on an exclusion whose subtract side is
// still being expanded when the timeout fires.
const deadlineDSL = `model
  schema 1.1
type user
type group
  relations
    define member: [user]
type doc
  relations
    define viewer: [user:*]
    define blocked: [user, group#member]
    define allowed: viewer but not blocked
`

func TestDeadlineIsAnError(t *testing.T) {
	ids := uuidmap.New("deadline")
	tuples := []*openfgav1.TupleKey{tk("doc:1", "viewer", "user:*")}
	for i := range 3000 {
		g := fmt.Sprintf("group:g%d", i)
		tuples = append(tuples,
			tk("doc:1", "blocked", g+"#member"),
			tk(g, "member", fmt.Sprintf("user:u%d", i)))
	}
	eng := sqlclient.New(testdb.Pool(t), ids)
	store, model := setup(t, eng, deadlineDSL, tuples)
	t.Cleanup(func() {
		_ = eng.DeleteStore(context.Background(), store)
	})

	// Untimed, the answers the timeout must never stand in for.
	r := doCheck(t, eng, store, model, "doc:1", "allowed",
		"user:anne", nil, nil)
	if r.err != nil || !r.allowed {
		t.Fatalf("untimed check: %v, want allowed=true", r)
	}

	cfg, err := pgxpool.ParseConfig(testdb.DSN())
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "1ms"
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	timed := sqlclient.New(pool, ids)
	ctx := context.Background()

	calls := map[string]func() error{
		"check": func() error {
			_, err := timed.Check(ctx, &openfgav1.CheckRequest{
				StoreId: store, AuthorizationModelId: model,
				TupleKey: &openfgav1.CheckRequestTupleKey{
					Object: "doc:1", Relation: "allowed",
					User: "user:u2999",
				},
			})
			return err
		},
		"list_objects": func() error {
			_, err := timed.ListObjects(ctx,
				&openfgav1.ListObjectsRequest{
					StoreId: store, AuthorizationModelId: model,
					Type: "doc", Relation: "allowed",
					User: "user:u2999",
				})
			return err
		},
		"list_users": func() error {
			_, err := timed.ListUsers(ctx,
				&openfgav1.ListUsersRequest{
					StoreId: store, AuthorizationModelId: model,
					Object:   &openfgav1.Object{Type: "doc", Id: "1"},
					Relation: "allowed",
					UserFilters: []*openfgav1.UserTypeFilter{
						{Type: "user"},
					},
				})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			err := call()
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "57014" {
				t.Errorf("under a 1ms statement_timeout: got %v, "+
					"want the statement cancelled (57014)", err)
			}
		})
	}
}
