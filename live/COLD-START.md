# Start without the state

You have a root's code and cloud credentials. Step 3 gets your state back.
Step 4 moves it to a new backend: it lives on the resources as tags, with no
state lock. Steps 1 to 3 only read the cloud.

## Before you start

You need the code and credentials that can read every resource in the root.

## 1. Make the root readable

```
choudoufu live-check
choudoufu init -backend=false
```

`live-check` lists each file and line that still asks something of the hosted
platform. Fix each one and then run `init`.
`-backend=false` leaves any `backend` or `cloud` block in place.

<details>
<summary>The fix for each kind</summary>

| Kind | Fix |
|---|---|
| `module_source` or `nested_module_source` | Vendor the module and point `source` at it. |
| `remote_state` or `outputs_read` | Pass the values as variables. |
| `provider_resource` | Remove it. |
| `unset_variable` or `sensitive_variable` | Set it in `terraform.tfvars` or `TF_VAR_<name>`. |
| `provider_credentials` | Set the provider's credentials in the environment. |

</details>

## 2. Collect pairs

A pair is one line of `pairs.jsonl`. It holds a resource address and the id
its provider imports it by. Start with old CI logs.

```
choudoufu live-import -pairs-from=apply-1.log -pairs-from=apply-2.log > pairs.jsonl
```

<details>
<summary>What the log reader takes</summary>

Each `Refreshing state... [id=...]` and `Creation complete ... [id=...]` line
becomes a pair. The pair keeps the line's `count` index or `for_each` key.
`terraform show -json` output works as a log does. Only addresses this
folder declares become pairs. Run it in the folder with the deployment's
`-var` and `-var-file` values. An address one log names with two ids becomes
no pair, and stderr names it. Two logs that disagree on an address both
print their line. Delete the wrong one.

</details>

A listing of the account fills in the rest. Run these on your laptop.

```
npx @intentius/behold index aws --account <id> --regions <regions>
choudoufu live-import -pair-out=pairs.jsonl -index-store=$HOME/.local/share/behold
```

This keeps your log and hand lines and writes `pairs.jsonl.report.json`. The
report gives the line to add for each resource left open.

```
{"address":"aws_iam_role.app","id":"app-role","from":"hand"}
```

<details>
<summary>Reading the report</summary>

`ambiguous` and `unmatched` entries list each candidate with the line to add.
`unclaimed` gives the id of each leftover object in the listing. The listing
must come from the account your credentials reach. A hand pair takes the id
shown under Import in the provider's documentation for its type.

</details>

## 3. Get your state back

```
choudoufu live-import -ids=pairs.jsonl -imports-out=imports.tf
```

Pass `-var` and `-var-file` as you would to `plan`. It writes an `import`
block for each pair that passed its checks. The last line should be
`The plan has no create, destroy or replace.`

<details>
<summary>If the last line differs</summary>

| You see | Do this |
|---|---|
| `REFUSED` | Read its reason. A logged id that differs from the import id needs a hand pair. |
| `MISSING` | Look up the object's current id and fix the pair. |
| a create | Add a pair for that address. |
| a replace | Change the code to match the object. |

A resource you have yet to build also shows as a create. Comment out its block
until the import is done. Restore it afterwards and let the next apply create
it.

</details>

<details>
<summary>If the report lists GENERATED</summary>

These resources live only in the state.

- random values and generated keys
- `time_*` resources
- `null_resource` and `terraform_data`

The plan makes a new value for each. The report lists each one with its readers and the
plan's change to each reader. Pick one course for each.

| Course | Do this |
|---|---|
| Keep the old value | This needs the old value and a provider that imports the type. Add a hand pair with the import id from the provider's documentation. Step 3 writes an `import` block for it. Step 4 stores it in the records bucket. |
| Take a new value | Accept the changes the report lists for its readers. A resource named from the value is replaced. |
| Leave it for now | Comment out its block and its readers as for a create. |

</details>

<details>
<summary>One folder deployed several times</summary>

Run steps 2 and 3 once per deployment. Give each its own `-var-file`, file
names and `-estate`.

```
choudoufu live-import -pair-out=pairs.prod.jsonl -index-store=$HOME/.local/share/behold -var-file=prod.tfvars -estate=app-prod
choudoufu live-import -ids=pairs.prod.jsonl -var-file=prod.tfvars -estate=app-prod
choudoufu live-import -ids=pairs.prod.jsonl -imports-out=imports.prod.tf -var-file=prod.tfvars -estate=app-prod
```

The folder loads one import file at a time. Move the first deployment's file
out before the second one's `-imports-out`. Bring it back for its own
`terraform plan` and `apply`.

</details>

Replace the `backend` or `cloud` block with a backend you choose and run these
commands.

```
terraform init
terraform plan
terraform apply
```

The plan should show only imports. Delete `imports.tf` after the apply. Only
step 4 writes tags or uses the records bucket.

## 4. Or move to a new backend

This needs permission to tag every resource and an existing
[records bucket](https://intentius.io/choudoufu/docs/use/bucket/).
`choudoufu live-bucket -bucket <name>` checks it.

Cut the platform off first. The repository and cloud account are enough. A
platform run after this step strips the new tags.

- Remove its webhook or app from the repository.
- Remove its cloud role or deny that role untagging `tofu-*` tags.

Write `estate.chdf.hcl` beside the configuration. Give it an estate name that
is unique across all your repositories.

```hcl
estate = "payments-prod-network"

record_store "s3" {
  bucket = "my-records-bucket"
  region = "us-east-2"
}
```

<details>
<summary>Why the estate name must be unique</summary>

The name goes on every resource as a tag. Two roots that share it read each
other's resources as their own undeclared ones. A plan of either then proposes
to destroy them.

</details>

Run the dry run.

```
choudoufu init
choudoufu live-import -ids=pairs.jsonl
```

The last line should be
`No tag or record has been written. The plan has no create, destroy or replace.`
Step 3's table covers any other ending. Then write the tags and plan.

```
choudoufu live-import -ids=pairs.jsonl -approve
choudoufu plan
```

`-approve` repeats the dry run and writes only when it passes again. A failed
write gives its reason on its `-approve:` line. Fix the cause and run the
command again. Apply only a plan whose creates are all new resources.

<details>
<summary>What init and -approve write</summary>

`init` prints a `Records:` line like this one.

```
Records: s3 bucket "my-records-bucket" under tofu-records/payments-prod-network/ (record_store at estate.chdf.hcl:3); estate "payments-prod-network" (declared)
```

Each resource gets the tags `tofu-estate` and `tofu-address`. A long address
continues in `tofu-address-2` to `-4`. Some `count` members also get
`tofu-slot`. Each resource that takes no tags gets a record in the bucket.
From here the root runs on choudoufu. Any state the hosted platform holds for
it is a stale copy.

</details>

## More

<details>
<summary>Backing out</summary>

```
choudoufu live-release
choudoufu live-release -approve
```

The first run lists the tags and records it would remove. `-approve` removes
the `tofu-*` tags first and the records after them. A failed tag removal keeps
the records until a rerun succeeds. Then delete
`estate.chdf.hcl` and `pairs.jsonl` with its report. Plan and apply the root
with your own tooling from then on.

</details>

<details>
<summary>With an older version</summary>

Check that `choudoufu live-import -help` lists `-imports-out`.
[Install the latest](https://intentius.io/choudoufu/docs/use/migrate/#install)
when it is missing. An older version can plan every resource as a create.

</details>

<details>
<summary>If access to the state comes back</summary>

Keep the platform's workspace for this root switched off. Compare its state
with the pairs you approved.

```
terraform show -json old.tfstate > old.json
choudoufu live-import -pairs-from=old.json > from-state.jsonl
```

Settle each address the two files give different ids before you change
anything.

`choudoufu live-import -state=old.tfstate` can also adopt the returned state.
It holds to the same bar as step 4. Its dry run compares each entry with its
live object and plans the root. `-approve` writes only when that plan passes.

</details>
