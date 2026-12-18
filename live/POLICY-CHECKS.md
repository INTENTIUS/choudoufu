# Policy checks

`choudoufu plan`, `apply` and `destroy` can check the plan against your
policies and refuse it on a denial. No server, pipeline or account is
involved. The flags are experimental, and each run that uses one prints a
warning saying so.

```bash
choudoufu plan  -policies=./policy -out=p
choudoufu apply -policies=./policy p
choudoufu plan  -policy-command='node judge.js'
```

To check a plan you already have, pipe its JSON into
[`choudoufu policy-check`](#checking-a-plan-you-already-have).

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
command except `policy-check` refuse the flags.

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
nothing. The fail-closed rules, the time limit, interrupts and the redaction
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

choudoufu reads `.policy.hcl` files: a `policy` block with
`required_providers`, `input`, `locals`, and `resource_policy` blocks with
`filter`, `operations`, `enforce` and `enforcement_level`, using `attrs`,
`prior_attrs` and `meta`, and the functions `core::getresources` and
`core::length`. Anything else is an error that names it.

- `mandatory` and `mandatory_overridable` deny; `advisory` warns.
- `operations = []` is read as if `operations` were left out: the policy is
  evaluated on create, update and no-op, and not on delete.
- A condition whose value is not known until the apply counts as failed at its
  own level, and the message names the attribute.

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
