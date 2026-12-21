# Policy checks

`choudoufu plan`, `apply` and `destroy` can check the plan against your
policies and refuse it on a denial. No server or pipeline is involved, and a
policy reads only the plan unless
[`-policy-data-sources`](#coregetdatasource) is given. The flags are
experimental, and each run that uses one prints a warning saying so.

```bash
choudoufu plan  -policies=./policy -out=p
choudoufu apply -policies=./policy p
choudoufu plan  -policy-command='node judge.js'
```

To check a plan you already have, pipe its JSON into
[`choudoufu policy-check`](#checking-a-plan-you-already-have). To test
`.policy.hcl` files against mock resources, run
[`choudoufu policy-test`](#policy-tests).

[One policy check, three languages](POLICY-THREE-WAYS.md) writes one check in
Rego, in a `.policy.hcl` file and in TypeScript.

This is not the ownership `policy` block inside a `live` block. That block
says which resources an estate may adopt; these flags judge a plan.

## The flags

| Flag | What it checks the plan with |
|---|---|
| `-policies=DIR` | The policy files in `DIR` and its subdirectories |
| `-policy-package=NAME` | With `-policies`: the Rego package read, `main` when absent |
| `-policy-command=CMD` | A command that reads the plan and prints a verdict |
| `-policy-data-sources` | With `-policies`: lets [`core::getdatasource`](#coregetdatasource) read data sources through the root module's providers |

Pass both `-policies` and `-policy-command` and both run. Each policy flag is
given once: a second `-policies`, `-policy-package` or `-policy-command` is
refused, since only one would be read. A denial from either
refuses the plan.

A `-policies` directory may hold:

| Files | Read by |
|---|---|
| `*.rego` | the `opa` program, found on `PATH` |
| `*.policy.hcl` | choudoufu itself |

Other files in the directory are ignored. `DIR` itself may be a symlink. A
symlink inside it, any other entry that is not a regular file or a
directory, and a file whose name ends in a policy suffix written in another
case, such as `extra.Rego`, refuse the check and are named, rather than being
skipped.

## What a check does

- **On plan**, the check runs before `-out` is written. A denied plan is still
  printed, then the denial, and no plan file is left at the `-out` path, not
  even an older one.
- **On apply and destroy**, the check runs after the plan is printed and before
  the approval prompt. `-auto-approve` skips the prompt, not the check.
- **On `apply PLANFILE`**, the check judges the saved plan. Under a `live`
  block, where the saved plan is the approval of a plan the apply makes again,
  the check judges the plan the apply makes, once it has matched the saved
  one.
- **Refresh-only and destroy plans** are checked too.
- **Exit status**: a denial, or a policy that cannot run, exits 1. That holds
  with `-detailed-exitcode` and on live roots.
- **Warnings** are printed and do not refuse.

`apply PLANFILE` without a policy flag checks nothing, even when the plan was
made with one. The check is a step in your own workflow: anyone with the
credentials can apply without it, so it is not a security boundary.

### It fails closed

Each of these refuses the operation:

- a `-policies` directory that does not exist, or holds no policy files;
- a policy file that does not parse, or a rule that fails while it runs;
- a policy that does not finish within two minutes (the state lock is held
  while it runs), or a run that you interrupt;
- a remote or cloud backend workspace that runs operations remotely, since the
  check runs inside choudoufu.

A plan that fails with an error is not checked; the operation fails on its own
error.

`choudoufu live-plan`, joint runs under Terragrunt or Atmos, and every other
command except `policy-check` refuse the flags. `policy-test` has a
`-policies` flag of its own, described under [Policy tests](#policy-tests).

## Checking a plan you already have

`choudoufu policy-check` runs the same check over one plan document read on
stdin, as `show -json PLANFILE` prints it. The plan may come from terraform,
tofu or choudoufu:

```bash
terraform show -json p | choudoufu policy-check -policies=./policy -json
```

It takes `-policies`, `-policy-package` and `-policy-command`, at least one of
`-policies` and `-policy-command`, and `-json`. It reads no plan file,
configuration, state or backend, needs no `init`, and plans and applies
nothing. It runs no provider, so it refuses `-policy-data-sources` and a
`.policy.hcl` file that calls `core::getdatasource`. The fail-closed rules, the time limit, interrupts and the redaction
of sensitive values are those of the plan-time check. It reads the sensitive
values from the document's own `after_sensitive`, `before_sensitive`,
`sensitive_values` and variable declarations.

stdin must be exactly one JSON object with a non-empty `format_version` and
a `planned_values` object, which every plan document has, and no object in it
may hold the same key twice. Anything else,
such as empty input, text, the `show -json` of a state, or a plan whose
`errored` is true, is refused.

| Outcome | Exit status | stdout with `-json` |
|---|---|---|
| The policies ran and none denied | 0 | the document |
| A policy denied the plan | 1 | the document, with the denials |
| A policy could not run, or stdin is not a plan | 1 | nothing |

The document is `{"denials":[...],"warnings":[...]}`, each finding with
`rule`, `resource` and `message`, and both arrays always present. Every
message, the experimental warning included, goes to stderr, and so does the
usage text after a flag that does not parse. Without `-json`,
the denials and warnings are printed on stderr as the plan-time check prints
them, and a check nothing denied prints `Policy check passed.` on stdout.

## What a policy reads

Every evaluator reads the same document `choudoufu show -json PLANFILE`
prints: `resource_changes`, `prior_state` (which holds what each data source
read), `configuration`, `variables` and the rest. A Rego rule that reads
`input.plan`, as rules written for HCP Terraform do, needs that prefix
removed.

Ownership verdicts from a live plan (adopted, foreign, unowned) are not part of
the document.

### Sensitive values

Values the plan marks sensitive are replaced with `(sensitive value)` in every
message a policy or an evaluator prints, as it is and quoted: in the escaped
forms of JSON, of Rego's `sprintf` with `%q` or `%+q`, and of an error that
quotes it. Only the value itself is recognised.
A value a rule derives from a sensitive one, such as a substring, an
upper-cased copy or a hash, is printed as the rule wrote it.

- A sensitive boolean is printed. It has only two values, so replacing every
  `true` or `false` would hide nothing.
- A very short sensitive value is replaced wherever it appears in a message,
  inside other words too. A one-character secret `e` turns `see` into
  `s(sensitive value)(sensitive value)`.

## Rego

choudoufu runs `opa` and does not include it. Install OPA 1.0 or later and put
`opa` on `PATH`; a missing or older `opa` refuses the operation and says how to
install it. choudoufu never downloads it.

Policies are Rego 1.0, in package `main`, or in the package
`-policy-package` names, such as `-policy-package=terraform.policies`. Write
the name as the file's `package` line does, without `data.`. A name that is
not a Rego package name, `-policy-package` without `-policies`, and
`-policy-package` with a directory that holds no `*.rego` file are refused.
choudoufu counts these rules:

| Rule | Counts as |
|---|---|
| `deny`, `deny_<name>` | denial |
| `violation`, `violation_<name>` | denial |
| `warn`, `warn_<name>` | warning |

A rule's value is a set of messages, or of objects with `msg` and, optionally,
`resource`:

```rego
package main

deny contains {"msg": sprintf("%s must be t3.micro", [rc.address]), "resource": rc.address} if {
	some rc in input.resource_changes
	rc.type == "aws_instance"
	rc.change.after.instance_type != "t3.micro"
}
```

- A directory whose package read has none of those rules is refused. The
  message lists the packages it found and says how to name one with
  `-policy-package`. A function, such as `deny(x) := ...`, is not a rule and
  does not count.
- `*_test.rego` files are skipped.
- A `hold` rule is an error.
- A builtin that fails, such as `to_number` on a value that is not a number, is
  an error, not a rule that quietly does not fire.
- These builtins are not available, and a policy that calls one is refused:
  `http.send` and `net.lookup_ip_addr` (and any other `http.*` or
  `net.lookup_*` builtin), which reach the network; `json.match_schema` and
  `json.verify_schema`, which fetch a schema's remote `$ref`; and
  `opa.runtime`, which reads the environment. choudoufu also hands `opa` an
  empty network allow list. Builtins that read the clock, such as
  `time.now_ns`, stay available.

## .policy.hcl

choudoufu reads `.policy.hcl` files, as HashiCorp's public documentation
describes them. Anything this section does not list is an error that names
it, and so is everything it lists as refused.

### Blocks

| Block | Read |
|---|---|
| `policy` | with `required_providers`, which a file with `resource_policy` or `provider_policy` blocks must have |
| `input` | `type`, `default`, `nullable`, `sensitive` and `description`. A plan check sets each input from its default; an input with no default is null if it is nullable and an error if not |
| `locals` | at the top of the file and one inside each policy block |
| `resource_policy` | `filter`, `operations`, `enforcement_level`, `locals` and `enforce` |
| `provider_policy` | `filter`, `enforcement_level`, `locals` and `enforce` |
| `module_policy` | `filter`, `enforcement_level`, `locals` and `enforce` |
| `enforce` | `condition`, `error_message` and `info_message` |

Refused: the `plugins` block, since choudoufu runs no plugin, and with it any
`plugin::` function; and the `terraform_config` block.

- Each file is evaluated on its own.
- `mandatory` and `mandatory_overridable` deny; `advisory` warns. choudoufu
  has no override.
- `operations` defaults to create, update and no-op, and `operations = []`
  is read the same way. A replace is evaluated as a delete and a create.
- A condition or filter whose value the plan does not know counts as failed
  at its own level, and the message names the attribute.
- A policy-scoped local with the name of a top-level local is an error.
- An `error_message` is printed when its condition fails, followed by the
  `info_message` in parentheses. The `info_message` of a condition that
  passes is printed as a warning that starts `info:`. It does not refuse
  anything, and it is printed once for each resource, provider or module the
  policy matches.

### What a policy reads

In a `resource_policy`, `attrs` is the resource after the run and
`prior_attrs` the resource before it, as the plan has them. `meta` holds
`module_path`, `operation`, `provider_type` and `type`. Values the plan
marks sensitive are sensitive to `core::issensitive`, and so is the value of
an input with `sensitive = true`.

`provider_policy` and `module_policy` read the plan's `configuration`: one
evaluation for each provider configuration it lists, including the implied
ones, and one for each module call, however many instances `count` or
`for_each` make. The check runs with the plan, like every other check here,
so a denial refuses the plan. Providers and modules are installed by then:
the check does not stop `init` from downloading them.

| | `meta` | `attrs` |
|---|---|---|
| `provider_policy` | `alias`, `name`, `namespace`, `source`, `type`, `version` | the arguments of the provider block |
| `module_policy` | `address`, `source`, `version` | the arguments of the module block |

- A `provider_policy`'s first label is matched against the provider's local
  name and against its type, and `*` matches any part of either. A
  `module_policy`'s first label is matched against the module's source as
  the module block writes it.
- `meta.source` of a provider is its full source address as the plan records
  it. A plan made by choudoufu or tofu records
  `registry.opentofu.org/hashicorp/aws` for `hashicorp/aws`, so a check
  written for `registry.terraform.io/hashicorp/aws` denies it.
- `meta.version`: the plan records a version constraint, not the version
  that was installed. With no constraint, `meta.version` is null. With a
  constraint that allows one version only, such as `"5.2.0"` or
  `"= 5.2.0"`, it is that version. With any other constraint it is not
  known, and a condition that needs it counts as failed.
- An argument set to a constant has that value. An argument set from a
  variable or another reference is not known, since the plan records the
  expression and not its value. An argument the block leaves out is not
  known either, as a provider may read it from the environment and a module
  input may have a default. A condition that needs one counts as failed.
- `meta.tfe_stack` names are null and `meta.tfe_workspace.tags` is empty.
- A plan document with no `configuration` refuses a file that has a
  `provider_policy` or `module_policy` block.

### Functions

choudoufu reads these functions, in the `core::` namespace. A library
function called without `core::`, such as `length(...)`, is an error.

| Group | Functions |
|---|---|
| Policy | `alltrue`, `anytrue`, `contains_substring`, `getresources`, `regex_match`, `semvercmp`, `semverconstraint`, `valuetostring` |
| Numeric | `abs`, `ceil`, `floor`, `log`, `max`, `min`, `parseint`, `pow`, `signum` |
| String | `chomp`, `endswith`, `format`, `formatdate`, `indent`, `join`, `lower`, `regex`, `regexall`, `split`, `startswith`, `strrev`, `substr`, `title`, `trim`, `trimprefix`, `trimspace`, `trimsuffix`, `upper` |
| Collection | `can`, `chunklist`, `coalescelist`, `compact`, `concat`, `contains`, `distinct`, `element`, `flatten`, `formatlist`, `keys`, `length`, `merge`, `one`, `range`, `reverse`, `setintersection`, `setproduct`, `setsubtract`, `setunion`, `slice`, `sort`, `tolist`, `toset`, `values`, `zipmap` |
| Encoding | `csvdecode`, `jsondecode`, `jsonencode`, `yamldecode`, `yamlencode` |
| Type | `issensitive`, `nonsensitive`, `sensitive`, `type` |
| Time and errors | `timeadd`, `timecmp`, `timestamp`, `try` |

`core::getdatasource` runs with `-policy-data-sources` and in `policy-test`;
see [below](#coregetdatasource).

These are refused by name, wherever they appear in a file, `core::try`
included:

| Function | Why |
|---|---|
| `core::gethttprequest` | It makes an HTTP request. A policy check reaches no network, as the Rego evaluator refuses `http.send`. |
| `core::getdatasource`, without `-policy-data-sources` and in `policy-check` | It asks a provider to read a data source, which reaches the cloud. |

- `core::getresources` returns the managed resources of a type that exist
  after the run, with the filter matched against their attributes. A call
  in a resource policy whose `operations` leave out no-op adds a warning.
- `core::semvercmp` and `core::semverconstraint` take versions in
  `MAJOR.MINOR.PATCH[-PRERELEASE][+BUILD]` form; anything else is an error.
  Build metadata does not count in a comparison.
- `core::semverconstraint` takes constraints written as in a configuration:
  `=`, `!=`, `>`, `>=`, `<`, `<=` and `~>`, separated by commas.
- `core::valuetostring` writes a list, map or object as JSON indented by two
  spaces.
- Values read from the plan are objects and tuples, since the plan's JSON
  carries no schema, and `core::type` describes them as such.

### core::getdatasource

With `-policy-data-sources`, `core::getdatasource(type, config)` reads a data
source through a provider during the check and returns it as an object. The
policy then reads from the cloud with the run's credentials, as a data block
in the configuration would.

```bash
choudoufu plan  -policies=./policy -policy-data-sources -out=p
choudoufu apply -policies=./policy -policy-data-sources p
```

- **The provider** is the one the policy block's `required_providers` names
  for the type's prefix: `aws` for `aws_kms_key`. Its source is read as a
  configuration reads it, so `hashicorp/aws` is
  `registry.opentofu.org/hashicorp/aws`. A prefix with no entry is an error.
- **The root module must use that provider**: name it in
  `required_providers`, configure it in a `provider` block, or have a resource
  or data block that uses it. Otherwise the call fails. A provider that is not
  installed fails too.
- **The configuration** is the root module's default `provider` block, without
  an alias. It may use variables, locals and functions; a block that refers to
  a resource or data source fails the call. With no block, the provider is
  configured empty, as an implied provider is, and reads its settings from the
  environment.
- **`config`** must fit the data source's schema, with nested blocks written
  as objects or lists of objects. An argument the schema does not have is an
  error.
- **A config the plan does not know yet**, such as one built from
  `attrs.kms_key_id` of a resource being created, is not read. The result is
  unknown, and a condition that needs it counts as failed.
- **Each distinct call reads once** in a file.
- **A read that fails, returns no object, or does not finish** within the
  check's two minutes fails the check. `core::try` does not catch it, since
  the documentation does not say which failures mean the data source is
  absent.
- **Sensitive values**: attributes the data source's schema marks sensitive
  are sensitive to `core::issensitive`, and are replaced with
  `(sensitive value)` in messages, as the plan's are.

## Policy tests

`choudoufu policy-test` runs `.policytest.hcl` files against `.policy.hcl`
files. It reads no configuration, state or backend, and plans nothing.

```bash
choudoufu policy-test -policies=./policies -tests=./tests
```

`-policies` defaults to the current directory and `-tests` to the
`-policies` directory; both are searched with their subdirectories, under the
rules of a `-policies` directory. A test file's `policytest` block may name
`targets`, policy files or directories relative to the test file; without
them the file tests every policy file under `-policies`. A target that
matches no policy file is an error.

A test file may hold:

| Block | Read |
|---|---|
| `policytest` | `targets` |
| `resource` | `attrs`, `prior_attrs`, `meta`, `expect_failure`, `skip`, `inputs` |
| `provider` | `attrs`, `meta`, `expect_failure`, `inputs` |
| `module` | `attrs`, `meta`, `expect_failure`, `inputs` |
| `data` | `attrs`, which answers `core::getdatasource` |
| `inputs` | one at the top of the file |
| `locals` | any number |

Refused: the `plugins` and `terraform_config` blocks in `policytest`, and
`core::getresources` and `core::getdatasource` in a test file.

- A mock may refer to another resource mock's attributes as
  `<type>.<label>.<attribute>`, to a data mock's as
  `data.<type>.<label>.<attribute>`, to `local.<name>` and to
  `input.<name>`.
- Each resource, provider and module mock that a policy matches is a case.
  It passes when the matching policies fail and it sets
  `expect_failure = true`, or pass and it does not. A failure at any
  enforcement level counts, advisory included. A mock that no policy
  matches is not a case, unless it sets `expect_failure`, and then it fails.
- A policy's `core::getdatasource` runs against the file's `data` blocks, with
  no flag. A data block answers a call when its first label is the call's type
  and its `attrs` hold every argument of the call with the same value; an
  argument set to null matches one the block leaves out. A call that no data
  block answers, or that two answer, is an error that fails the run.
- `skip = true` leaves a resource mock out of the cases. `core::getresources`
  still returns it.
- A resource mock's operation is `meta.operation` when set. Otherwise it is a
  create with `attrs` alone, an update with `attrs` and `prior_attrs`, and a
  delete with `prior_attrs` alone; no-op is never inferred. A mock with
  neither is an error. `meta.type` is the block's first label, and when not
  set `meta.module_path` is `.` and `meta.provider_type` is the part of the
  type before its first `_`.
- A provider mock's `meta.name` defaults to its first label. A two-part
  `meta.source` such as `hashicorp/aws` is read as
  `registry.terraform.io/hashicorp/aws`, and `meta.type` and
  `meta.namespace` default to its parts. A module mock's `meta.source`
  defaults to its first label. A mock is matched by its first label, and by
  these `meta` values too. Other `meta` values a mock leaves out are null.
- Inputs come from the mock's own `inputs` block, then the file's, then the
  input's default. An input value is a constant; one that refers to anything
  is an error, and so is a name no tested policy declares. An input that
  nothing sets and that has no default is an error.
  `TFPOLICY_INPUT_<name>` variables are not read: one that is set refuses
  the run.
- A test file whose mocks no policy matches, a file that does not parse and
  a policy that fails while it runs make the run exit 1, whatever the
  mocks expect.

Exit status: 0 when every case passed, 1 otherwise. Each case is printed on
stdout with its outcome and, when it fails, the messages of the policies that
failed.

## A command

`-policy-command` runs any program, so policies can be written in any
language, TypeScript through chant among them.

- The command line runs in the system shell, in the current directory.
- The plan's JSON goes to its standard input, never into an argument or a
  file.
- It prints one JSON document on standard output:

  ```json
  {"denials":[{"rule":"...","resource":"...","message":"..."}],"warnings":[]}
  ```

  Both keys must be present, once each and in lower case, and a finding's
  keys are `rule`, `resource` and `message` under the same rule. `rule` and
  `message` must not be empty; `resource` may be.
- Exit status 0 means the policies ran. A denial goes in the document, not in
  the exit status.

A command that is not found, exits with another status, runs out of time,
leaves a process it started still running, or prints anything other than that
document refuses the operation, with a message that says which. choudoufu
stops whatever the command left running. It stops the command and the processes in its
process group when the check ends; a process the command detaches from its
group, with `setsid` for example, is not stopped.

Only the flag names a command. Nothing in a policy directory can make
choudoufu run a program.

## The new runtime

Under `TOFU_X_EXPERIMENTAL_RUNTIME` the flags work while the new runtime's
support for checks and sensitive values is on. With either switched off, the
plan's JSON would lack them, and the flags are refused. A plan whose JSON form
cannot be built is refused too, with the reason. A live root's plan is one
such case under the new runtime.
