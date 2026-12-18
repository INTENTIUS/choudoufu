# One policy check, three languages

`choudoufu plan` and `choudoufu apply` can check the plan against a policy and
refuse it on a denial. The check below says every `local_file` the plan
creates must have `file_permission` set to `"0600"`. It is written three times,
in Rego, in a `.policy.hcl` file and in TypeScript, and each file denies the
same plan. The flags are experimental, and each run that uses one prints a
warning saying so.

The root, with a file the check refuses:

```hcl
# main.tf
resource "local_file" "key" {
  filename        = "${path.module}/key.txt"
  content         = "not a secret"
  file_permission = "0644"
}
```

Run `choudoufu init` once. No cloud account is needed.

## Rego

```rego
# rego/file_permission.rego
package main

deny contains {"msg": msg, "resource": rc.address} if {
	some rc in input.resource_changes
	rc.type == "local_file"
	"create" in rc.change.actions
	rc.change.after.file_permission != "0600"
	msg := "local_file must have file_permission \"0600\""
}
```

The input is the document `choudoufu show -json` prints for the plan, and the
syntax is Rego 1.0.

```
choudoufu plan -policies=./rego -out=p
```

```
Error: Policy check denied the plan

1 denial:
  - deny (local_file.key): local_file must have file_permission "0600"

Nothing was saved or applied.
```

## `.policy.hcl`

choudoufu reads `.policy.hcl` files itself.

```hcl
# hcl/file_permission.policy.hcl
policy {
  required_providers {
    local = {
      source  = "hashicorp/local"
      version = ">= 2.0.0"
    }
  }
}

resource_policy "local_file" "file_permission" {
  operations = ["create"]

  enforce {
    condition     = attrs.file_permission == "0600"
    error_message = "local_file must have file_permission \"0600\""
  }
}
```

```
choudoufu plan -policies=./hcl -out=p
```

```
Error: Policy check denied the plan

1 denial:
  - file_permission.policy.hcl: resource_policy "local_file" "file_permission" (local_file.key): local_file must have file_permission "0600"

Nothing was saved or applied.
```

## TypeScript

chant runs the TypeScript. Install it in the root:

```
npm install -D @intentius/chant @intentius/chant-lexicon-terraform esbuild
```

```ts
// ts/file_permission.ts
import { deny, policy } from "@intentius/chant-lexicon-terraform/plan-policy";

export default policy((plan) =>
  plan.creates("local_file")
    .filter((r) => r.after.file_permission !== "0600")
    .map((r) => deny('local_file must have file_permission "0600"', r)),
);
```

`-policy-command` runs a command that reads the plan's JSON on stdin and prints
its denials and warnings as JSON. `chant plan policy` is such a command.

```
choudoufu plan -policy-command='npx chant plan policy ts' -out=p
```

```
Error: Policy check denied the plan

1 denial:
  - file_permission (local_file.key): local_file must have file_permission "0600"

Nothing was saved or applied.
```

## What each one needs

| Language | File or flag | Installed |
|---|---|---|
| Rego | `*.rego` under `-policies` | `opa` 1.0 or later on `PATH` |
| `.policy.hcl` | `*.policy.hcl` under `-policies` | nothing |
| TypeScript | `-policy-command` | Node and chant |

In every case a denied `plan -out=p` exits 1 and leaves no `p`, and
`choudoufu apply` takes the same flag. Keep `*.rego` and `*.policy.hcl` files in
one directory, or give `-policies` and `-policy-command` together, and every
policy runs: a denial from any of them refuses the plan. Each flag is given
once, and a second one is refused. [Policy checks](POLICY-CHECKS.md) has the rest.
