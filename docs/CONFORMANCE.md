# Conformance

What "conformant" claims, what it excludes, and every knowing
divergence. The conformance target is **openfga/openfga v1.23.1**,
pinned everywhere at once — the compose oracle image, the corpus
the harness replays, and every source citation name the same
version and are bumped together or not at all. Every claim below
is backed by a test the suite runs against the live pinned
container; a divergence is *pinned from both sides*
(`conformance/pins_test.go`), so a gap upstream closes turns the
suite red and demands this file change in the same commit.

## Status

All planned v1 APIs are implemented. Current verified surface:

- Conditions/ABAC: the whole `abac_tests.yaml` corpus passes
  differentially for check, list_objects and list_users, apart
  from its `inline_expression_*` cases (PIN-EXPR-1), and
  upstream's own imported test runners (`tests/check`,
  `tests/listobjects`, `tests/listusers` at the pin — the YAML
  replays plus the generated matrix corpora, list_users
  sub-asserts included) run green against the engine through the
  SQL adapter. Conditions evaluate through cel4postgres under the
  `openfga` env (the `ipaddress` type and `in_cidr` registered via
  its registries); typed parameters convert per upstream's
  grammar; the tuple's condition context wins over the request
  context; a declared parameter missing from the merged context
  refuses (2000) before evaluation, whether or not the expression
  reads it (`TestConditionUnreferencedParameter`).

- `check` and `batch_check`: every non-condition case of the
  upstream YAML corpus (`consolidated_1_1_tests.yaml` +
  `abac_tests.yaml`) passes differentially against the oracle, in
  both the normal and contextual-tuples replay variants.
- `list_objects` and `streamed_list_objects`: every
  non-condition corpus case passes differentially, each returned
  object confirmed by a forward check; the default 1000-result
  cap is probed on both engines, and the streamed function is
  probed uncapped against upstream's `StreamedListObjects`. The
  caps are `fga.setting` rows (0 = unlimited), engine-tested
  only: the oracle's cap is fixed by its server flags. The
  engine mirrors upstream's measured envelope: reverse expansion
  charges no tuple-hop depth (a 100-link chain lists completely
  even where a forward check on the same chain refuses as too
  complex).
- `list_objects` returns complete results or an error — there is
  no deadline machinery, and it is verified that no corpus case
  depends on upstream's partial-results-on-deadline behaviour
  (a measured different-shape property).
- `list_users`: every corpus case passes differentially in both
  replay variants. The measured envelope the engine mirrors:
  exactly one user filter; userset filters are reflexive (every
  expansion node matching the filter emits itself); a wildcard
  survives concrete subtraction as an invisible exception
  (`user:*` minus `user:bob` answers `user:*`, and an
  intersection sibling cannot resurrect the excluded user); a
  wildcard subtrahend empties the result; depth refuses at a
  25-link ladder, as check does (PIN-DEPTH-1); a condition error
  on a relevant path fails the request immediately with 2000,
  while paths that cannot reach the filter type are pruned
  before their tuples (or conditions) are touched. Nested
  exclusion over a type-bound public wildcard (upstream's
  GHSA-h7w8-xr72-cv4r, fixed in v1.20.0: an excluded user
  reached through a userset leaked back) never leaked here; the
  fixed oracle and the engine agree on that family
  (`TestListUsersNestedWildcardExclusion`), apart from PIN-LU-1.
- Upstream's v1.23.0 advisories, each measured against the
  engine at the pin:
  - GHSA-m562-64rh-w5h6 (a conditioned wildcard beside a
    concrete user of the same type, reached through a userset or
    tuple-to-userset): the engine never answered wrongly; the
    cases upstream added to the corpus pass for check and
    list_objects.
  - GHSA-ff83-98vv-96mp (list_users with nested exclusions):
    the engine never over-granted. It under-granted one shape
    upstream added: a direct wildcard beside a userset whose own
    exclusion excepts a user (`[user:*, group#allowed]`) kept
    that exception; the direct wildcard now clears it, and
    compiled `__subjects` now keeps the subtract side's
    exceptions of a wildcard minus a wildcard. Three new cases
    differ in form only and join PIN-LU-1.
  - GHSA-vqr9-86pc-9932 (int/uint parameters outside their
    range): the engine refused out-of-range ints already; uint
    parameters now span the whole uint64 range, as upstream's
    do since the fix.
  - GHSA-jrgh-3793-rjvj (a double parameter spelled `"-Inf"`):
    the engine was affected. PostgreSQL's float parser accepts
    every infinity and NaN spelling, so `!(x > 1000.0)` granted;
    non-finite doubles now refuse at conversion, in request and
    tuple context and at write. `TestConditionParamNumericEdges`
    runs all of it differentially.
  - GHSA-637h-v79h-mvqf (an operand settled false at a deadline,
    or cached by a cancelled check): not reachable. The engine
    has no deadline or cross-call cache; `statement_timeout`
    cancels the statement, which no resolver handler catches
    (`TestDeadlineIsAnError`).
- Tuple `write`/`delete`: the full refusal matrix runs
  differentially (`TestWriteGateMatrix`) — the operation cap
  (2053), in-request duplicates across both lists (2004), the
  empty request (2003), existing-duplicate and missing-delete
  (2017), `on_duplicate`/`on_missing` "ignore" semantics
  including the condition-conflict Abort (gRPC 10,
  `TestWriteOnDuplicate`), implicit-tuple and wildcard-shape
  refusals, condition-context gates (control characters,
  undeclared parameters, uncoercible values), and the proto
  field-length limits, all against the live oracle. The
  attribution inventory `docs/write-causes.json` bijects every
  upstream write-path error construction site at the pin onto a
  disposition, CI-enforced (`TestWriteCausesInventory`): a pin
  bump or upstream reword turns the suite red.
- Model validation: the CONFIG-* matrix runs differentially with
  raw protos (`TestModelGateMatrix`) — reserved names, undefined
  types/relations/conditions in restrictions and rewrites,
  rewrite cycles, empty restriction lists, single-operand
  intersections and unions, the three tupleset rules, condition
  compile failures, condition key/name mismatches and the schema
  version gate, all refusing 2056 on both engines.
- `fga.read`: filtered listing runs differentially
  (`TestReadDifferential`) — the measured filter rule (object
  type required plus id-or-user), keyset pagination on ulid
  (default page 50, max 100), and the invalid-token refusal
  (2007) match upstream; the token-to-filter binding is a pinned
  refusing divergence (below).
- `expand`: no upstream corpus exists; the differential suite
  (`TestExpandDifferential`) covers every operator tree shape,
  wildcard and userset leaves, TTU fan-out, contextual tuples,
  the measured no-condition-evaluation property (an unmet-able
  conditioned tuple still appears), and the all-2000 error
  surface including undefined type/relation (unlike
  check's 2021/2022). Users lists compare order-insensitively:
  upstream's TTU computed list follows tuple order, the engine's
  ulid order.
- Real-world sweep: 38 production-shaped models (the openfga
  sample stores plus tsfga's large fixtures — theopenlane is
  1054 DSL lines) are written to both engines and swept with a
  seeded differential sample of checks and list_objects per
  fixture (`TestRealWorldModels`), refusals compared as
  outcomes.
- Condition-error scoping follows upstream's filtered-iterator
  rule, from source and probes at the pin
  (`internal/iterator/filter.go`): a held
  condition error is scoped per model-graph edge and dropped
  when any row of that edge passes its filter; list_objects
  walks only the subgraph between the user and the target, so
  conditions on unreachable edges never evaluate.

## Exclusions (out of v1 scope)

Read-changes, the assertions API, the
read-models API and its paging (`ReadAuthorizationModels`), the
HTTP/gRPC layer, DSL parsing in-engine (DSL→JSON stays in the
harness), store-level auth and multi-tenant isolation machinery.

Inline conditions (`[user with $expression]`, upstream's
experimental `inline_expressions` feature, off by default) are not
supported: a model using one is refused at write with 2000
(PIN-EXPR-1). The corpus's `inline_expression_*` cases are skipped
by name in the replays and the imported runners, and every skip is
printed in the run's skip register
(`TestImportedRunnerExclusions` lists the runner ones).

## Pinned divergences

Direction vocabulary: **refusing** = fga4postgres refuses what
upstream accepts (the safe direction); **granting** is the
reverse (none should exist, by policy; PIN-COST-1 is one the
engine cannot close by itself); **different-boundary** = both
sides refuse, at different limits; **different answer** = both
sides answer, in a different form.

| id | divergence | direction | pinned by |
|----|-----------|-----------|-----------|
| PIN-ID-1 | Object/subject ids must be uuids; upstream accepts nearly arbitrary strings (`anne`, `café`, 300-char ids) | refusing | TestPinnedIDDomain |
| PIN-ID-2 | Only canonical lower-case hyphenated uuid spelling; upstream treats other spellings as distinct opaque ids | refusing | TestPinnedIDDomain |
| PIN-ID-3 | The nil uuid is the wildcard storage sentinel and refused as an id | refusing | TestPinnedIDDomain |
| PIN-ID-4 | Store/model ids are uuidv7; upstream-shaped ULID ids are refused as not-found, and ids never transfer between engines | refusing | TestPinnedULIDModelID |
| PIN-READ-1 | A read continuation token reused under a changed filter is refused (2007); upstream's positional token silently continues at that offset under the new filter | refusing | TestPinnedReadTokenFilter |
| PIN-CTX-1 | The condition-context write boundary is 32768 bytes of jsonb-normalized text; upstream's is 32768 proto bytes — number-heavy contexts refuse here and pass there, near-boundary strings flip at slightly different lengths | different-boundary | TestPinnedContextBoundary |
| PIN-LU-1 | `list_users` of a wildcard minus a nested exclusion that removes nobody (`everyone but not (banned but not suspended)`, bob both banned and suspended): upstream lists `user:bob` beside `user:*`, the engine `user:*` alone. Both grant bob; the form differs, not who has access (measured identically at v1.19.0). The v1.23.1 corpus asserts the same form in three cases (`pinLU1Cases`), which the replay holds to it: both answers hold the wildcard and the engine's check grants every user it leaves out | different answer | TestPinnedListUsersRedundantUser, TestListUsersCorpus |
| PIN-COST-1 | **Granting, accepted until cel4postgres closes it ([emfga/cel4postgres#16](https://github.com/emfga/cel4postgres/issues/16)).** Upstream evaluates every condition under a runtime CEL cost limit of 100 and refuses 2000 past it — through the expression (nested comprehensions) or its inputs (a 20000-character string given to `contains`; 5000 sufficed before cel-go v0.33). cel4postgres has no cost accounting, so the engine evaluates and answers | granting | TestPinnedConditionCostLimit |
| PIN-EXPR-1 | Inline conditions (`[user with $expression]`): upstream with the experimental `inline_expressions` flag accepts the model and evaluates the CEL expression each tuple carries, and its v1.23.1 corpus exercises that. The engine refuses any such model at write with 2000, as stock upstream (flag off, the oracle's configuration) does; the oracle refusing too is asserted, so the pin turns red if upstream turns the feature on by default | refusing | TestPinnedInlineExpressionRefused |
| PIN-DEPTH-1 | Upstream picks a check strategy per relation: its default resolver refuses the 25th dispatch, its recursive resolver (simple self-recursive relations, chosen from the weighted graph) admits it and refuses the 26th. The engine refuses the 25th dispatch on every relation, so on recursive-resolver relations it answers 2002 exactly at 25 dispatches where upstream grants; on default-resolver relations both sides agree (`TestProbeDefaultResolverBoundary`). Past the boundary upstream's recursive path may also answer an absent user false at any depth on a minimal store, where the engine refuses 2002. The engine never grants where upstream refuses; its limit is a constant matching upstream's default resolve-node limit of 25 | refusing | TestPinnedDeepRecursionStrategy |

Condition-layer divergences (measured or by construction; none
corpus-visible):

- **Accepting at model write**: a condition with type errors (a
  parse-clean expression misusing its parameters) is accepted at
  `write_authorization_model` and refused at evaluation instead —
  cel4postgres's checker has no declared-variable support.
  Upstream's CEL cost-limit-100 write refusal is likewise not
  reproduced (no interpreter cost accounting); cel4postgres's
  100KB expression cap still applies. Two further members of the
  same family: upstream's whole-model entrypoint analysis ("no
  entrypoints defined") is not reproduced, and a TTU whose
  computed relation is undefined on every linked type is stored
  rather than refused (resolution answers false, the measured
  semantic). Upstream's model size limit is also not reproduced
  (corpus-invisible). These accepting-direction divergences
  concern which *models* are storable, never which authorization
  answers are given.
- **Inherited from cel4postgres**: `matches()` runs on POSIX ARE
  rather than RE2; strings cannot contain U+0000 (a Postgres
  substrate limit); plus its measured divergence list.
- **No cost accounting** (PIN-COST-1). To close it, cel4postgres
  has to track runtime evaluation cost against a caller-set
  limit, close enough to cel-go's actual-cost model that the 100
  boundary agrees, and report an exceeded limit as a distinct
  error the engine maps to 2000 — tracked as
  [emfga/cel4postgres#16](https://github.com/emfga/cel4postgres/issues/16).
- **Sibling-object condition errors (not pinnable)**:
  upstream's user-first iteration can surface a 2000 condition
  error from a conditioned tuple on an object structurally
  outside the query (measured on the market fixture), and does
  so NONDETERMINISTICALLY — the same request on the same store
  sometimes answers false instead. The engine always answers
  plain false there. Because the oracle side is racy, this
  class cannot be pinned two-sided; the real-world sweep
  tolerates false-vs-2xxx disagreements in both directions and
  logs each instance, and never tolerates a true-vs-anything
  disagreement.

## Product properties beyond upstream

- `batch_check` answers are mutually consistent: one SQL statement
  is one snapshot, where upstream's concurrent goroutines may see
  interleaved writes.
- PostgreSQL 18+ is the platform floor (native `uuidv7()`); this
  is a platform bound, not a semantic divergence.
- `fga.delete_tuples` (`docs/INSTALL.md`, "Deleting tuples in
  bulk") is an additive surface upstream does not have: a delete
  by filter, anchored on a subject or an object, that returns the
  deleted rows. With no upstream counterpart there is nothing to
  compare it with; conformance/delete_tuples_test.go pins its own
  contract. `fga.write`'s deletes run through the same delete and
  keep upstream's semantics, which the corpus and the write probes
  check.
- Compiled relations (`docs/INSTALL.md`, "Compiled relations") are
  an additive surface upstream does not have: per-relation SQL
  functions an application calls inside its own queries. They make
  no claim of their own beyond answering exactly as the generic
  engine does, and that is what the suite checks: the
  check, list_objects and list_users corpora replay in two more
  modes (`compiled`, `compiledCtxTuples`) in which every assertion
  is answered by the generated function and compared with the
  corpus expectation and the oracle. A relation answered by the
  generic resolver instead is printed with its reason, like any
  other skip. `__subjects` returns a final list (wildcards
  expanded over a registered subject table, exclusions applied),
  which upstream's `ListUsers` does not, so its wildcard cases are
  compared with a per-subject `check` rather than with the
  oracle's `{wildcard}` answer. So are cases whose data holds a
  wildcard the answer does not show (an intersection or exclusion
  above it removes it): the functions compose final lists, so an
  operand's wildcard still needs the subject source an
  application registers for such a type. For an opted-in store, `check`,
  `batch_check`, `list_objects` and `streamed_list_objects` on the
  latest model are answered through these functions and replay
  through the same corpora; `list_users` is not, so its response
  keeps upstream's shape.
