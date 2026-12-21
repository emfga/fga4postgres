package conformance

import (
	"context"
	"testing"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

// Numeric condition parameters at the edge of their type, in
// agreement with the oracle. Upstream v1.23.0 closed two
// advisories here: GHSA-vqr9-86pc-9932 (an int or uint outside
// its range was clamped to the bound, so `x == 2^63-1` granted for
// a larger x) and GHSA-jrgh-3793-rjvj (a double spelled "-Inf"
// parsed to an infinity, which inverts a negated bound such as
// `!(x > 1000.0)`). Both now refuse the value at conversion. A NaN
// can still arise inside an expression, and relations over it are
// false, as in cel-go.
// Every case runs through request context and through a tuple's
// condition context, the two places a caller supplies it.
const numericParamDSL = `model
  schema 1.1
type user
type doc
  relations
    define dbl: [user with dcond]
    define int_max: [user with icond]
    define uint_big: [user with ucond]
    define nan_rel: [user with ncond]
condition dcond(x: double) {
  !(x > 1000.0)
}
condition icond(x: int) {
  x == 9223372036854775807
}
condition ucond(x: uint) {
  x > 9223372036854775807u
}
condition ncond(x: double) {
  !((x - x) / (x - x) < 1.0)
}`

func TestConditionParamNumericEdges(t *testing.T) {
	str := structpb.NewStringValue
	num := structpb.NewNumberValue
	cases := []struct {
		name string
		rel  string
		cond string
		x    *structpb.Value
	}{
		// GHSA-jrgh-3793-rjvj: every infinity and NaN spelling.
		{"double_minus_Inf", "dbl", "dcond", str("-Inf")},
		{"double_plus_Inf", "dbl", "dcond", str("+Inf")},
		{"double_Inf", "dbl", "dcond", str("Inf")},
		{"double_minus_inf", "dbl", "dcond", str("-inf")},
		{"double_minus_Infinity", "dbl", "dcond", str("-Infinity")},
		{"double_Infinity", "dbl", "dcond", str("Infinity")},
		{"double_NaN", "dbl", "dcond", str("NaN")},
		{"double_nan", "dbl", "dcond", str("nan")},
		{"double_overflow", "dbl", "dcond", str("1e309")},
		{"double_finite_string", "dbl", "dcond", str("2.5")},
		{"double_finite_number", "dbl", "dcond", num(2.5)},
		{"double_above_bound", "dbl", "dcond", str("1000.5")},
		// GHSA-vqr9-86pc-9932: int outside int64.
		{"int_max", "int_max", "icond",
			str("9223372036854775807")},
		{"int_above_max", "int_max", "icond",
			str("9223372036854775808")},
		{"int_far_above", "int_max", "icond",
			str("99999999999999999999")},
		{"int_far_below", "int_max", "icond",
			str("-99999999999999999999")},
		{"int_huge_exponent", "int_max", "icond", str("1e309")},
		// uint now spans the whole uint64 range.
		{"uint_above_int64", "uint_big", "ucond",
			str("10000000000000000000")},
		{"uint_max", "uint_big", "ucond",
			str("18446744073709551615")},
		{"uint_above_max", "uint_big", "ucond",
			str("18446744073709551616")},
		{"uint_number_above_int64", "uint_big", "ucond", num(1e19)},
		{"uint_negative", "uint_big", "ucond", str("-5")},
		// A NaN the expression makes itself: a relation with a NaN
		// operand is false in cel-go, so the negation grants
		// (cel4postgres raised an error before 0.1.1).
		{"nan_relation_string", "nan_rel", "ncond", str("1.5")},
		{"nan_relation_number", "nan_rel", "ncond", num(2)},
	}

	type outcome struct {
		write checkResult
		tuple checkResult
		req   checkResult
	}
	got := map[string]map[string]outcome{}
	for _, sd := range bothSides(t, "condparam-numeric") {
		got[sd.name] = map[string]outcome{}
		store, model := setup(t, sd.client, numericParamDSL, []*openfgav1.TupleKey{
			tkc("doc:req", "dbl", "user:anne", "dcond", nil),
			tkc("doc:req", "int_max", "user:anne", "icond", nil),
			tkc("doc:req", "uint_big", "user:anne", "ucond", nil),
			tkc("doc:req", "nan_rel", "user:anne", "ncond", nil),
		})
		for _, c := range cases {
			var o outcome
			ctx := &structpb.Struct{
				Fields: map[string]*structpb.Value{"x": c.x},
			}
			o.req = doCheck(t, sd.client, store, model,
				"doc:req", c.rel, "user:anne", nil, ctx)

			obj := "doc:" + c.name
			tp := tk(obj, c.rel, "user:anne")
			tp.Condition = &openfgav1.RelationshipCondition{
				Name: c.cond, Context: ctx,
			}
			_, err := sd.client.Write(context.Background(),
				&openfgav1.WriteRequest{
					StoreId:              store,
					AuthorizationModelId: model,
					Writes: &openfgav1.WriteRequestWrites{
						TupleKeys: []*openfgav1.TupleKey{tp},
					},
				})
			if err != nil {
				s, _ := status.FromError(err)
				o.write = checkResult{code: int(s.Code()), err: err}
			} else {
				o.tuple = doCheck(t, sd.client, store, model,
					obj, c.rel, "user:anne", nil, nil)
			}
			got[sd.name][c.name] = o
		}
	}

	same := func(a, b checkResult) bool {
		return a.code == b.code && a.allowed == b.allowed &&
			(a.err == nil) == (b.err == nil)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, o := got["engine"][c.name], got["oracle"][c.name]
			t.Logf("oracle: req=%v write=%v tuple=%v",
				o.req, o.write, o.tuple)
			if !same(e.req, o.req) {
				t.Errorf("request context: engine %v, oracle %v",
					e.req, o.req)
			}
			if !same(e.write, o.write) {
				t.Errorf("tuple write: engine %v, oracle %v",
					e.write, o.write)
			}
			if !same(e.tuple, o.tuple) {
				t.Errorf("tuple context: engine %v, oracle %v",
					e.tuple, o.tuple)
			}
		})
	}
}
