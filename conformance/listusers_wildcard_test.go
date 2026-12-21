package conformance

import (
	"context"
	"slices"
	"sort"
	"strings"
	"testing"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"

	"github.com/emfga/fga4postgres/internal/corpus"
)

// Nested exclusion over a type-bound public wildcard in
// list_users (GHSA-h7w8-xr72-cv4r, fixed upstream in v1.20.0:
// before it, a user excluded under a wildcard reached through a
// userset leaked back into the result). The engine never leaked;
// these shapes pin the agreement with the fixed oracle, and
// PIN-LU-1 the one shape where the answers differ in form.
const nestedWildcardDSL = `model
  schema 1.1
type user
type group
  relations
    define member: [user, user:*]
type document
  relations
    define everyone: [user:*, group#member]
    define banned: [user, user:*, group#member]
    define suspended: [user]
    define active: [user]
    define n1: (everyone but not banned) but not suspended
    define n2: everyone but not (banned but not suspended)
    define n3: (everyone but not banned) and active
    define n4: ((everyone but not banned) but not suspended) or active
    define n5: everyone but not (everyone but not banned)
`

var nestedWildcardTuples = []*openfgav1.TupleKey{
	tk("document:1", "everyone", "user:*"),
	tk("document:1", "banned", "user:bob"),
	tk("document:1", "suspended", "user:carl"),
	tk("document:1", "suspended", "user:bob"),
	tk("document:1", "active", "user:bob"),
	tk("document:1", "active", "user:dan"),
	tk("document:2", "everyone", "group:g#member"),
	tk("group:g", "member", "user:*"),
	tk("document:2", "banned", "user:bob"),
	tk("document:2", "suspended", "user:carl"),
	tk("document:3", "everyone", "user:*"),
	tk("document:3", "banned", "group:h#member"),
	tk("group:h", "member", "user:*"),
}

func listUsersOn(t *testing.T, c listClient, store, model,
	object, relation string, filter *openfgav1.UserTypeFilter,
) string {
	t.Helper()
	typ, id, _ := strings.Cut(object, ":")
	resp, err := c.ListUsers(context.Background(),
		&openfgav1.ListUsersRequest{
			StoreId: store, AuthorizationModelId: model,
			Object:      &openfgav1.Object{Type: typ, Id: id},
			Relation:    relation,
			UserFilters: []*openfgav1.UserTypeFilter{filter}})
	if err != nil {
		t.Fatalf("list_users %s#%s: %v", object, relation, err)
	}
	var users []string
	for _, u := range resp.GetUsers() {
		users = append(users, userToString(u))
	}
	sort.Strings(users)
	return strings.Join(users, ",")
}

func TestListUsersNestedWildcardExclusion(t *testing.T) {
	users := &openfgav1.UserTypeFilter{Type: "user"}
	groups := &openfgav1.UserTypeFilter{
		Type: "group", Relation: "member"}
	cases := []struct {
		object, relation string
		filter           *openfgav1.UserTypeFilter
		want             string
	}{
		{"document:1", "n1", users, "user:*"},
		{"document:1", "n3", users, "user:dan"},
		{"document:1", "n4", users, "user:*,user:bob,user:dan"},
		{"document:1", "n5", users, "user:bob"},
		// The advisory's shape: the wildcard arrives through a
		// userset, and bob, banned, must not come back.
		{"document:2", "n1", users, "user:*"},
		{"document:2", "n1", groups, "group:g#member"},
		{"document:2", "n4", users, "user:*"},
		{"document:2", "n5", users, "user:bob"},
		{"document:3", "n1", users, ""},
		{"document:3", "n5", users, "user:*"},
	}
	for _, sd := range listSides(t, "lu-nested-wildcard") {
		t.Run(sd.name, func(t *testing.T) {
			store, model := setup(t, sd.client, nestedWildcardDSL,
				nestedWildcardTuples)
			for _, c := range cases {
				got := listUsersOn(t, sd.client, store, model,
					c.object, c.relation, c.filter)
				if got != c.want {
					t.Errorf("%s#%s %v: got [%s], want [%s]",
						c.object, c.relation, c.filter, got, c.want)
				}
			}
		})
	}
}

// PIN-LU-1. A wildcard minus a nested exclusion that removes
// nobody: everyone but not (banned but not suspended), with bob
// both banned and suspended. Upstream lists bob explicitly beside
// user:*; the engine answers user:* alone. Both grant bob (the
// check agrees), so the answers differ in form, not in who has
// access. Measured identically at v1.19.0.
func TestPinnedListUsersRedundantUser(t *testing.T) {
	users := &openfgav1.UserTypeFilter{Type: "user"}
	want := map[string]string{
		"engine": "user:*",
		"oracle": "user:*,user:bob",
	}
	for _, sd := range listSides(t, "pin-lu-redundant") {
		t.Run(sd.name, func(t *testing.T) {
			store, model := setup(t, sd.client, nestedWildcardDSL,
				nestedWildcardTuples)
			got := listUsersOn(t, sd.client, store, model,
				"document:1", "n2", users)
			if got != want[sd.name] {
				t.Errorf("%s side of PIN-LU-1 moved: got [%s], "+
					"want [%s] — update docs/CONFORMANCE.md",
					sd.name, got, want[sd.name])
			}
			r := doCheck(t, sd.client, store, model, "document:1",
				"n2", "user:bob", nil, nil)
			if got := outcome(r.allowed, r.err); got != "true" {
				t.Errorf("check bob: got %s, want true", got)
			}
		})
	}
}

// pinLU1Cases are the corpus cases whose list_users answer is
// PIN-LU-1's shape: upstream lists, beside user:*, users the
// subtract side of an exclusion named and then let through. The
// engine answers user:* alone. Each is asserted from both sides
// (checkRedundantPin): if the answers ever agree, or differ in any
// other way, the replay turns red. The imported runners cannot
// take that assertion and skip these names instead
// (skipImportedInlineCases), which TestImportedRunnerExclusions
// prints.
var pinLU1Cases = []string{
	"base_pure_wildcard_exclusion_includes_user",
	"nested_exclusion_base_union_regrants_wildcard_user",
	"nested_exclusion_base_wildcard_granted_by_other_parent",
}

const pinLU1Reason = "upstream lists a user the wildcard already " +
	"grants (PIN-LU-1)"

// pinnedRedundantCase reports whether the running replay subtest
// belongs to a PIN-LU-1 corpus case.
func pinnedRedundantCase(t *testing.T) bool {
	for _, part := range strings.Split(t.Name(), "/") {
		if slices.Contains(pinLU1Cases, part) {
			return true
		}
	}
	return false
}

// checkRedundantPin asserts PIN-LU-1 for one engine answer: both
// answers hold the filter type's wildcard, the engine's lacks only
// concrete users of that type, and its own check grants each of
// them. An exact match means the divergence closed.
func checkRedundantPin(
	t *testing.T, s *side, a *corpus.ListUsersAssertion,
	req *openfgav1.ListUsersRequest, got, want []string,
) {
	t.Helper()
	if slices.Equal(got, want) {
		t.Errorf("%s: PIN-LU-1 closed: users %v match upstream — "+
			"drop the case from pinLU1Cases and update "+
			"docs/CONFORMANCE.md", s.name, got)
		return
	}
	wild := a.Request.Filters[0] + ":*"
	if !slices.Contains(got, wild) || !slices.Contains(want, wild) {
		t.Errorf("%s: users %v, want %v: not PIN-LU-1's shape "+
			"(no wildcard on both sides)", s.name, got, want)
		return
	}
	for _, u := range got {
		if !slices.Contains(want, u) {
			t.Errorf("%s: users %v, want %v: %s is not in "+
				"upstream's answer", s.name, got, want, u)
			return
		}
	}
	for _, u := range want {
		if slices.Contains(got, u) {
			continue
		}
		r, err := s.client.Check(context.Background(),
			&openfgav1.CheckRequest{
				StoreId:              req.GetStoreId(),
				AuthorizationModelId: req.GetAuthorizationModelId(),
				TupleKey: &openfgav1.CheckRequestTupleKey{
					Object:   a.Request.Object,
					Relation: a.Request.Relation,
					User:     u,
				},
				Context: a.Context,
				ContextualTuples: &openfgav1.ContextualTupleKeys{
					TupleKeys: req.GetContextualTuples(),
				},
			})
		if err != nil || !r.GetAllowed() {
			t.Errorf("%s: upstream lists %s and the engine does "+
				"not, and the engine's check does not grant it "+
				"(allowed=%v err=%v): not PIN-LU-1",
				s.name, u, r.GetAllowed(), err)
			return
		}
	}
	t.Logf("%s: PIN-LU-1: upstream %v, engine %v", s.name, want, got)
}
