# Agent Note: a repocheck lint keeps float test checks failing on NaN

Status: implemented

## Problem

Every ordered comparison with NaN is false, so `if math.Abs(got-want) > tol { t.Errorf(...) }` passes when the code under test returns NaN. [The #5017 note](2026-12-24-nan-failing-tolerance-checks-5017.md) gave such checks the negated form `!(math.Abs(got-want) <= tol)`, and #5033, #5043, #5047, #5049, #5053, #5055, #5058, #5074, #5089 and #5102 converted every package, examples, templates and tools. Nothing stopped a new test, or a cleanup that "simplifies" `!(d <= tol)` back to `d > tol`, from reopening the hole. The reviews of #5043 and #5055 also showed where the mechanical rewrite went too far: negating a comparison that classifies a value, rather than checks it, only moves NaN from one bucket to another.

## Decision

`internal/repocheck`'s `TestFloatChecksFailOnNaN` fails on a float ordering comparison (`<`, `<=`, `>`, `>=` with both operands of float type, not both NaN-free: a constant, or the value of a range over a composite literal of constants that the loop never assigns) that is reachable from an if condition through parentheses, `&&` and `||`, when:

- the if body only fails the test: calls to `Error`, `Errorf`, `Fatal`, `Fatalf`, `Fail` or `FailNow` on a value whose type comes from package `testing` (`*testing.T`, `testing.TB` and the like), with `Log`, `Logf` and `Helper` calls allowed beside them, optionally followed by `return`, `continue` or `break`;
- the if has no else branch that can fail too;
- neither the condition nor an earlier arm of its if/else-if chain calls `math.IsNaN` on an operand spelled the same way, conversions such as `float64(x)` aside (an earlier arm counts only when the call is reachable through parentheses and `||`, so the else-if runs only for a non-NaN value), and no earlier if of the same block, `if math.IsNaN(d) { t.Fatal(...) }` or one that returns, already stops NaN before the check. A `math.IsNaN` under `!` guards nothing; an earlier if guards only when its body fails or leaves unconditionally, and stops guarding at a statement that assigns, declares or takes the address of a variable the tested expression reads, or, for a field, element or call result, at any call other than a testing method, a conversion, a builtin or a package math function. A variable declared in that if's init statement guards nothing after it.

It also fails on a running maximum or minimum that skips NaN: an if in a loop whose body only assigns (an index or count may be assigned beside it), whose condition compares a value with a variable declared outside the loop and assigns that value to it (`if d > worst { worst = d }`, `if v < lo { lo = v }`), and whose variable a later check in the function reads, unless the condition or an earlier statement of the block tests the value with `math.IsNaN`. The fix is `if math.IsNaN(d) || d > worst`, so the running value becomes NaN and the check fails; a clamp against a constant, or outside a loop, is not an accumulator. #5102's review found four such accumulators the rewrites had missed (with an `if` init statement, a companion index assignment or a compound condition), and #5117 converted the rest.

Everything else is a classifier and keeps its form: an if whose body also sets a flag, counts, assigns or runs further assertions, an if/else whose both branches assert, and every switch case. Where such a classifier reads a value from the code under test, the test fails on NaN explicitly before it, as #5089 does. A comparison that only selects which cases a check applies to is never negated: on NaN-free test inputs, such as the positive damping ratio over a literal list in `pkg/tween`'s spring tests, it is not reported at all, and any other `&&` operand is reported with a message that offers the negated form only for a failure condition and otherwise asks for an outer if around the check, which the rule treats as a classifier, or a `math.IsNaN` test of the operand.

The test lists the workspace's test packages with `go list -e -export -deps -test -json` over the root module and the examples, template, tools and launcherassets modules, and type-checks each test package with `go/types` against the compiler's export data (the same loader as the documentation sample check), so integer and `Duration` comparisons are told apart from float ones. `TestFloatChecksFailOnNaNFixture` runs the same check on `internal/repocheck/testdata/nancheck`, whose lines marked `// want` must be reported and whose other comparisons, one per exempt shape, must not.

The light CI lane skips `TestFloatChecksFailOnNaN`: it compiles the whole workspace and reads no document, and a documentation-only change cannot add a test.

## Alternatives considered

### A `go/analysis` analyzer run through `go vet -vettool` or staticcheck

It is the standard home for such a check and would run per package with caching. But it needs `golang.org/x/tools` as a dependency of the root module, and the repository keeps its custom checks as repocheck tests on the standard library; the throwaway scanner that drove the rewrites used `go/packages` from outside the repository for the same reason.

### A syntactic check without type information

It would be fast and need no compilation. But it cannot tell `float64` from `int` or `time.Duration`, and integer comparisons outnumber float ones in tests; it would either flag thousands of safe comparisons or need a name-based heuristic that misses real ones.

### Also flag comparisons whose branch returns an error, or calls a helper that fails

The rewrites converted `if got > want+tol { return fmt.Errorf(...) }` in comparison helpers too. Flagging those needs to know whether the error reaches a test failure, and flagging helper calls needs to know which helpers fail; both invite false positives in production-like helpers inside test files. The lint covers the direct form, which is where new checks are written.

### Check every GOOS and build tag

The scan that drove the rewrites ran as linux, windows, js/wasm and with the gallery and release tags. Repeating that in the test would multiply its compile time; it runs on each CI host instead (Linux and Windows in the full lane, macOS nightly), which covers the platform-specific test files those jobs compile.

## Consequences

- A float tolerance check whose body fails the test, written without NaN handling, fails CI with the position and the negated form to write.
- Classifier comparisons stay readable, and the rule matches what reviewers asked for in #5043 and #5055; the cost is that a NaN reaching a classifier is only caught where an explicit `math.IsNaN` check precedes it.
- The full lane's repocheck run compiles export data for every workspace package, including examples and templates that the root `./...` does not reach; most of it is shared with the test build's cache.
- Comparisons in returned-error helpers, in helper-wrapped failures and in files built only for js/wasm or the gallery and release tags are not enforced. Neither is an accumulator whose value reaches a check only through a return or another variable (`maxErr := worstDiff(a, b)`), since telling such helpers from geometry that skips NaN on purpose, like a slab intersection, needs more than one function.
