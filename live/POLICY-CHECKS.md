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

Pass both `-policies` and `-policy-command` and both run. A denial from either
refuses the plan.

A `-policies` directory may hold:

| Files | Read by |
|---|---|
| `*.rego` | the `opa` program, found on `PATH` |
| `*.policy.hcl` | choudoufu itself |

Other files in the directory are ignored.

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
command refuse the flags.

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
message a policy or an evaluator prints. Only the value itself is recognised.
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
  `-policy-package`.
- `*_test.rego` files are skipped.
- A `hold` rule is an error.
- A builtin that fails, such as `to_number` on a value that is not a number, is
  an error, not a rule that quietly does not fire.
- `http.send`, `net.lookup_ip_addr` and `opa.runtime` are not available: a
  policy reaches neither the network nor the environment.

## .policy.hcl

choudoufu reads `.policy.hcl` files: a `policy` block with
`required_providers`, `input`, `locals`, and `resource_policy` blocks with
`filter`, `operations`, `enforce` and `enforcement_level`, using `attrs`,
`prior_attrs` and `meta`, and the functions `core::getresources` and
`core::length`. Anything else is an error that names it.

- `mandatory` and `mandatory_overridable` deny; `advisory` warns.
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

  Both keys must be present. `rule` and `message` must not be empty;
  `resource` may be.
- Exit status 0 means the policies ran. A denial goes in the document, not in
  the exit status.

A command that is not found, exits with another status, runs out of time, or
prints anything other than that document refuses the operation, with a
message that says which.

Only the flag names a command. Nothing in a policy directory can make
choudoufu run a program.

## The new runtime

Under `TOFU_X_EXPERIMENTAL_RUNTIME` the flags work while the new runtime's
support for checks and sensitive values is on. With either switched off, the
plan's JSON would lack them, and the flags are refused.
