// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

// Every expected result below comes from HashiCorp's public documentation
// of the functions a .policy.hcl file may call, or, where the documentation
// is silent, from the fail-closed choices recorded on GitHub issue #2496.
// Each case names its source.

import (
	"sort"
	"strings"
	"testing"
)

const (
	docAllTrue           = "https://developer.hashicorp.com/terraform/policy/reference/functions/alltrue"
	docAnyTrue           = "https://developer.hashicorp.com/terraform/policy/reference/functions/anytrue"
	docContainsSubstring = "https://developer.hashicorp.com/terraform/policy/reference/functions/contains_substring"
	docRegexMatch        = "https://developer.hashicorp.com/terraform/policy/reference/functions/regex_match"
	docSemverCmp         = "https://developer.hashicorp.com/terraform/policy/reference/functions/semvercmp"
	docSemverConstraint  = "https://developer.hashicorp.com/terraform/policy/reference/functions/semverconstraint"
	docValueToString     = "https://developer.hashicorp.com/terraform/policy/reference/functions/valuetostring"
	docGetDataSource     = "https://developer.hashicorp.com/terraform/policy/reference/functions/getdatasource"
	docGetHTTPRequest    = "https://developer.hashicorp.com/terraform/policy/reference/functions/gethttprequest"
	docOperators         = "https://developer.hashicorp.com/terraform/policy/reference/operators"
)

// fnSubject is the resource every function case is evaluated against.
var fnSubject = map[string]any{
	"name":          "web-prod-01",
	"instance_type": "t3.micro",
	"tags":          map[string]any{"Environment": "production", "Owner": "platform"},
	"cidrs":         []any{"10.0.0.0/16", "0.0.0.0/0"},
	"password":      "hunter2",
	"count":         3,
}

// fnPolicy wraps one condition in a resource policy over fnSubject.
func fnPolicy(cond string) string {
	return awsProviders + `
resource_policy "aws_instance" "fn" {
  enforce {
    condition     = ` + cond + `
    error_message = "condition failed"
  }
}
`
}

func fnPlan(t *testing.T) []byte {
	return planJSON(t, rc{
		address: "aws_instance.fn", typ: "aws_instance", actions: []string{"create"},
		after:          fnSubject,
		afterSensitive: map[string]any{"password": true},
	})
}

// holds asserts that cond evaluates to true.
func holds(t *testing.T, source, cond string) {
	t.Helper()
	res, err := run(t, map[string]string{"p.policy.hcl": fnPolicy(cond)}, fnPlan(t))
	if err != nil {
		t.Errorf("%s: %s: unexpected error: %s", source, cond, err)
		return
	}
	if len(res.Denials) != 0 {
		t.Errorf("%s: %s: expected true, got false", source, cond)
	}
}

// errs asserts that evaluating cond is an error containing want.
func errs(t *testing.T, source, cond, want string) {
	t.Helper()
	_, err := run(t, map[string]string{"p.policy.hcl": fnPolicy(cond)}, fnPlan(t))
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: %s: expected an error containing %q, got %v", source, cond, want, err)
	}
}

func TestPolicyFunctions(t *testing.T) {
	// Source: docAllTrue: true if all elements are true, or the list is
	// empty; false if any is false; null evaluates to false; any other
	// non-boolean element is an error.
	holds(t, docAllTrue, `core::alltrue([true, true])`)
	holds(t, docAllTrue, `core::alltrue([])`)
	holds(t, docAllTrue, `!core::alltrue([true, false])`)
	holds(t, docAllTrue, `!core::alltrue([true, null])`)
	errs(t, docAllTrue, `core::alltrue([true, "x"])`, "core::alltrue")
	// Source: docAllTrue, "Check all tags are present", with the page's
	// keys, contains and join.
	holds(t, docAllTrue, `core::alltrue([for tag in ["Environment", "Owner"] : core::contains(core::keys(attrs.tags), tag)])`)
	holds(t, docAllTrue, `!core::alltrue([for tag in ["Environment", "Project"] : core::contains(core::keys(attrs.tags), tag)])`)

	// Source: docAnyTrue: true if any element is true; an empty list is
	// false; nulls are ignored; any other non-boolean element is an error.
	holds(t, docAnyTrue, `core::anytrue([false, true])`)
	holds(t, docAnyTrue, `!core::anytrue([])`)
	holds(t, docAnyTrue, `!core::anytrue([false, null])`)
	holds(t, docAnyTrue, `core::anytrue([null, true])`)
	errs(t, docAnyTrue, `core::anytrue([false, 1])`, "core::anytrue")
	// Source: docAnyTrue, "Check for any public access".
	holds(t, docAnyTrue, `core::anytrue([for c in attrs.cidrs : c == "0.0.0.0/0"])`)

	// Source: docContainsSubstring.
	holds(t, docContainsSubstring, `core::contains_substring(attrs.name, "prod")`)
	holds(t, docContainsSubstring, `!core::contains_substring(attrs.name, "staging")`)
	// Source: docContainsSubstring, "Check for case-insensitive substring".
	holds(t, docContainsSubstring, `core::contains_substring(core::lower("WEB-PROD"), "prod")`)

	// Source: docRegexMatch: Go regular expression syntax; an invalid
	// pattern is an error.
	holds(t, docRegexMatch, `core::regex_match(attrs.name, "^[a-z]+-(dev|prod)-[0-9]{2}$")`)
	holds(t, docRegexMatch, `!core::regex_match(attrs.name, "^staging")`)
	holds(t, docRegexMatch, `core::regex_match("1.2.3", "^\\d+\\.\\d+\\.\\d+$")`)
	holds(t, docRegexMatch, `core::regex_match("TEMP-role", "(?i)(test|temp)")`)
	errs(t, docRegexMatch, `core::regex_match(attrs.name, "(")`, "invalid regular expression")

	// Source: docSemverCmp: -1 when the first is older, 0 when the same, 1
	// when newer; an invalid semver is an error. Pre-release ordering and
	// build metadata follow semantic versioning, which the page links
	// (https://semver.org).
	holds(t, docSemverCmp, `core::semvercmp("1.2.3", "1.10.0") == -1`)
	holds(t, docSemverCmp, `core::semvercmp("2.1.3", "2.1.3") == 0`)
	holds(t, docSemverCmp, `core::semvercmp("2.0.0", "1.99.99") == 1`)
	holds(t, docSemverCmp, `core::semvercmp("1.4.5-alpha", "1.4.5") == -1`)
	holds(t, docSemverCmp, `core::semvercmp("1.4.5-alpha", "1.4.5-beta.1") == -1`)
	holds(t, docSemverCmp, `core::semvercmp("1.4.5-beta.2", "1.4.5-beta.11") == -1`)
	holds(t, docSemverCmp, `core::semvercmp("1.4.5+20130313144700", "1.4.5") == 0`)
	holds(t, docSemverCmp, `core::semvercmp("1.4.5-beta+exp.sha.5114f85", "1.4.5-beta") == 0`)
	errs(t, docSemverCmp, `core::semvercmp("1.2", "1.2.0") == 0`, "not a semantic version")
	errs(t, docSemverCmp, `core::semvercmp("v1.2.0", "1.2.0") == 0`, "not a semantic version")

	// Source: docSemverConstraint, "Common constraint operators".
	holds(t, docSemverConstraint, `core::semverconstraint("1.2.3", "= 1.2.3")`)
	holds(t, docSemverConstraint, `!core::semverconstraint("1.2.3", "!= 1.2.3")`)
	holds(t, docSemverConstraint, `core::semverconstraint("1.2.4", "> 1.2.3")`)
	holds(t, docSemverConstraint, `core::semverconstraint("1.2.3", ">= 1.2.3")`)
	holds(t, docSemverConstraint, `core::semverconstraint("1.2.2", "< 1.2.3")`)
	holds(t, docSemverConstraint, `core::semverconstraint("1.2.3", "<= 1.2.3")`)
	holds(t, docSemverConstraint, `core::semverconstraint("1.2.9", "~> 1.2.3")`)
	holds(t, docSemverConstraint, `!core::semverconstraint("1.3.0", "~> 1.2.3")`)
	holds(t, docSemverConstraint, `core::semverconstraint("1.5.0", ">= 1.0.0, < 2.0.0")`)
	holds(t, docSemverConstraint, `!core::semverconstraint("2.0.0", ">= 1.0.0, < 2.0.0")`)
	// Source: docSemverConstraint, "Use pessimistic constraint":
	// ~> 4.50.0 means >= 4.50.0, < 4.51.0.
	holds(t, docSemverConstraint, `core::semverconstraint("4.50.7", "~> 4.50.0") && !core::semverconstraint("4.51.0", "~> 4.50.0")`)
	// The documentation does not say what an invalid version or constraint
	// does; both fail closed with an error (issue2496).
	errs(t, issue2496, `core::semverconstraint("five", ">= 1.0.0")`, "not a semantic version")
	errs(t, issue2496, `core::semverconstraint("1.0.0", "about 1")`, "not a version constraint")

	// Source: docValueToString: primitives as they are, complex values as
	// indented JSON, (unknown) and (null).
	holds(t, docValueToString, `core::valuetostring("t3.micro") == "t3.micro"`)
	holds(t, docValueToString, `core::valuetostring(3) == "3"`)
	holds(t, docValueToString, `core::valuetostring(true) == "true"`)
	holds(t, docValueToString, `core::valuetostring(null) == "(null)"`)
	holds(t, docValueToString, `core::valuetostring(attrs.tags) == "{\n  \"Environment\": \"production\",\n  \"Owner\": \"platform\"\n}"`)
	holds(t, docValueToString, `core::valuetostring(["a", 1]) == "[\n  \"a\",\n  1\n]"`)
}

func TestValueToStringUnknown(t *testing.T) {
	// Source: docValueToString, "Handle unknown values": an attribute
	// computed at apply renders as (unknown). The enforce block passes, so
	// its info_message is a warning (issue2496).
	src := awsProviders + `
resource_policy "aws_instance" "handle_unknown" {
  locals {
    private_ip_str = core::valuetostring(attrs.private_ip)
  }

  enforce {
    condition    = true
    info_message = "Instance private IP: ${local.private_ip_str}"
  }
}
`
	res := mustRun(t, src, planJSON(t, rc{address: "aws_instance.i", typ: "aws_instance", actions: []string{"create"},
		after: map[string]any{}, afterUnknown: map[string]any{"private_ip": true}}))
	counts(t, res, 0, 1)
	if res.Warnings[0].Message != "info: Instance private IP: (unknown)" {
		t.Fatalf("unexpected warning %+v", res.Warnings[0])
	}
}

func TestLibraryFunctions(t *testing.T) {
	// Source: docFunctions, "Terraform library functions": each is called
	// in the core namespace, and does what its one-line description says.
	src := docFunctions

	// Numeric functions.
	holds(t, src, `core::abs(-3) == 3`)
	holds(t, src, `core::ceil(4.1) == 5`)
	holds(t, src, `core::floor(4.9) == 4`)
	holds(t, src, `core::log(8, 2) == 3`)
	holds(t, src, `core::max(1, 7, 3) == 7`)
	holds(t, src, `core::min(4, 2, 9) == 2`)
	holds(t, src, `core::parseint("ff", 16) == 255`)
	holds(t, src, `core::pow(2, 10) == 1024`)
	holds(t, src, `core::signum(-5) == -1`)

	// String functions.
	holds(t, src, `core::chomp("a\n") == "a"`)
	holds(t, src, `core::endswith(attrs.name, "-01")`)
	holds(t, src, `core::format("%s-%d", "web", 2) == "web-2"`)
	holds(t, src, `core::formatdate("YYYY-MM-DD", "2026-12-20T10:00:00Z") == "2026-12-20"`)
	holds(t, src, `core::indent(2, "a\nb") == "a\n  b"`)
	holds(t, src, `core::join(", ", ["a", "b"]) == "a, b"`)
	holds(t, src, `core::lower("ABC") == "abc"`)
	holds(t, src, `core::regex("[0-9]+", attrs.name) == "01"`)
	holds(t, src, `core::length(core::regexall("[a-z]+", attrs.name)) == 2`)
	holds(t, src, `core::split("/", "hashicorp/aws")[0] == "hashicorp"`)
	holds(t, src, `core::startswith(attrs.name, "web-")`)
	holds(t, src, `core::strrev("abc") == "cba"`)
	holds(t, src, `core::substr(attrs.name, 4, 4) == "prod"`)
	holds(t, src, `core::title("hello world") == "Hello World"`)
	holds(t, src, `core::trim("?!a?!", "!?") == "a"`)
	holds(t, src, `core::trimprefix("web-01", "web-") == "01"`)
	holds(t, src, `core::trimspace("  a  ") == "a"`)
	holds(t, src, `core::trimsuffix("web-01", "-01") == "web"`)
	holds(t, src, `core::upper("abc") == "ABC"`)

	// Collection functions.
	holds(t, src, `core::can(attrs.tags.Environment) && !core::can(attrs.tags.Missing)`)
	holds(t, src, `core::length(core::chunklist([1, 2, 3], 2)) == 2`)
	holds(t, src, `core::coalescelist([], ["a"])[0] == "a"`)
	holds(t, src, `core::length(core::compact(["a", "", null])) == 1`)
	holds(t, src, `core::length(core::concat(["a"], ["b", "c"])) == 3`)
	holds(t, src, `core::contains(attrs.cidrs, "0.0.0.0/0")`)
	holds(t, src, `core::length(core::distinct(["a", "a", "b"])) == 2`)
	holds(t, src, `core::element(["a", "b"], 3) == "b"`)
	holds(t, src, `core::length(core::flatten([["a"], ["b", "c"]])) == 3`)
	holds(t, src, `core::formatlist("x-%s", ["a", "b"])[1] == "x-b"`)
	holds(t, src, `core::keys({b = 1, a = 2})[0] == "a"`)
	holds(t, src, `core::length(attrs.tags) == 2`)
	holds(t, src, `core::merge({a = 1}, {b = 2}).b == 2`)
	holds(t, src, `core::one(["a"]) == "a" && core::one([]) == null`)
	errs(t, src, `core::one(["a", "b"]) == "a"`, "one")
	holds(t, src, `core::length(core::range(3)) == 3`)
	holds(t, src, `core::reverse(["a", "b"])[0] == "b"`)
	holds(t, src, `core::length(core::setintersection(["a", "b"], ["b", "c"])) == 1`)
	holds(t, src, `core::length(core::setproduct(["a", "b"], ["x", "y"])) == 4`)
	holds(t, src, `core::contains(core::setsubtract(["a", "b"], ["b"]), "a")`)
	holds(t, src, `core::length(core::setunion(["a"], ["b"])) == 2`)
	holds(t, src, `core::slice(["a", "b", "c"], 1, 2)[0] == "b"`)
	holds(t, src, `core::sort(["b", "a"])[0] == "a"`)
	holds(t, src, `core::length(core::tolist(["a", "b"])) == 2`)
	holds(t, src, `core::length(core::toset(["a", "a"])) == 1`)
	holds(t, src, `core::contains(core::values({a = "x"}), "x")`)
	holds(t, src, `core::zipmap(["a"], [1]).a == 1`)

	// Encoding and decoding functions.
	holds(t, src, `core::csvdecode("a,b\n1,2")[0].b == "2"`)
	holds(t, src, `core::jsondecode("{\"a\":[1]}").a[0] == 1`)
	holds(t, src, `core::jsonencode({a = 1}) == "{\"a\":1}"`)
	holds(t, src, `core::yamldecode("a: 1").a == 1`)
	holds(t, src, `core::yamlencode({a = 1}) == "\"a\": 1\n"`)

	// Type conversion and inspection functions. The plan marks password
	// sensitive (after_sensitive), so issensitive sees it.
	holds(t, src, `core::issensitive(attrs.password) && !core::issensitive(attrs.name)`)
	holds(t, src, `!core::issensitive(core::nonsensitive(attrs.password))`)
	holds(t, src, `core::issensitive(core::sensitive("x"))`)
	holds(t, src, `core::type("a") == "string" && core::type(1) == "number" && core::type(true) == "bool"`)

	// Terraform-specific functions.
	holds(t, src, `core::timeadd("2026-01-01T00:00:00Z", "1h") == "2026-01-01T01:00:00Z"`)
	holds(t, src, `core::timecmp("2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z") == -1`)
	holds(t, src, `core::timecmp(core::timestamp(), "2026-01-01T00:00:00Z") >= 0`)
	holds(t, src, `core::try(attrs.tags.Missing, "fallback") == "fallback"`)
}

func TestEveryDocumentedFunctionIsReadOrRefused(t *testing.T) {
	// Source: docFunctions lists these names. Each is either supported or
	// refused by name (issue2496).
	documented := []string{
		"alltrue", "anytrue", "contains_substring", "getresources", "getdatasource", "gethttprequest",
		"regex_match", "semvercmp", "semverconstraint", "valuetostring",
		"abs", "ceil", "floor", "log", "max", "min", "parseint", "pow", "signum",
		"chomp", "endswith", "format", "formatdate", "indent", "join", "lower", "regex", "regexall",
		"split", "startswith", "strrev", "substr", "title", "trim", "trimprefix", "trimspace", "trimsuffix", "upper",
		"can", "chunklist", "coalescelist", "compact", "concat", "contains", "distinct", "element", "flatten",
		"formatlist", "keys", "length", "merge", "one", "range", "reverse", "setintersection", "setproduct",
		"setsubtract", "setunion", "slice", "sort", "tolist", "toset", "values", "zipmap",
		"csvdecode", "jsondecode", "jsonencode", "yamldecode", "yamlencode",
		"issensitive", "nonsensitive", "sensitive", "type",
		"timeadd", "timecmp", "timestamp", "try",
	}
	seen := map[string]bool{}
	for _, name := range documented {
		full := "core::" + name
		seen[full] = true
		_, refused := refusedFunctions[full]
		if supportedFunctions[full] == refused {
			t.Errorf("%s: supported=%v refused=%v; it must be exactly one", full, supportedFunctions[full], refused)
		}
	}
	// Nothing outside the documented list is supported.
	var extra []string
	for name := range supportedFunctions {
		if !seen[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	if len(extra) > 0 {
		t.Errorf("functions supported but not documented: %v", extra)
	}
}

func TestRefusedFunctions(t *testing.T) {
	plan := planJSON(t)
	// Source: docGetHTTPRequest, "Basic HTTP request". The maintainer's
	// decision on issue2496: refused by name, as the Rego evaluator refuses
	// builtins that reach the network.
	mustFail(t, awsProviders+`
locals {
  response = core::gethttprequest("https://api.example.com/health", {})
}

resource_policy "aws_instance" "api_health_check" {
  enforce {
    condition     = local.response.statusCode == 200
    error_message = "External API health check failed with status: ${local.response.statusCode}"
  }
}
`, plan, `"core::gethttprequest" is refused`)

	// Source: docGetDataSource, "Retrieve a Lambda function by name": the
	// function passes the configuration to the provider. An evaluator built
	// without a data-source reader (no -policy-data-sources, and
	// policy-check) refuses it by name (issue2496, issue2497).
	mustFail(t, awsProviders+`
locals {
  function = core::getdatasource("aws_lambda_function", {
    function_name = "example-function"
  })
}

resource_policy "aws_lambda_permission" "function_exists" {
  enforce {
    condition     = local.function != null
    error_message = "Lambda function 'example-function' must exist before creating permissions."
  }
}
`, plan, `"core::getdatasource" is refused`)

	// A refused function inside core::try is still refused: the check is
	// on the text of the file, not on what runs (issue2496, fail closed).
	// Without a reader that holds for core::getdatasource too (issue2497).
	// Source: docGetDataSource, "Use with conditional logic".
	mustFail(t, awsProviders+`
locals {
  kms_key = core::try(
    core::getdatasource("aws_kms_key", {
      key_id = "alias/my-key"
    }),
    null
  )
}
resource_policy "aws_ebs_volume" "encryption_check" {
  enforce {
    condition     = attrs.encrypted == true
    error_message = "EBS volumes must be encrypted."
  }
}
`, plan, "core::getdatasource")
}

func TestOperators(t *testing.T) {
	// Source: docOperators: arithmetic, comparison and logical operators.
	holds(t, docOperators, `1 + 2 == 3 && 5 - 1 == 4 && -1 < 0 && 2 * 3 == 6 && 6 / 3 == 2 && 7 % 3 == 1`)
	holds(t, docOperators, `1 != 2 && 1 < 2 && 2 > 1 && 1 <= 1 && 1 >= 1`)
	holds(t, docOperators, `(true && !false) || false`)
}

func TestSensitiveValuesFlowThroughEvaluation(t *testing.T) {
	// Values marked sensitive by after_sensitive are read like any other
	// value: compared, traversed, filtered on by core::getresources and
	// rendered into messages (the caller redacts them). Source: docFunctions,
	// core::issensitive; issue2478, "Secrets".
	src := awsProviders + `
locals {
  tagged = core::getresources("aws_instance", { tags = { env = "prod" } })
}
resource_policy "aws_instance" "x" {
  enforce {
    condition     = attrs.tags.env == "prod" && core::length(local.tagged) == 1 && core::issensitive(attrs.tags)
    error_message = "tags ${attrs.tags.env}"
  }
  enforce {
    condition     = attrs.secret_list[0] == "nope"
    error_message = "secret ${attrs.secret_list[0]}"
  }
  enforce {
    condition     = attrs.pending == "x"
    error_message = "pending"
  }
}
`
	plan := planJSON(t, rc{
		address: "aws_instance.i", typ: "aws_instance", actions: []string{"create"},
		after:          map[string]any{"tags": map[string]any{"env": "prod"}, "secret_list": []any{"s3cr3t"}},
		afterUnknown:   map[string]any{"pending": true},
		afterSensitive: map[string]any{"tags": true, "secret_list": []any{true}, "pending": true},
	})
	res := mustRun(t, src, plan)
	counts(t, res, 2, 0)
	if res.Denials[0].Message != "secret s3cr3t" {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}
	if !strings.Contains(res.Denials[1].Message, "attrs.pending") {
		t.Fatalf("unexpected denial %+v", res.Denials[1])
	}
}
