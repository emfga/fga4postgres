package conformance

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/emfga/fga4postgres/internal/oracle"
	"github.com/emfga/fga4postgres/internal/sqlclient"
	"github.com/emfga/fga4postgres/internal/testdb"
	"github.com/emfga/fga4postgres/internal/uuidmap"
)

// Pinned divergences, asserted from BOTH sides (tsfga's
// pattern): each test requires the oracle to accept what the
// engine refuses. If upstream ever starts refusing too — or the
// engine starts accepting — the pin turns red and its entry in
// docs/CONFORMANCE.md must be updated in the same change.
//
// These clients deliberately carry no uuid map: the raw corpus-
// style ids ARE the point.

func pinStores(t *testing.T) (eng *sqlclient.Client,
	engStore, engModel, oraStore, oraModel string) {
	t.Helper()
	ctx := context.Background()
	eng = sqlclient.New(testdb.Pool(t), nil)

	engStore, engModel = setup(t, eng, plainDSL, nil)
	oraStore, oraModel = setup(t, oracle.Client(t), plainDSL, nil)
	t.Cleanup(func() {
		_ = eng.DeleteStore(ctx, engStore)
		_, _ = oracle.Client(t).DeleteStore(ctx,
			&openfgav1.DeleteStoreRequest{StoreId: oraStore})
	})
	return
}

// checkOn runs one check and folds the outcome into
// (allowed, code): code 0 means no error.
func checkOn(
	t *testing.T, c probeClient, store, model,
	object, relation, user string,
) (bool, int) {
	t.Helper()
	resp, err := c.Check(context.Background(),
		&openfgav1.CheckRequest{
			StoreId:              store,
			AuthorizationModelId: model,
			TupleKey: &openfgav1.CheckRequestTupleKey{
				Object: object, Relation: relation, User: user,
			},
		})
	if err != nil {
		s, _ := status.FromError(err)
		return false, int(s.Code())
	}
	return resp.GetAllowed(), 0
}

// expectPin asserts the two sides of one pinned divergence.
func expectPin(
	t *testing.T, label string,
	engAllowed bool, engCode int, wantEngCode int,
	oraAllowed bool, oraCode int,
) {
	t.Helper()
	if engCode != wantEngCode {
		t.Errorf("%s: engine side of the pin moved: "+
			"code=%d allowed=%v, want refusal %d — update "+
			"docs/CONFORMANCE.md with this change",
			label, engCode, engAllowed, wantEngCode)
	}
	if oraCode != 0 || oraAllowed {
		t.Errorf("%s: oracle side of the pin moved: "+
			"code=%d allowed=%v, want accepted-and-false — the "+
			"divergence may have closed; update "+
			"docs/CONFORMANCE.md", label, oraCode, oraAllowed)
	}
}

func TestPinnedIDDomain(t *testing.T) {
	eng, engStore, engModel, oraStore, oraModel := pinStores(t)
	ora := oracle.Client(t)

	const okDoc = "doc:22222222-2222-7222-8222-222222222222"

	cases := []struct {
		label, object, user string
	}{
		{"PIN-ID-1 arbitrary string ids (refusing)",
			"doc:budget", "user:anne"},
		{"PIN-ID-2 non-canonical uuid spelling (refusing)",
			okDoc,
			"user:22222222-2222-7222-8222-22222222222A"},
		{"PIN-ID-3 nil uuid reserved as wildcard sentinel " +
			"(refusing)",
			okDoc,
			"user:00000000-0000-0000-0000-000000000000"},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			ea, ec := checkOn(t, eng, engStore, engModel,
				c.object, "viewer", c.user)
			oa, oc := checkOn(t, ora, oraStore, oraModel,
				c.object, "viewer", c.user)
			expectPin(t, c.label, ea, ec, 2000, oa, oc)
		})
	}
}

// PIN-ID-4: upstream-shaped ULID model ids are refused as
// not-found (engine model ids are uuidv7, never ULIDs). One-sided
// by
// nature — the oracle's own model ids ARE ULIDs, which is the
// divergence — so the assert is that the engine refuses with the
// not-found code, and that the oracle accepts its own ULID id
// (implicitly proven by every replay case).
func TestPinnedULIDModelID(t *testing.T) {
	eng, engStore, _, _, _ := pinStores(t)
	_, code := checkOn(t, eng, engStore,
		"01ARZ3NDEKTSV4RRFFQ69G5FAV",
		"doc:22222222-2222-7222-8222-222222222222",
		"viewer", "user:33333333-3333-7333-8333-333333333333")
	if code != 2001 {
		t.Errorf("ULID model id: engine code %d, want 2001", code)
	}
}

// PIN-READ-1: a continuation token reused under a CHANGED filter.
// Upstream's token is positional and silently continues at that
// offset under the new filter (measured); the engine binds
// the token to its filter and refuses 2007. Refusing direction.
func TestPinnedReadTokenFilter(t *testing.T) {
	ctx := context.Background()
	eng := sqlclient.New(testdb.Pool(t), nil)
	ora := oracle.Client(t)

	run := func(name string, c gateClient) (int, int) {
		tuples := []*openfgav1.TupleKey{
			tk("doc:11111111-1111-7111-8111-111111111111",
				"viewer",
				"user:22222222-2222-7222-8222-222222222222"),
			tk("doc:11111111-1111-7111-8111-111111111111",
				"viewer",
				"user:33333333-3333-7333-8333-333333333333"),
			tk("doc:44444444-4444-7444-8444-444444444444",
				"viewer",
				"user:22222222-2222-7222-8222-222222222222"),
		}
		store, _ := setup(t, c, plainDSL, tuples)
		page1, err := c.Read(ctx, &openfgav1.ReadRequest{
			StoreId: store,
			TupleKey: &openfgav1.ReadRequestTupleKey{
				Object: "doc:11111111-1111-7111-8111-" +
					"111111111111"},
			PageSize: wrapInt32(1),
		})
		if err != nil {
			t.Fatalf("%s page 1: %v", name, err)
		}
		tok := page1.GetContinuationToken()
		if tok == "" {
			t.Fatalf("%s: no continuation token", name)
		}
		_, err = c.Read(ctx, &openfgav1.ReadRequest{
			StoreId: store,
			TupleKey: &openfgav1.ReadRequestTupleKey{
				Object: "doc:44444444-4444-7444-8444-" +
					"444444444444"},
			PageSize:          wrapInt32(1),
			ContinuationToken: tok,
		})
		changed := 0
		if err != nil {
			s, _ := status.FromError(err)
			changed = int(s.Code())
		}
		_, err = c.Read(ctx, &openfgav1.ReadRequest{
			StoreId: store,
			TupleKey: &openfgav1.ReadRequestTupleKey{
				Object: "doc:11111111-1111-7111-8111-" +
					"111111111111"},
			PageSize:          wrapInt32(1),
			ContinuationToken: tok,
		})
		same := 0
		if err != nil {
			s, _ := status.FromError(err)
			same = int(s.Code())
		}
		return changed, same
	}

	engChanged, engSame := run("engine", eng)
	oraChanged, oraSame := run("oracle", ora)
	if engChanged != 2007 {
		t.Errorf("engine side of the pin moved: changed-filter "+
			"token gave %d, want 2007 — update "+
			"docs/CONFORMANCE.md", engChanged)
	}
	if oraChanged != 0 {
		t.Errorf("oracle side of the pin moved: changed-filter "+
			"token gave %d, want silent acceptance — the "+
			"divergence may have closed; update "+
			"docs/CONFORMANCE.md", oraChanged)
	}
	if engSame != 0 || oraSame != 0 {
		t.Errorf("same-filter token must work on both: engine "+
			"%d oracle %d", engSame, oraSame)
	}
}

// PIN-CTX-1: the condition-context write boundary is 32768 bytes
// on BOTH sides, but measured over different encodings (proto
// bytes upstream, jsonb-normalized text here) — a measured
// different-boundary pin. protojson 1e300 is a
// short literal and an 8-byte proto double; Postgres numeric
// prints it as 301 digits, so a list of 2500 such doubles is
// under the proto limit and far over the jsonb one.
func TestPinnedContextBoundary(t *testing.T) {
	ctx := context.Background()
	eng := sqlclient.New(testdb.Pool(t), nil)
	ora := oracle.Client(t)

	dsl := `model
  schema 1.1
type user
type doc
  relations
    define viewer: [user with lcond]

condition lcond(xs: list<double>) {
  xs.size() > 0
}
`
	write := func(c probeClient) int {
		store, model := setup(t, c, dsl, nil)
		vals := make([]any, 2500)
		for i := range vals {
			vals[i] = 1e300
		}
		v, err := structpb.NewStruct(map[string]any{"xs": vals})
		if err != nil {
			t.Fatalf("struct: %v", err)
		}
		tuple := tk("doc:11111111-1111-7111-8111-111111111111",
			"viewer",
			"user:22222222-2222-7222-8222-222222222222")
		tuple.Condition = &openfgav1.RelationshipCondition{
			Name: "lcond", Context: v}
		_, err = c.Write(ctx, &openfgav1.WriteRequest{
			StoreId:              store,
			AuthorizationModelId: model,
			Writes: &openfgav1.WriteRequestWrites{
				TupleKeys: []*openfgav1.TupleKey{tuple}},
		})
		if err == nil {
			return 0
		}
		s, _ := status.FromError(err)
		return int(s.Code())
	}

	engCode := write(eng)
	oraCode := write(ora)
	if engCode != 2000 {
		t.Errorf("engine side of the pin moved: got %d, want "+
			"2000 (jsonb text over 32768) — update "+
			"docs/CONFORMANCE.md", engCode)
	}
	if oraCode != 0 {
		t.Errorf("oracle side of the pin moved: got %d, want "+
			"acceptance (proto bytes under 32768) — update "+
			"docs/CONFORMANCE.md", oraCode)
	}
}

// PIN-DEPTH-1: upstream picks a check strategy per relation from
// its weighted graph. Its default resolver refuses the 25th
// dispatch; its recursive resolver, used on simple self-recursive
// relations like the snowflake role chain, admits it. The engine
// refuses the 25th dispatch on every relation, so on recursive-
// resolver relations it answers 2002 exactly at 25 dispatches where
// upstream grants. That is the refusing direction, and the only one
// the engine allows itself: matching the recursive resolver
// everywhere granted at 25 dispatches on default-resolver relations
// where upstream refuses (TestProbeDefaultResolverBoundary). Past
// the boundary both sides refuse; on a minimal store upstream's
// recursive path may still answer an absent user false at any
// depth. The real-world sweep tolerates exactly these classes.
func TestPinnedDeepRecursionStrategy(t *testing.T) {
	dsl, tuples := loadRealWorld(t, filepath.Join(
		"testdata", "realworld", "snowflake"))

	// These clients carry uuid maps: the fixture's corpus-style
	// ids are not the point of this pin.
	eng := sqlclient.New(testdb.Pool(t),
		uuidmap.New("pin/depth"))
	ora := oracle.Client(t)
	engStore, engModel := setup(t, eng, dsl, tuples)
	oraStore, oraModel := setup(t, ora, dsl, tuples)

	// alice sits at r30. r06 is 24 hops away, r05 25, r04 26.
	alice := func(c probeClient, store, model, object string,
	) (bool, int) {
		return checkOn(t, c, store, model, object, "member",
			"user_c3s:alice")
	}
	for _, tc := range []struct {
		object     string
		engAllowed bool
		engCode    int
		oraAllowed bool
		oraCode    int
	}{
		{"role_c3s:r06", true, 0, true, 0},
		{"role_c3s:r05", false, 2002, true, 0},
		{"role_c3s:r04", false, 2002, false, 2002},
	} {
		ea, ec := alice(eng, engStore, engModel, tc.object)
		oa, oc := alice(ora, oraStore, oraModel, tc.object)
		if ea != tc.engAllowed || ec != tc.engCode {
			t.Errorf("engine side of the pin moved at %s: got "+
				"(%v,%d), want (%v,%d) — update "+
				"docs/CONFORMANCE.md", tc.object, ea, ec,
				tc.engAllowed, tc.engCode)
		}
		if oa != tc.oraAllowed || oc != tc.oraCode {
			t.Errorf("oracle side of the pin moved at %s: got "+
				"(%v,%d), want (%v,%d) — the divergence may "+
				"have closed; update docs/CONFORMANCE.md",
				tc.object, oa, oc, tc.oraAllowed, tc.oraCode)
		}
	}

	// An absent user at 25 hops: both refuse on the full store.
	_, ec := checkOn(t, eng, engStore, engModel, "role_c3s:r05",
		"member", "user_c3s:dan")
	_, oc := checkOn(t, ora, oraStore, oraModel, "role_c3s:r05",
		"member", "user_c3s:dan")
	if ec != 2002 || oc != 2002 {
		t.Errorf("absent user at 25 hops: engine code %d, oracle "+
			"code %d, want 2002 on both", ec, oc)
	}
}

// PIN-COST-1 — a GRANTING divergence, accepted and pinned until
// cel4postgres can close it (emfga/cel4postgres#16): upstream
// evaluates every condition under a runtime CEL cost limit (100)
// and refuses 2000 when it is exceeded, by the expression (nested
// comprehensions) or by its inputs (a long string). cel4postgres
// has no cost accounting and the engine cannot add one without
// reimplementing CEL (decision 4), so it answers.
func TestPinnedConditionCostLimit(t *testing.T) {
	const dsl = `model
  schema 1.1
type user
type doc
  relations
    define heavy: [user with nested]
    define light: [user with has_a]
condition nested(x: string) {
  [1,2,3,4,5,6,7,8,9,10].all(i, [1,2,3,4,5,6,7,8,9,10].all(j, i*j > 0))
}
condition has_a(x: string) {
  x.contains('a')
}`
	tuples := []*openfgav1.TupleKey{
		tkc("doc:1", "heavy", "user:anne", "nested", nil),
		tkc("doc:1", "light", "user:anne", "has_a", nil),
	}
	// cel-go v0.33 (upstream v1.23.0) charges contains less per
	// character: at v1.23.1 a 5000-character input passes and a
	// 20000-character one exceeds the limit.
	long := strings.Repeat("b", 20000) + "a"
	for _, sd := range bothSides(t, "pin-cost") {
		t.Run(sd.name, func(t *testing.T) {
			store, model := setup(t, sd.client, dsl, tuples)
			for _, c := range []struct{ rel, x string }{
				{"heavy", "a"}, {"light", long},
			} {
				ctx, err := structpb.NewStruct(
					map[string]any{"x": c.x})
				if err != nil {
					t.Fatal(err)
				}
				r := doCheck(t, sd.client, store, model, "doc:1",
					c.rel, "user:anne", nil, ctx)
				got := r.allowed && r.err == nil
				if sd.name == "engine" && !got {
					t.Errorf("%s: engine side of PIN-COST-1 "+
						"moved: got %v, want allowed=true — "+
						"update docs/CONFORMANCE.md", c.rel, r)
				}
				if sd.name == "oracle" && r.code != 2000 {
					t.Errorf("%s: oracle side of PIN-COST-1 "+
						"moved: got %v, want 2000 — update "+
						"docs/CONFORMANCE.md", c.rel, r)
				}
			}
		})
	}
}
