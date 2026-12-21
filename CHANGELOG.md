# choudoufu releases

choudoufu tags its own `v0.x` line on top of an upstream OpenTofu version. Both numbers appear in `choudoufu version` and in every release's notes: the fork tag, and the OpenTofu version the tree is built from: the fork point's `version/VERSION` verbatim, so a base taken from upstream main reads `-dev` (#1778). This section is the fork's changelog; upstream's own, for that OpenTofu version, follows below under "OpenTofu" and is left in upstream's shape.

**Fork work is recorded here, not in upstream's section.** An entry filed under upstream's `1.13.0 (Unreleased)` heading says "unreleased" about something that shipped, which is how four tagged releases came to have no changelog entry naming any of them. To cut a release: date the `(Unreleased)` heading below, open an empty one above it, and take the board movement from `go run ./tools/gauntlet notes live/history/<previous>.json live/history/<new>.json` against the snapshot `go run ./tools/gauntlet snapshot <version>` writes, rather than retyping a count by hand.

**Cutting a release, step by step.** `RELEASE.md` and `release/README.md`
are upstream OpenTofu's own manuals, inherited as upstream wrote them, and
describe neither this fork's cadence nor its tooling; this paragraph is the
real procedure, read against `PR #1017` (`v0.16.0`) and
`chant.config.ts`:

1. Branch `release/vX.Y.Z` off `main`.
2. `go run ./tools/gauntlet snapshot vX.Y.Z` (`just gauntlet-snapshot vX.Y.Z`)
   writes `live/history/vX.Y.Z.json`, the board's own record of the release.
3. `go run ./tools/gauntlet notes live/history/<previous>.json
   live/history/vX.Y.Z.json` (`just gauntlet-notes ...`) prints the board
   movement paragraph above; date the previous `(Unreleased)` heading and
   open a fresh empty one above it, as the paragraph above says.
   `go run ./tools/override-gen -release-notes <previous tag>` prints the
   PROVIDER OVERRIDES section for the release: each override added since,
   the upstream issue in a code span, the upstream people it builds on by
   bare login (an `@` would notify them), and the commit that added it.
   Paste it into the release's section as printed.
4. Commit as `release: cut vX.Y.Z`, open a pull request from `release/vX.Y.Z`,
   run the gate (`scripts/ci-gate.sh run` / `check`) at the branch's tip, and
   merge.
5. `scripts/cut-release.sh dispatch vX.Y.Z` starts
   `.github/workflows/chant-release.yml` (`chant release`, configured in
   `chant.config.ts`) on `main`. It waits for the commit's checks, tags it
   `vX.Y.Z`, builds the six platform binaries with
   `scripts/release-build.sh`, and publishes the GitHub release with its
   `SHA256SUMS`. The notes come from `scripts/release-notes.sh`.
6. Update the numbers in `EVIDENCE.md` at the cut, from `live/CLAIMS.md` and
   `live/BOARD.md`, on the release branch before step 4's commit.

## choudoufu v0.43.0 (Unreleased)

## choudoufu v0.42.0 (2026-12-20)

Built on OpenTofu 1.14.0-dev (upstream main `aa3eb66a0c`). Board snapshot: [`live/history/v0.42.0.json`](live/history/v0.42.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.41.0.json live/history/v0.42.0.json`):

### Board movement

- Core estates: 22/23 clear -> 22/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

- Experimental: `-policy-data-sources` on `plan`, `apply` and `destroy` lets `core::getdatasource` in `.policy.hcl` files read a data source through the root module's own configuration of the provider, with the run's credentials (#2497). Without the flag, and always in `policy-check`, the function is refused by name and the message names the flag. A read that fails or does not finish within the check's two minutes fails the check, `core::try` included. Values the data source's schema marks sensitive are redacted from messages. `choudoufu policy-test` runs the function against a test file's `data` blocks, with no flag. [`live/POLICY-CHECKS.md`](live/POLICY-CHECKS.md) describes which provider configuration a call uses.

PROVIDER OVERRIDES: none added since v0.41.0.

## choudoufu v0.41.0 (2026-12-20)

Built on OpenTofu 1.14.0-dev (upstream main `aa3eb66a0c`). Board snapshot: [`live/history/v0.41.0.json`](live/history/v0.41.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.40.0.json live/history/v0.41.0.json`):

### Board movement

- Core estates: 22/23 clear -> 22/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

PROVIDER OVERRIDES: none added since v0.40.0.
- The rows of this board were measured on the engine of v0.35.0. No estate was re-measured for this release.

- Experimental: the `.policy.hcl` evaluator reads every function in the documented `core::` namespace except `core::gethttprequest` and `core::getdatasource`, which reach the network and are refused by name (#2496). Values the plan marks sensitive, and sensitive inputs, are sensitive to `core::issensitive`. A passing enforce block's `info_message` is printed as a warning. `provider_policy` and `module_policy` are read, with the plan, against the provider configurations and module calls in the plan's configuration; the plan records version constraints, so `meta.version` is known only for an exact constraint, and a condition that needs it otherwise counts as failed at its level. The new `choudoufu policy-test` runs `.policytest.hcl` files against `.policy.hcl` files. [`live/POLICY-CHECKS.md`](live/POLICY-CHECKS.md) lists what is read and what is refused.

## choudoufu v0.40.0 (2026-12-18)

Built on OpenTofu 1.14.0-dev (upstream main `aa3eb66a0c`). Board snapshot: [`live/history/v0.40.0.json`](live/history/v0.40.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.39.0.json live/history/v0.40.0.json`):

### Board movement

- Core estates: 22/23 clear -> 22/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

PROVIDER OVERRIDES: none added since v0.39.0.
- The rows of this board were measured on the engine of v0.35.0. No estate was re-measured for this release.

EXPERIMENTS:

- Experimental: `plan`, `apply` and `destroy` take `-policies=<dir>` and `-policy-command=<command>`, which check the plan against your policies and refuse it on a denial (#2478). `-policies` reads `*.rego` files through the `opa` program on `PATH` (1.0 or later; choudoufu does not download it) and `*.policy.hcl` files through choudoufu's own evaluator, which was written from the public documentation and covers the `policy` block, `input`, `locals`, `resource_policy`, `attrs`, `prior_attrs`, `meta`, `core::getresources` and `core::length`; anything else in a file is an error that names it. `-policy-command` runs a command with the plan's JSON on stdin and reads its denials and warnings as JSON, which is how a TypeScript policy runs through `chant plan policy`. With more than one, every policy runs and a denial from any refuses. A denial or a policy that cannot run exits 1, with `-detailed-exitcode` and on live roots too; a denied `plan -out=p` leaves no `p`; sensitive values are redacted from messages; evaluation stops after two minutes or on interrupt. The flags are refused on other commands, in a joint run, when a remote or cloud backend runs the operation, and on the new runtime with its checks or sensitive-value support switched off. `apply p` without a policy flag checks nothing. Without the flags, output is unchanged. `-policy-package=<name>` names the Rego package `-policies` reads, `main` when absent (#2479). The new `choudoufu policy-check` runs the same check over a plan's `show -json` document read on stdin, from terraform, tofu or choudoufu, and plans and applies nothing; with `-json` it prints `{"denials":[...],"warnings":[...]}`, and exits 1 with that document on a denial and with no document when a policy could not run or the input is not a plan. [`live/POLICY-CHECKS.md`](live/POLICY-CHECKS.md) is the reference and [`live/POLICY-THREE-WAYS.md`](live/POLICY-THREE-WAYS.md) writes one check in all three languages. A `-policies` directory that holds a symlink, or a file whose policy suffix is in another case such as `extra.Rego`, is refused rather than partly read; a Rego policy cannot call `http.send`, `net.lookup_ip_addr`, `opa.runtime`, `json.match_schema` or `json.verify_schema`; a policy command that leaves a process running, or prints a result with a key twice or in another case, is refused; a refused plan writes no `-generate-config-out` file; and a policy flag given twice is refused.


## choudoufu v0.39.0 (2026-12-15)

Built on OpenTofu 1.14.0-dev (upstream main `aa3eb66a0c`). Board snapshot: [`live/history/v0.39.0.json`](live/history/v0.39.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.38.0.json live/history/v0.39.0.json`):

### Board movement

- Core estates: 22/23 clear -> 22/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

PROVIDER OVERRIDES: none added since v0.38.0.
- The rows of this board were measured on the engine of v0.35.0. No estate was re-measured for this release.

- Fix: `live-check` counts a provider block's credential block as named credentials in its hosted-platform section: the kubernetes provider's `exec` block with a `command` (written plain or as `dynamic "exec"`), the same block inside helm's `kubernetes` block or object argument, and github's `app_auth` block with a `pem_file`. A `provider "kubernetes"` block that signs in to EKS with `aws eks get-token` gets no `provider_credentials` finding. A block that names a host and nothing to sign in with, or an `exec` block with no command, is still reported.

## choudoufu v0.38.0 (2026-12-14)

Built on OpenTofu 1.14.0-dev (upstream main `aa3eb66a0c`). Board snapshot: [`live/history/v0.38.0.json`](live/history/v0.38.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.37.0.json live/history/v0.38.0.json`):

### Board movement

- Core estates: 22/23 clear -> 22/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

PROVIDER OVERRIDES: none added since v0.37.0.
- The rows of this board were measured on the engine of v0.35.0. No estate was re-measured for this release.

- Fix: `live-import -classify-plan` reads another estate's published outputs from the record store the live block names, read only, so a provider block configured from them is configured and an argument the provider keeps only in state (a Kubernetes Deployment's `wait_for_rollout`) is classified `unread_only` under `no_value_change_updates`, as it is in a root whose provider block reads a variable.
- Fix: `live-import -ids` reads a generated value back out of a paired object that holds it in a map entry, a nested block or a list element with a constant key or index (a Kubernetes Secret's `data = { signing_key = random_password.p.result }`), and names the path in `found_in` (`data["signing_key"]`). The value keeps the sensitivity the provider's schema gives it there. A value passed through a function such as `base64encode` stays unread: the engine inverts no function.
- New: a pairs line may name its id with `value_from` in place of `id`: `"holder"` reads the generated value back out of its holder on every run, and `"env:<NAME>"` reads it from an environment variable of the run. The id stays in memory; the report and `-imports-out` name `var.import_<address>` in its place. A line with `id` keeps the id in the pairs file on disk. The pairs format stays `v1`.
- Fix: the projection's residue trace lines print whether each read matched the applied value, in place of the values themselves, which could hold a secret.
- Fix: `live-import -pair-out` reads each listed candidate of a block that would settle ambiguous through its provider by the candidate's import id, up to 8 candidates a block, and drops the ones the provider finds no object for. A listing can hold an object for days after its service deleted it (Cloud Asset still lists a deleted alert policy), so four listed alert policies of one display name, three of them deleted, now pair the one that exists, and the pair says "3 other listed objects that match are gone". Two or more found stay ambiguous with those alone named, each with its import id; none found leaves the block unmatched. A read that fails for another reason keeps its candidate and the reason says so. The report notes how many listed objects were gone. This applies to every family's property joins and to every match that ends with a list of listed candidates.
- Fix: the engine's own Kubernetes client (the sweep, the `live-import -ids` pair check and full-metadata read before a label write, `-read-variable`, the manifest label patch, `live-release`, `live-mv`) is built from the `provider "kubernetes"` block the provider is configured from, evaluated with the same reads before the plan: `host`, `cluster_ca_certificate`, `token`, `client_certificate` and `client_key`, `config_path` and `config_context`, and the `exec` block. `KUBECONFIG` is read only for a block that names no cluster or credential, so a machine whose kubeconfig is empty reads and checks every pair the block's cluster holds.
- Fix: `live-release` and `live-mv` configure a provider whose block reads a data source of a provider the folder manages nothing through, such as `data.aws_eks_cluster` named from another estate's published outputs, from the reads a plan makes.
- Fix: `live-import -read-variable` and `-imports-out` read another estate's published outputs from the record store, read only, so a provider block configured from them is configured and the object a pair names is read.
- Fix: `live-import -pair-out` reads, before pairing, every data source an argument a listed row is matched on reads, whatever its provider. A role assignment whose `principal_id` is another root's output read through `terraform_remote_state` and a local (`local.identity.principal_ids["orders-handler"]`) pairs on its scope and principal, where the report said its "principal_id argument is not known from configuration and the data sources read". The demand names the argument that asks for the read.
- New: `live-import -pair-out` pairs an Azure Key Vault secret, key or certificate with the id its provider's data source of the same name reads for the block's `name` and paired vault: the versioned id of the current version, which the provider's import and read of that id then confirm. Nothing else of the object read is kept, so the secret's value is in no report, pairs file or log line. The report counts these reads in a note.
- Fix: `live-import -pair-out` pairs an Azure child whose import id renders from configuration and whose parents are another folder's, such as a Service Bus subscription on a topic read through `terraform_remote_state`, when the provider's read of that id finds the object, and reports it unmatched when the read finds none. A child that refers to a block of its own folder still pairs beside that block's pair.
- Fix: the pairing report's note on unread data sources opens once with the number of reads left, then gives one line per read left on its own with its reason, and names a read that waited on it (`data.azurerm_subnet.apps` reading `data.terraform_remote_state.network`) in that line as following from it.

- New: the `live-import -ids` dry run lists `plan.unread_replace_paths` for its own plan, in the shape `-classify-plan` gives: each replace of a paired object with the arguments that force it, each `proven` or given a `reason`, through the same proof. A path whose planned value is known only after the apply names under `follows_from` the planned creates and replaces its expression refers to, so a replace that follows from another (an OIDC provider whose `url` reads a replaced cluster) says so. `-classify-plan` gives `follows_from` too. Every replace stays under `replaces` and in `bar_reason`, the bar counts it as before, and the format stays `v1`. The text report lists the forcing arguments under the plan.
- Fixed: a live-block plan keeps a Kubernetes label or annotation the configuration declares under a `kubernetes.io` host when the declared value reads another resource, such as a service-account token Secret's `"kubernetes.io/service-account.name" = kubernetes_service_account_v1.ci.metadata[0].name`. The provider's read keeps such a key only when the prior names it, and the prior named the configured keys only when the whole map evaluated before the read; the plan then proposed adding a value the object already held. The prior now names each key of the configured map, with its value where configuration gives it, so a key the live object holds with the configured value plans no change, and one it holds with another value, or lacks, plans that change.

- Fixed: an apply in a folder whose provider block reads another estate's published outputs (`host = data.terraform_estate_outputs.platform.values.host`) records its argument values. The steps after the apply configure the provider from the values the plan read, and from the applied objects for a provider block that reads a managed resource, where they used to stop at "Dynamic value in static context", record nothing, and leave the next plan proposing the same update again. The "Argument values could not be recorded" warning, raised when recording fails for another reason, carries the instance's address, which `-json` reports in the diagnostic's `address` field; the apply's exit code stays 0.

- Fix: an identity argument or import-id part that reads another resource of the same folder evaluates in both `live-import -pair-out` and `live-import -ids`. A reference to that resource's attribute takes the value its block sets when configuration alone gives it, such as `cidrsubnet(aws_vpc.main.cidr_block, 8, count.index)` over a VPC whose `cidr_block` is written out, and otherwise the value the provider read for that resource when its pair is certain this run: a pair the provider has read back in pairing, or in `-ids` a line whose own check passed. Functions evaluate, locals and module outputs are followed, and `each.value` over a map of such references takes each instance's value, so a role assignment whose `scope` is `each.value` over a map of queue ids pairs on the queue's id. A resource matched on its tags alone and waiting for a person's confirmation is never read for another, a reference cycle stays unknown, and the match or refusal names the pair a value was read from as "(read from paired <address>)". In the new-backend walk's cluster folder, the `-ids` dry run compares the public subnets' `cidr_block`, so the subnets and the route table associations that read their ids are no longer planned as creates and replaces.
- New: `live-import` pairs `google_monitoring_alert_policy` with the one policy in a Google Cloud project listing whose display name is its `display_name`, and imports it as `projects/<project id>/alertPolicies/<number>`, the listed policy's name with the project spelled by its id. Two or more policies with that display name are ambiguous, each named as a candidate. A block that sets `project` is matched with that project's policies.
- New: `live-import` pairs `google_monitoring_notification_channel` with the one channel in the project listing whose display name is its `display_name`, imported as `projects/<project id>/notificationChannels/<number>`. The listing holds no channel type, so the pair says so, and `-ids` compares the block's `type` with the channel the provider reads and refuses a channel of another type.
- Changed: `live-import` reports `google_logging_project_bucket_config` unmatched with its importer's reason: importing it plans its replacement on `project`, since its importer stores the project as `projects/<project id>`. A listing never pairs a type an importer ruling refuses, and the reason is the ruling's own.
- Fix: a Google block whose type has no Cloud Asset row and whose service the listing holds objects of reads "The listing holds <service> objects (<kinds>)" and says the engine has no id form for its type, where it quoted the listing's coverage entry for kinds outside Cloud Asset search. Pairing reads a listed asset's project number as the project's id before choosing the listed types a row's assets translate to.
- Changed: the Google asset-row generator gives a row to a type whose import id is the whole name the API gives it under its collection when Google documents that name with the project's number, spelling the number as the project's id the way it does for a project's services and log metrics.

- Fixed: `live-import -approve` writes the marker label and annotation on a typed Kubernetes object and leaves every other label and annotation as the cluster holds it. The provider's read omits keys under a `kubernetes.io` host the configuration has not applied before, such as a service-account token Secret's `kubernetes.io/service-account.name` or a Deployment's `deployment.kubernetes.io/revision`, and a write planned from that read replaced the whole map when the read showed it empty: the API server refused the Secret with "Required value" and accepted the Deployment with its revision annotation removed. The write now reads the object's metadata from the cluster and plans from the full set, so the provider's update adds the two markers alone. The dry run reads the same metadata, so `-ids` and `-approve` reach the same verdict.
- Fixed: `live-import -approve` leaves a Kubernetes object untagged, with a FAILED line, when its full labels and annotations cannot be read from the cluster: the run has no cluster client, the client cannot name the type's apiVersion, or the read fails. The line gives the client's reason and says to make the cluster reachable with the same credentials and run again. The other objects are tagged, and `-ids` reports the same line.
- Fix: `google_logging_metric` renders and imports as `<metric name>`, the id the provider keeps, where `-pair-out` and `-ids` wrote `<project> <metric name>`. The Google asset-row generator renders the form the provider stores (the importer's rebuilt id, else the id its Create sets) when that form is among the import forms the provider accepts and the asset name carries all its parts, and falls back to the first form with the asset name's parts otherwise.
- Fix: `azurerm_monitor_diagnostic_setting` renders and imports as `<target_resource_id>|<name>`, the id azurerm's importer splits. The id table's generator reads an importer's parser that splits the id on `|` into a composite row of its parts, so `-pair-out` writes and `-ids` compares the form the provider imports. `azurerm_pim_active_role_assignment`, `azurerm_pim_eligible_role_assignment` and `azurerm_role_management_policy`, whose ids join parts with `|` in a form the generator reads no template from, pair from a log or by hand.
- Fix: a paired `azurerm_role_definition` imports as `<scope>/providers/Microsoft.Authorization/roleDefinitions/<guid>|<scope>`, the id azurerm keeps in state for a custom role it created at a subscription, rendered from the id table's row with the GUID the listed row answers.
- Fix: each data source `live-import` reads before ids render (in `-pair-out`, `-ids` and the reads that configure a provider) is read on its own. A `terraform_remote_state` whose backend cannot be reached, or whose state is not written yet, leaves that state's outputs unknown, and the other reads in the folder are returned, so a name built from `data.azurerm_client_config` renders and pairs. The pairing report names each data source left unread once, with its reason.
- Changed: `live-import -ids` and `-classify-plan` list under `no_value_change_updates` each in-place update whose every changed attribute is an argument the provider never reads back from the cloud, a tag repeating a provider default tag, or a map whose merged view the cloud holds unchanged. The apply calls the provider's update for such an update, and a provider that sends the whole object writes its current values back, which the cloud records with a new modification time and etag; each entry carries a `reason` saying so. `quiet_updates` keeps the updates the apply makes with no provider call: values equal, sensitivity alone changed. The format stays `live-import-classify/v1`, and the text report names the two kinds on separate lines.
- Fix: an in-place update that changes a sensitive argument the provider never reads back, such as a password the cloud takes and never returns, is a writing update and names it under `sensitive`; it was listed under `quiet_updates` before.
- Fix: `live-import -pair-out` reads `data "terraform_estate_outputs"` from the record store the folder's live block names, read only and through the same reader a plan uses, so an id built from another estate's published outputs renders and pairs. An id that reads an output the other estate has not published says it waits for that estate's output by name, and a folder with no live block is told to add an `estate.chdf.hcl` with its `record_store`.
- New: `live-import` pairs `azurerm_role_definition` with the custom role definition row whose role name is its `name` and whose assignable scopes hold its `scope`, and its import id is `<scope>/providers/Microsoft.Authorization/roleDefinitions/<guid>|<scope>`, the form azurerm imports. A role assignment whose `role_definition_id` reads a paired role definition is matched on it, so assignments on a custom role pair one to one.
- Fix: `live-import -ids` asks a `kubernetes_manifest`'s own marker write whether `-approve` would refuse it: the cluster read and the server's dry run of the label patch run, and the patch itself is sent only at `-approve`, so the dry run and `-approve` agree for manifests as they do for tags and labels.
- Fix: a sensitive value `live-import` reads back for a variable through a list holding the variable alone (`[var.x]`) or through a nested block keeps its sensitive mark.
- Fix: `live-import -ids` compares a Google Cloud block whose provider import form names more than its identity (`google_project_service`'s `<project>/<service>`, `google_logging_metric`'s `<project> <name>`) in that form, with the project its provider configuration gives when the block sets none. The pair the listing gives such a block lines up, its import block carries that id, and a pair naming another project's object stays refused.
- Fix: a reference to one instance of a `for_each` block by a literal key (`google_service_account.this["a"].name`) evaluates from that instance's read, so a `google_service_account_iam_member` on one paired account for another renders and pairs by the provider's read, beside both accounts.
- Fix: a block that reads another block's instance through a local keyed by that block's instances (`local.member["a"]` over `{ for k, v in x : k => ... }`) pairs beside that instance alone, and its reason names it.
- Fix: a `count` that is the length of a list the configuration writes out (`length(local.settings)`) is known when the list's values read a data source, so its instances expand in `live-import -pair-out` and the `-ids` check finds them declared. A count whose list is read from a data source stays unknown.
- Fix: `apply <planfile>` under a live block takes the root variable values the saved plan carries, so a plan made with `-var-file` applies with no variables given and no prompt, as upstream's does. A value given at apply keeps precedence, and one that differs from the plan's makes the approval refuse. Ephemeral variables are given again at apply, as upstream asks.
- New: in `live-import -ids`, a writing update of a manifest-carried resource (`kubernetes_manifest`) has the class `manifest_read_as_import`, and the text report says the pairs plan read it as an import does, before its label is written, while a plan under the estate compares the configuration's manifest with the cluster's object.
- New: every writing update in `live-import -ids` and `-classify-plan` lists the sensitive attributes it changes under `sensitive`, so an update that rewrites a live secret, such as a reader of a newly generated key, names it.
- New: the unadmitted-type refusal for a resource type whose provider has no marker surface (`helm_release` among them) names its course: keep the block in a root with no live block beside the estate, which runs it with its own state as upstream does.
- Changed: `live-import -pair-out` pairs a `google_project_service` with the enabled service its listing holds under the project's number, and a `google_logging_metric` with its listed metric, by the project id and the arguments the block sets. The import id names the project by its id, and an asset whose project number the listing does not spell as an id gives none.
- New: `live-import -classify-plan` lists `unread_replace_paths`: each replace of an imported or managed object with the arguments that force it, at any depth (`access_config[0].enabled`), each `proven` or given a `reason`. A proven argument is one the provider keeps in state alone, so the value before the replace is the provider's own and the live value there is one no read observes. A replace stays under `replaces` and outside `quiet_updates`, and a sensitive argument is never proven or shown. The format stays `live-import-classify/v1`.
- Fixed: cold pairing places a child declared in a module beside the paired block its caller passes in. A subnet in a vendored module that reads `var.virtual_network_name` pairs beside the caller's paired virtual network, and the reason for an unpaired child names the resource types its configuration refers to.
- Fixed: an Azure association imported by its linked object's id (the subnet associations with a route table, a network security group or a NAT gateway) is its own object. It pairs beside its paired parent on the subnet's id while the subnet pairs on the same id, and identity resolution reports a duplicate identity when two associations of one type name one subnet.
- Fixed: cold pairing reads a role assignment's principal off a paired identity named by a computed key (`azurerm_user_assigned_identity.this[each.value.identity].principal_id`), and matches it on scope and principal when its role definition block stays unpaired.
- Changed: `live-import -pair-out` pairs a Google Cloud or Azure block whose name ends in a `random_id` or `random_string` value, as it does on AWS, reading a part such as `azurerm_resource_group.main.name` from the argument that block sets. Exactly one listed object must fit each name, and every block sharing the value must fit the same one; the value's own import id is then read from the paired names. A block named through `name_prefix` pairs on the one listed object named by that prefix and the provider's unique suffix.
- Changed: `live-import -pair-out` reports a block whose import id does not render as `unmatched` when the listing lists its kind, and as `cannot_tell` when the kind has no row of its own and the listing's coverage entry for every other kind (`*`) does not cover it. `not_listed` stays for a listing that names neither.
- Changed: a block that pairs beside a paired parent now finds that parent through local values and by the instance its reference picks (`x["a"]`, or `x[each.key]` with its own key), so each parameter version pairs under its own parameter.

- Changed: `live-import -read-variable` reads a variable from a list that holds it alone (`[var.x]`, the one element of the live list or set) and from an argument in nested blocks (a block held as several instances gives their value when they all agree). The value converts to the variable's declared type, and a read that gives no one value says why in the error.
- Changed: `live-import -read-variable` reads a variable back from the resource arguments set to exactly it whatever else reads it, so an output, a local, a module argument or a larger expression that also reads the variable leaves the read in place. A use whose resource the pairs file does not name leaves the paired ones read. With no such argument, the error names the places that read the variable.
- Changed: `live-import -approve` writes a marker whose plan also fills a single value the provider keeps only in state, such as a Deployment's `wait_for_rollout` default. The read that proves an update quiet for `-classify-plan` proves it here, and a sensitive value is refused as before.
- Changed: the `-ids` dry run plans each pair's marker write as `-approve` does. A pair the write would refuse is reported `REFUSED` with the same reason, and the bar then fails, so `-approve` writes the markers of every pair or of none.
- Changed: `live-release` takes a marker off an object whose release plan also fills a single value the provider keeps only in state. It judges that co-change with the same proof `live-import -approve` uses to write the marker, so the release of a stamped object passes wherever its stamp did. A sensitive value is refused as before.
- Changed: when `live-import -approve` writes a marker whose plan also fills a value the provider keeps only in state, the estate's record store keeps the value the write set, so the next `plan -estate` plans no change for it. `live-mv` accepts the same co-change on a move, judged by the same proof. A sensitive value is refused and never recorded.

## choudoufu v0.37.0 (2026-12-13)

Built on OpenTofu 1.14.0-dev (upstream main `aa3eb66a0c`). Board snapshot: [`live/history/v0.37.0.json`](live/history/v0.37.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.36.0.json live/history/v0.37.0.json`):

### Board movement

- Core estates: 22/23 clear -> 22/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

PROVIDER OVERRIDES: none added since v0.36.0.

- Changed: a `terraform_estate_outputs` source inside a provider block is read from the run's record store before the plan (#2462). A folder whose provider takes a cluster endpoint from another estate's outputs has that provider configured for the pre-plan reads and for pairing. Root outputs read this estate's own record as before, and sensitive outputs stay out.
- New: a pair read from a log, `show -json` or a state file reports how its id was proven (#2463). `id_proof` is `proven`, `refused`, or `none` when the type's provider has no table of composite import ids. It appears on each `-ids` entry and on the pairing report's `kept` and `overruled` lines. The table is keyed by provider, and AWS is the provider with entries.
- New: `-classify-plan` has the class `default_fills_null` (#2465): an update whose only cause is a default filling an attribute the read returned null for, with the attributes the provider marks unknown as a result. It is listed under `writing_updates` with `default_filled`, `unknown_after` and `sensitive`.
- New: each writing update lists the changed attributes the configuration leaves out, as `unasked`.
- The rows of this board were measured on the engine of v0.35.0. No estate was re-measured for this release.

## choudoufu v0.36.0 (2026-12-13)

Built on OpenTofu 1.14.0-dev (upstream main `aa3eb66a0c`). Board snapshot: [`live/history/v0.36.0.json`](live/history/v0.36.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.35.0.json live/history/v0.36.0.json`):

### Board movement

- Core estates: 22/23 clear -> 22/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

PROVIDER OVERRIDES: none added since v0.35.0.

- New: cold adoption (#2443, #2444, #2445, #2446, #2451, #2454). `live-import -pair-out` pairs the instances a configuration declares with a stored listing of what is live and writes a pairs file. `-pairs-from` adds pairs read from a CI log or an old state file. `-ids` adopts one root from a pairs file, and `-imports-out` writes its import blocks. `-read-variable` reads a variable's value back from the paired resource, including a map entry or list element set to exactly the variable. Server-assigned types pair through a bound neighbour. Content matching covers count and for_each instances and child-module instances. A match that rests on tags alone is `needs_confirmation`. Every declared address with no pair is listed under `unpaired` with its status and reason.
- New: `-index-scope=<substrate>/<scopeId>` names the listing to pair with: an AWS account, a Kubernetes cluster, an Azure subscription, a Google project or a Cloudflare account. Kubernetes objects pair by kind, namespace and name. Azure ids compare without regard to letter case and import in the spelling the configuration renders. Google import ids carry the project id. The default is the AWS behaviour.
- New: `live-import -classify-plan=<plan.json>` classifies a saved plan from its `show -json` output and writes nothing. `quiet_updates` lists updates that write nothing, with the attributes each covers: single values the provider does not read back, and a changed map whose merged view is unchanged and already holds every entry. `writing_updates` names the attributes every other update changes. `computed_unknown_updates` lists updates whose every changed attribute is computed and goes unknown. The `-ids` report carries the same `plan` object, and `plan.not_run` says why a plan was not run.
- New: every `-ids` and `-imports-out` entry names the rung that holds its ownership: tag, label, record, configuration or none, with a reason for none. Cloudflare types are admitted on the record rung.
- New: `live-check` reports what a configuration still needs from a hosted Terraform service (#2448). `show -json` and the pairing report carry the lookalike guard's POSSIBLE DUPLICATE findings (#2452).
- Changed: `-ids` and `-imports-out` configure a provider from another provider's data source, reading in dependency order. Pairing reads the listing family's data sources before it renders ids.
- Changed: a block whose kind the listing tried and could not read is `cannot_tell`, with the kinds under `unobserved_kinds`. A type whose provider takes no import is reported in the provider's own words. Objects a listing marks as made by the platform are left out and counted.
- Changed: release binaries are built with `-ldflags "-s -w"`. `choudoufu version` and stack traces are unchanged.
- Fixed: `live-import -state` no longer stamps an address the configuration does not declare (#2455). `MIGRATE.md` and `live-import -help` describe the cloud block and the phase 1 runbook as they work (#2449, #2453).
- Changed: a `for_each` whose keys are fixed in the configuration and whose values refer to resources is expanded by key, so its instances pair and a CI log's lines for them are kept. `-ids` lines up two spellings of one id by the type's own import grammar. An update whose values are equal and whose sensitivity mark differs is quiet at any attribute path. `-classify-plan=-` reads the plan from stdin.
- Fixed: a kind the listing could not read pairs on the id its configuration renders, and is `cannot_tell` only when no round pairs it. A data source that cannot be read before the plan no longer stops pairing's other data reads.
- The rows of this board were measured on the engine of v0.35.0. No estate was re-measured for this release.

## choudoufu v0.35.0 (2026-11-17)

Built on OpenTofu 1.14.0-dev (upstream main `aa3eb66a0c`). Board snapshot: [`live/history/v0.35.0.json`](live/history/v0.35.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.34.1.json live/history/v0.35.0.json`):

### Board movement

- Core estates: 22/23 clear -> 22/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

### Emulator

- Repinned from `ghcr.io/lex00/floci@sha256:5ec92ae8046445d62c0009590dd09f04560886e5a5ef31248cb3fcc09b2961ec` to `ghcr.io/lex00/floci@sha256:8b0b0f332d01515a1525fc5f6d3f63265f12f67c64065a3bf9224524382d7d54`

- Fixed: `-behold` and `-chant` on `choudoufu investigate` and `choudoufu mcp` accept a `.js`, `.mjs` or `.cjs` path and run it with `node` found on PATH. Before, behold's `dist/cli.js` failed with `exec format error` and `bin/behold.js` was skipped when it was not mode-executable, so a source checkout of behold needed a wrapper script (`TestScriptEntryRunsUnderNode`).
- Changed: the AWS emulator is repinned from `ghcr.io/lex00/floci@sha256:5ec92ae8...` (tag `c688f52`) to `ghcr.io/lex00/floci@sha256:8b0b0f33...` (tag `920d475`, lex00/floci develop as of 2026-11-02), which still carries the old pin's EKS sub-resource tagging fix. `live/floci-capabilities.json` is re-probed for it. Cloud Control `ListResources` on floci now refuses a type it does not enumerate with `UnsupportedActionException` where it used to return an empty list, and `tools/floci-capability-gen` records that refusal as unimplemented. SQS queues and SSM parameters now list through Cloud Control. `aws_redshift_cluster` goes from implemented to partial: floci now starts a container per cluster, so create needs the docker socket, which this harness does not mount. The board's rows stay at their last measurement until they are re-measured.
- Fixed: when Cloud Control refuses to list a type (`UnsupportedActionException`, which real AWS answers for a type whose handler has no LIST and floci answers since `920d475`), discovery now treats the type as one Cloud Control cannot list and tries its remaining routes, instead of failing the list. A declared instance is looked up in the estate's tag index or record store, as for any type with no list route. With neither, the plan refuses with "Unlistable marker-discovered type", and the sweep records the type as not listable rather than covered. Both messages name Cloud Control's refusal. Previously the refusal was a "Failed to list a resource type" error that stopped the plan, or an incomplete-sweep warning. On floci's earlier pins the same types came back as an empty list, which planned a create for a declared instance and recorded the sweep as covered. Content-match types get the same handling. `tools/floci-capability-gen` and discovery now share one definition of a list refusal (`cloudcontrol.IsListRefusalCode`).
- Fixed, on the new runtime: check blocks and data postconditions now report what the default runtime reports (#2418). A check block's scoped data source that fails to read is the check's result, with the read's error as its message, and the check's assertions are skipped; statuses after an apply are recorded instead of staying unknown, including assertions on a data source read during the plan; a reference to a check block's scoped data source from outside the check is refused with "Reference to scoped resource"; and a postcondition that fails while planning keeps whatever refers to the resource from evaluating it, so an index into an empty data result no longer adds a second error. A failed provider read no longer adds a "Provider produced null object" error. `TestContextChecks` and `TestContext2Plan_dataSourcePreconditionPostcondition` are off the experimental lane's expected failures. The `checkrules` and `datasources` ports carry the change, behind their existing switches.

## choudoufu v0.34.1 (2026-11-12)

Built on the same base as v0.34.0. Board snapshot: [`live/history/v0.34.1.json`](live/history/v0.34.1.json); board movement from v0.34.0: none (core 22/23, all 24/25).

- Fixed, on the new runtime: an explicit `moved` block, a whole-module rename included, applies instead of panicking with "invalid move". Planning kept each moved object at both its old and new address, so the apply's move found its destination taken (#2421). This was v0.34.0's known issue; with the toggle on and `CHOUDOUFU_NEW_RUNTIME_STRICT=1`, corpus-lambda-simple now clears, `day2_rename` included.
- Changed: claim 40's ssm steps are proven on floci and on real AWS at `8fe40da8f9`, after the store moved to `DeleteParameter` (#2424). The scenario's time budget is 15 minutes, its measured floci runtime (#2425), and a smoke stall now names the call it killed and keeps per-call logs (#2423).

## choudoufu v0.34.0 (2026-11-12)

Built on OpenTofu 1.14.0-dev (upstream main `aa3eb66a0c`), up from 1.13.2 (#2336). choudoufu now follows upstream `main` between upstream releases, so releases cut between upstream tags are built on a `1.14.0-dev` base and `choudoufu version` reports that base as `1.14.0-dev` (#2256, ruling 2). A release binary is recognised by a build flag, not by its version string, so a `-dev` base opens nothing by accident (#2336). `TOFU_X_EXPERIMENTAL_RUNTIME_NEXT`, upstream's opt-in for the command layer, is ignored by a release binary. `TOFU_X_EXPERIMENTAL_RUNTIME`, its opt-in for plan and apply, is opened on purpose in every build: see the first entry below.

Board snapshot: [`live/history/v0.34.0.json`](live/history/v0.34.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.33.0.json live/history/v0.34.0.json`):

### Board movement

- Core estates: 22/23 clear -> 22/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

The board measures the default runtime. The new-runtime runs listed below are not board rows.

- New: OpenTofu's new runtime as a toggle (#2256, #2337). `TOFU_X_EXPERIMENTAL_RUNTIME=1`, upstream's own variable and no choudoufu-specific name, runs plan and apply on upstream's new engine (`internal/engine`) in any build, release builds included. Without it nothing changes: the default runtime is the one every earlier release ran. Every run on the toggle prints the warning "Running on OpenTofu's experimental new runtime", which lists the differences accepted rather than refused (Ctrl-C during apply, state after a failed apply, deprecation warnings and built-in lint rules not shown, per-resource tracing spans). The toggle counts as done when the maintainer's light re-measure of a few estates with the toggle on, and the six `live/override-repro/` runs with and without it, have passed. With the toggle on and `CHOUDOUFU_NEW_RUNTIME_STRICT=1`, corpus-iam-policy, reference-ec2-vpc, reference-azure and reference-k8s clear at `2816f47bb0`; corpus-lambda-simple does not (known issue below). The six override-repro runs have not been run with the toggle on.
- New: the toggle refuses what the new runtime can't do yet, with "Not supported on the new runtime yet", instead of planning it wrongly. The refusals are generated from the gap table, `internal/live/newruntime/gaps.json`, which names for each row what closes it and the upstream issue it waits on. Refused before planning: data blocks other than the ones the in-run estates port covers (`#4058`), `removed` blocks (`#4686`), `moved` blocks outside live mode (`#4693`), variable validation, check blocks and pre/postconditions (`#4390`), `sensitive = true` and `sensitive()` (`#4360`), `lifecycle { destroy }` (`#4682`), state holding deposed objects, and `tofu test` (`#4741`). Refused after planning: a replace outside live mode (`#4714`). Refused inside the engine: any deferred action not caused by `-target` or `-exclude` (`#4697`). The same checks run on `apply PLANFILE`. A plan saved on the default runtime can't be applied with the toggle on; re-plan with it on.
- New: live mode runs on the toggle (#2339, #2340, #2341, #2342, #2343). The new engine writes and verifies ownership markers at plan time, at the final plan and after create, writes per-instance records, resolves identity through upstream's import path, and marks the create half of a replace in both orderings. A failed create is tainted and nothing else is, as on the default runtime (#353). Live mode stays refused under `TOFU_X_EXPERIMENTAL_RUNTIME_NEXT`, upstream's opt-in for a command layer it describes as not yet stable (#2339).
- New: destroy-time arguments from configuration on the new runtime (#2344). The six overrides from v0.33.0 (`skip_final_snapshot`, `final_snapshot_identifier`, `delete_automated_backups`, `force_destroy`, `force_delete`) act on both runtimes. The port goes when upstream closes `#3472`.
- New: choudoufu follows upstream OpenTofu `main` (#2256). A sync runs every two weeks while upstream's runtime work is active, and at every upstream release tag, one PR each. `scripts/upstream-sync.sh` (#2335) grafts the upstream ref as a raw tree, merges a rewritten twin, re-pins the base, and refuses a wrong graft or an incomplete rewrite; `scripts/upstream-sync.sh --report` prints the state of every upstream issue in the gap table. The checklist is the upstream-sync skill, `.claude/skills/upstream-sync/SKILL.md` (#2362). When upstream ships a piece the fork patched, the next sync swaps in upstream's code and drops the gap row, so the fork's patches shrink as upstream lands rather than piling up.
- New: the experimental lane (#2338). `.github/workflows/experimental-runtime.yml` runs the fork's packages, live ones included, with the toggle on, on every pull request and on `main`. `live/experimental-runtime/expected-failures.json` lists the tests expected to fail, each with the gap-table row behind it. The ratchet (`make test-experimental-ratchet`) fails a run that has an unlisted failure, a listed test that now passes and was not taken off, or a run that stopped early. The list only shrinks, and a marker, identity or record test may never go on it.
- Changed: `TOFU_X_EXPERIMENTAL_RUNTIME_NEXT` stays closed in release builds (#2336). Upstream says the command layer it gates "is not yet stable enough for day to day use" (`#4823`). `TestNewRuntimeEnabledClosedInReleaseBuild` guards it.
- Fixed: destroy-time arguments from configuration (v0.33.0) never acted on a real provider, on either runtime. Plugin providers are wrapped as `*wrappedLister` since #2324, and the lookup matched only `*wrapped`, so v0.33.0 shipped the overrides without them taking effect on a destroy. They act now, and stay on by default (#2365).
- Fixed: a saved plan made on the new runtime read back with every value marked sensitive, because the planfile writer stored every mark as a sensitive path. The live approval guard then refused it. Only sensitive marks are written now (#2366).
- Fixed: live root outputs shut down the plan's provider manager after the upstream merge, because upstream's `Context.Eval` now returns a `done` that stops every provider, and later schema reads failed (#2359).
- Fixed: on the new runtime, an orphan whose state records `lifecycle { destroy = false }` has no resource block for the configuration check to see, and would have been deleted. It is refused (#2364).
- Fixed, on the new runtime: unchanged objects dropped from the plan with refresh skipped, which live mode always does, so their dependents saw null at apply (#2367); resolved imports not read back with refresh skipped (#2357); `-parallelism` ignored; `tofu import` panicking with no state; a refused (nil) plan panicking `Apply` (#2365).
- Measured: the upstream merge of `aa3eb66a0c` had 58 content conflicts, 5 modify/delete and 0 rename/delete, as the audit predicted. The lane at `a715063250`: 4,753 passed, 209 failed, 200 skipped (137 by `SkipExperimental`), 0 unfinished, `RATCHET: PASS`. The 209 expected failures are 124 in `internal/tofu`, 82 in `internal/command` and 3 in `internal/live/projection`; most fail on a refusal by design, and 16 are upstream behaviour in `internal/command` tests that upstream's own lane never runs. Of the fork's 57 `internal/tofu` tests, 6 are on the list (4 in-run estate reads, 2 tracing spans), against an estimate of about 19 of 28. No marker or identity test is on it. With #2372 the list is 199: 10 in-run estate and estate-output tests came off it, and the ratchet reads `RATCHET: PASS 199 expected failure(s), 137 skipped by SkipExperimental`.
- New: in-run estates and the builtin `terraform_estate_outputs` data source work on the new runtime (#2370, #2372). They run through a fork port that is built to be removed: the logic is one fork-owned package, `internal/engine/forkport/inrunestates`, and every call site and adapter file is commented `choudoufu fork port (#2370): remove when upstream #4058 lands`, so `grep -rn "fork port (#2370)" internal/` lists them. A block naming an estate the run applies as a module is answered from that module's outputs, and deferred to the apply while the module has changes pending. Any other `terraform_estate_outputs` block is read from the provider at plan time. `CHOUDOUFU_NEW_RUNTIME_NO_FORK_PORTS=1` turns the port off and restores the `data-sources` refusal. Every other data source is still refused. The gap table gains an `in-run-estates` row naming the port, its switch and upstream `#4058`; the port, its call sites and the row go when upstream's data-resource support lands.
- New: fork ports on the new runtime have a registry, a switch each, and an expiry (#2376). `internal/engine/forkport` lists every port with its gap rows and the upstream issues that end it. `CHOUDOUFU_NEW_RUNTIME_NO_FORK_PORTS=1` still turns them all off, and `CHOUDOUFU_NEW_RUNTIME_NO_PORT_<NAME>=1` turns one off, `CHOUDOUFU_NEW_RUNTIME_NO_PORT_INRUNESTATES=1` for the in-run estates port. Off, the gap row's refusal comes back. `scripts/upstream-sync.sh --report` prints each port's expiry issues and `EXPIRE: remove port <name>` once they have all closed, and `live/NEW-RUNTIME.md` lists the ports.
- New, on the new runtime: Ctrl-C and stop reach the providers and provisioners, and a stopped plan or apply fails with `execution halted`, as on the default runtime. Plan and apply also open the fork's `Graph walk` span and the per-resource-instance spans under it, with the span budget and aggregate summaries (#1898). Both are fork ports (#2381): `internal/engine/forkport/cancel` and `internal/engine/forkport/tracing`, off with `CHOUDOUFU_NEW_RUNTIME_NO_PORT_CANCEL=1` and `CHOUDOUFU_NEW_RUNTIME_NO_PORT_TRACING=1`. Upstream has filed no issue for either, so each goes when its gap row (`cancel`, `tracing-spans`) closes. Four tests leave the expected-failures list.
- Changed: on the new runtime, `moved` blocks outside live mode and state holding deposed objects are no longer refused (#2378). Both were checked before writing a fork port, and neither needed one: upstream's engine already executes moves, including the "Moved resource instances excluded by targeting" error under `-target` and `-exclude`, and already upgrades, refreshes and deletes deposed objects. 14 tests left the lane's expected failures. A `removed` block (`#4686`) and `lifecycle { destroy = false }` on a deposed object (`#4682`) are still refused by their own rows.
- New: variable validation on the new runtime (#2379). Upstream already checks validation blocks, but refused a condition derived from a sensitive value as "Invalid check condition"; the old runtime discards the condition's marks. The fork port `internal/engine/forkport/conditions` does the same at upstream's one check-rule site, which output preconditions share, so the `variable-validation` row no longer refuses validation blocks. `CHOUDOUFU_NEW_RUNTIME_NO_PORT_CONDITIONS=1` turns it off and brings the refusal back. No upstream issue is filed, so the port goes when its row closes. Six `internal/tofu` tests left the expected-failures list.
- New: `moved` blocks work in live mode on the new runtime (#2374, #2375). The live backend finds the moved resource by the marker that still carries its old address and binds it to the new one before the engine runs, so the move applies as an in-place tag update. No engine patch is needed: upstream's planner ignores a `moved` source that has no state entry and plans the object at its new address. Outside live mode `moved` stays refused (`#4693`). A new `moved-live` row refuses in live mode the shapes live lint already refuses: a source that is still declared, a cross-type move, and a block whose endpoints don't resolve.
- New: [How choudoufu differs from upstream](https://intentius.io/choudoufu/how-it-works/upstream/), a docs page, and `live/NEW-RUNTIME.md`, both generated from the gap table by `go run ./tools/upstreamdoc-gen` (#2373).
- Fixed, on the new runtime: `apply -destroy` records the destroy plan mode. Upstream's engine always reported `NormalMode`, so a destroy never counted as a whole destroy and a producer's recorded outputs were kept (#2372).
- Fixed, in upstream code the fork carries: the exec graph compiler's `compileOpDataRead` never read the metadata operand that the graph builder gives `opDataRead`. It does now (#2372).
- Changed: with `TOFU_X_EXPERIMENTAL_RUNTIME` set, a run the new runtime can't handle falls back to the default runtime for the whole run instead of being refused (#2397). A configuration the preflight refuses plans on the default runtime; a plan refused by the post-plan check or inside planning (the `destroy-target` and `deferral` rows) is discarded and planned again on the default runtime, which is safe because planning writes nothing. The run prints "Ran on the default runtime, not the new runtime", naming the gap rows and their upstream issues, and not the new-runtime warning, so the output says which runtime ran. Apply follows the plan: one with an execution graph runs on the new runtime, one without on the default runtime. `tofu test` runs on the default runtime the same way. `CHOUDOUFU_NEW_RUNTIME_STRICT=1` keeps the refusals; the experimental lane sets it, so its expected-failures list still measures the new runtime.
- New: secret values in SSM Parameter Store, the write path (#2393 unit S1, design #1515). Under `strict { secrets = "ssm" }` with a `record_store "s3"`, each value at a record's sensitive paths, the provider's private bytes and each sensitive residue value go to a SecureString parameter under the `ssm` block's customer managed key, and the S3 record keeps a reference in its place. Parameters are created with `Overwrite: false` under names no other write uses, before the record's `If-Match` write, which stays the only thing that decides a concurrent write. A loser's parameters are orphans; a winner deletes what it superseded; `SSMSecretsStore.SweepOrphans` deletes unreferenced parameters older than a day. Reads resolve references ten names a call with backoff on throttling, and a missing parameter is a named error, never a null. A value over 4 KB uses the advanced tier and every run announces it with its $0.05 per parameter-month. A planned count over 10,000 standard parameters is refused before the first write. With the setting off, records are byte-identical to before.
- New: claim 40 covers `strict { secrets = "ssm" }` (#2393 unit S3). After its refuse steps, `just smoke no-secret-survives-in-what-the-tool-keeps` applies the same database estate under ssm with a customer managed key, parameter path and record bucket of the run's own, and checks that `alias/aws/ssm` is refused by name, that a copy of every record version in the bucket holds `secret_refs` and no copy of the password, that each parameter is a SecureString under the run's key and the password's decrypts to it, that the replan is `No changes.`, that a rotation deletes the superseded parameter, and that teardown leaves nothing under the path. Its `BREAK=1` arm sets the test-only `CHOUDOUFU_TEST_SSM_LEAK_PLAINTEXT=1`, which writes each value into the ssm record as well, and the scan must find it. Lint now refuses a `kms_key_id` spelled `alias/aws/...` at plan time, because the first-contact contract only runs at the record write after the apply has created resources. On floci the pinned emulator stores no SSM `KeyId`, so the floci arm accepts a missing one and the key is checked by the real-AWS scenario below (#2419).
- New: `choudoufu live-sweep-secrets` (#2393 follow-up 2). Under `strict { secrets = "ssm" }` it lists the parameters under the estate's namespace that no record references and that are older than the 24-hour grace period, and with `-delete` deletes them through `SweepOrphans`, which never deletes a referenced parameter. The default changes nothing; `-json` prints one document.
- Changed: the `ssm` secrets capacity check counts from the plan (#2393 follow-up 1). The post-plan step counts every record's references, less the plan's deletes, plus each record-backed create or change from its planned value, refuses a plan or apply over the tier's ceiling before the first write, and hands the count to the store. It used to check, at the first write, only what the run had read plus that one write's own parameters, so a large greenfield apply passed and met the ceiling partway. An apply of a saved plan still checks the lower bound.
- Changed: the advanced-tier announcement and a waived `ssm` contract assertion are warning diagnostics in plan, apply, `live-plan`, `live-mv` and `live-import` output, `-json` included, instead of lines on standard error (#2393 follow-up 3).
- Fixed: the `ssm` secrets store called `DescribeParameters` and `DeleteParameters`, which the published `render-policy.sh --ssm-path` rendering does not grant, so under that policy every superseded-value delete and the orphan sweep were denied. It now lists with `GetParametersByPath` (no decryption) and deletes with `DeleteParameter`, the actions the policy grants, and `TestIAMRenderingGrantsEverySSMCallTheStoreMakes` holds the store's SSM interface to the rendering.

- New: claim 40's ssm steps on a real AWS account (#2401). `SMOKE_REAL_AWS=1 just smoke secrets-in-ssm-on-real-aws` runs them against AWS with a KMS key of the run's own, scheduled for deletion at teardown, and passed both arms; `live/smoke/evidence/secrets-in-ssm-on-real-aws.lastrun.json` is the record.
- New, on the new runtime: five more fork ports, each in `internal/engine/forkport`, each with its `CHOUDOUFU_NEW_RUNTIME_NO_PORT_<NAME>=1` switch and an expiry comment naming the upstream issue that retires it. `forget` handles `removed` blocks and `lifecycle { destroy = false }` (#2411, `#4686`, `#4682`); `checkrules` runs check blocks and resource pre- and postconditions (#2412) and records check results (#2416, `#4390`); `sensitive` handles `sensitive = true` and `sensitive()` (#2413, `#4360`); `datasources` reads data blocks, from upstream's data resource support cherry-picked from `#4740` (#2417, `#4058`). Their gap rows no longer refuse. The experimental lane's expected failures are down to 42, from 209 at the upstream merge.
- Fixed, on the new runtime: a `depends_on` value reaching the provider marked (#2402, #2405); attributes written as blocks refused (#2404); a stopped apply starting another resource's apply (#2406); the marker adjuster and identity resolver refusing values carrying the engine's own marks (#2407, #2408). With every fork port off, the new runtime still stores a schema-sensitive value as sensitive (#2413).
- Fixed: a JSON output that differs from the record only in spacing or key order no longer plans a change (#2403).
- Known issue, on the new runtime only: applying a `moved` block that renames a whole module panics with "invalid move" (found by corpus-lambda-simple with the toggle on). The default runtime is not affected.
- Changed: Go 1.27.4. The legacy command-line implementation (`TOFU_EXPERIMENTAL_CLI_ENABLED=false`) is gone, as upstream removed it; every command, live ones included, runs on the CLI that has been the default since 1.13.
- Fixed (from upstream main): the local state backend persists state again on an error during the first run (`#4811`).

- Removed: `examples/ci-pipelines` and `examples/pipeline-governance`. terragucci runs choudoufu from CI, so the docs' CI/CD how-to is now [CI with terragucci](https://intentius.io/choudoufu/docs/terragucci/), and `/docs/use/cicd/` redirects there. Releases no longer need a follow-up pin pull request.

## choudoufu v0.33.0 (2026-11-05)

Built on OpenTofu 1.13.2 (upstream tag v1.13.2 `765062032c`), up from 1.13.0 (#2242). Board snapshot: [`live/history/v0.33.0.json`](live/history/v0.33.0.json). The two upstream patch releases bring:

- Go 1.27.3, which filters out compromised intermediate certificates (GO-2026-6809).
- Ephemeral output values are re-evaluated during apply instead of sometimes reusing a stale plan-time value.
- Plan files made from a configuration that uses symbol libraries now carry those files and apply again.
- `choudoufu -chdir=DIR -version` prints the version instead of failing.
- Autocompletion for `workspace select` and `workspace delete` predicts existing workspace names again.
- `show -json` on a plan file works again when the configuration has ephemeral resources, and a `lifecycle` `destroy` expression with references reports an error rather than crashing.

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.32.0.json live/history/v0.33.0.json`):

### Board movement

- Core estates: 22/23 clear -> 22/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

Every board row was last measured on OpenTofu 1.13.0; none was re-measured on 1.13.2 for this release, as at v0.20.0. Spot checks of four estates on 1.13.2 (corpus-vpc-complete, corpus-alb-complete, corpus-rds-complete-postgres, corpus-s3-bucket-complete) found two of the bugs fixed below, and one in the new overrides that never shipped (#2324); they are not board evidence.

- New: provider behaviour overrides (#2309, #2317). choudoufu carries fixes for long-standing `hashicorp/aws` provider bugs in the engine, with the stock provider unchanged: no provider fork, no patched build, on every backend (`live`, S3 or local state). They are on by default. Every override that acts on a resource adds a warning to the plan naming itself, the upstream issue it stands in for and how to turn it off: `CHOUDOUFU_PROVIDER_OVERRIDES=off` turns all of them off for a run, and `CHOUDOUFU_PROVIDER_OVERRIDES=-name` turns off one. An override declares the provider attributes it reads and is skipped, with a warning, when the installed provider's schema differs. None adds an argument or writes state that stock OpenTofu would not, so turning them off, or going back to stock OpenTofu, brings back the stock plan and nothing else. Each was reproduced and then proven on real AWS with provider 6.71.0; the reproductions are in `live/override-repro`, and the table, with each override's upstream issue, its stock alternative and its credits, is `live/overrides.json`.
- New: destroy-time arguments from configuration (#2317, #2320). Changing `skip_final_snapshot`, `force_destroy` or `force_delete` in configuration and then destroying now uses the configured value, where stock OpenTofu destroys with the value last applied and fails (`opentofu/opentofu#3472`). This covers `aws_rds_cluster`, `aws_db_instance`, `aws_s3_bucket`, `aws_iam_user`, `aws_route53_zone` and `aws_ecr_repository`, while the resource is still in configuration. The destroy plan shows the value it will use. This runs on the current runtime only.
- Changed: examples name the cloud they run on instead of saying AWS-only (#2241). The site and README use the product's new short phrase (#2316), the home page's top comes from the shared product data, and the README's prose lint now fails the build.
- Fixed: a declared type whose list call needs a parent, such as `aws_lb_listener` and `aws_lb_listener_rule`, is found through the estate's tag index instead of failing discovery with "Missing required list argument" (#2327).
- Fixed: a root output whose recorded value differs from the plan only by `""` against `null` in a string attribute, as the AWS provider reports unset strings, no longer plans an update on every run (#2330).

PROVIDER OVERRIDES:

On by default; `CHOUDOUFU_PROVIDER_OVERRIDES=-name` turns one off, `CHOUDOUFU_PROVIDER_OVERRIDES=off` all of them (#2309).

- `aws-alb-target-group-replace-in-use`: Replacing a target group that keeps its name deletes it first, which fails with ResourceInUse while a listener or rule forwards to it. Stands in for `hashicorp/terraform-provider-aws#16889`. Thanks to Zogoo (reported the bug). Added in 6c73918bd7.
- `aws-amplify-app-custom-headers`: custom_headers written as YAML plans an update on every plan, because AWS returns the same headers as JSON without the customHeaders root key. Stands in for `hashicorp/terraform-provider-aws#34318`. Thanks to KholdStare (reported the bug). Added in 0f111cd7c0.
- `aws-appconfig-hosted-configuration-version-flag-timestamps`: The _createdAt and _updatedAt keys AppConfig adds to feature-flag content replace an unchanged version on every plan. Stands in for `hashicorp/terraform-provider-aws#44847`. Thanks to KyMidd (reported the bug and wrote the fix in the upstream pull request). Added in 6d61494f9a.
- `aws-backup-region-settings-subset`: Configuring some resource types in resource_type_opt_in_preference or resource_type_management_preference plans every other type AWS returns as removed on every plan. Stands in for `hashicorp/terraform-provider-aws#22744`. Thanks to MitchellGerdisch (reported the bug). Added in 0f111cd7c0.
- `aws-db-instance-destroy-from-config`: Destroy ignores skip_final_snapshot, final_snapshot_identifier and delete_automated_backups as configured, using the values last applied. Stands in for `opentofu/opentofu#3472`. Thanks to progloto (reported the bug to OpenTofu). Added in d36b28b81b.
- `aws-ecr-repository-destroy-from-config`: Destroy ignores force_delete as configured, so a repository with images fails to delete until it has been applied. Stands in for `opentofu/opentofu#3472`. Thanks to progloto (reported the bug to OpenTofu). Added in d36b28b81b.
- `aws-elasticache-user-no-password`: authentication_mode type "no-password-required" plans an update to "no-password" on every plan. Stands in for `hashicorp/terraform-provider-aws#42712`. Thanks to rickychew77 (reported the bug) and linkvt (wrote the fix in the upstream pull request). Added in a4d3e98d49.
- `aws-iam-user-destroy-from-config`: Destroy ignores force_destroy as configured, so a user with keys or a login profile made outside OpenTofu fails to delete until it has been applied. Stands in for `opentofu/opentofu#3472`. Thanks to progloto (reported the bug to OpenTofu). Added in d36b28b81b.
- `aws-lb-target-group-replace-in-use`: Replacing a target group that keeps its name deletes it first, which fails with ResourceInUse while a listener or rule forwards to it. Stands in for `hashicorp/terraform-provider-aws#16889`. Thanks to Zogoo (reported the bug). Added in 77b9ff09b3.
- `aws-rds-cluster-destroy-from-config`: Destroy ignores skip_final_snapshot and final_snapshot_identifier as configured, using the values last applied. Stands in for `hashicorp/terraform-provider-aws#2588`. Thanks to andrei-dascalu (reported the bug) and progloto (reported the bug to OpenTofu). Added in 97417ffca9.
- `aws-route-table-route-empty-strings`: Changing one inline route lists every route removed and re-added, because unset route fields are null in configuration and "" in state. Stands in for `hashicorp/terraform-provider-aws#17198`. Thanks to rajaie-sg (reported the bug). Added in 1d6662e720.
- `aws-route53-zone-destroy-from-config`: Destroy ignores force_destroy as configured, so a zone with records made outside OpenTofu fails to delete until it has been applied. Stands in for `opentofu/opentofu#3472`. Thanks to progloto (reported the bug to OpenTofu). Added in d36b28b81b.
- `aws-s3-bucket-destroy-from-config`: Destroy ignores force_destroy as configured, so a bucket with objects fails to delete until force_destroy has been applied. Stands in for `opentofu/opentofu#3472`. Thanks to progloto (reported the bug to OpenTofu). Added in d36b28b81b.
- `aws-security-group-rule-cidr-order`: Reordering the same CIDRs in cidr_blocks or ipv6_cidr_blocks replaces the rule. Stands in for `hashicorp/terraform-provider-aws#19082`. Thanks to Gowiem (reported the bug). Added in 7e3f4b0632.

## choudoufu v0.32.0 (2026-10-29)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Board snapshot: [`live/history/v0.32.0.json`](live/history/v0.32.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.31.0.json live/history/v0.32.0.json`):

### Board movement

- Core estates: 23/23 clear -> 22/23 clear (-1)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

The core count moves because `corpus-eks-managed-node-group` (#2291) joins the board unmeasured; no estate that was clear regressed.

- New: `choudoufu investigate [NAME [INPUT] [name=value ...]]` answers one named, read-only question (#2280). Four native lookups need no graph: `owner` (the estate and address owning an AWS ARN, from one live marker read), `history` (a record's versions), `foreign` (the live resources nobody declares, from a `live-plan -json` document) and `affected` (the roots a git range touches). Every other name is one of chant's investigation templates (INTENTIUS/chant#4531), read as data from an installed chant: a path template runs through `chant search`, a Cypher template goes to behold's graph through `behold mcp`'s `ask`, and without behold it is reported unavailable. Each answer says what it read, what that cost and how fresh it is. `choudoufu mcp` serves the same investigations over stdio MCP, re-exports behold's `ask`, `show`, `shot` and `capabilities` under `behold:` when a behold binary is present, and passes chant's Ops through under `chant:` in a chant project, with `op-approve` left out unless `-allow-op-approve` is given. One guided recipe, `safe-to-delete`, is served as a prompt.
- New: `choudoufu live-graph DIR -json [-from-plan=<file>] [-history]` prints the estate's graph as one JSON document in chant's engine graph shape (INTENTIUS/chant#4520): a node per resource and data block, keyed by address, and per instance a literal `count`/`for_each` or the live plan names; reference edges found without a provider schema, all `grain: "block"`; one node per estate the configuration reads. Facts (ownership, markers, ownedBy, import id, observedAt) come only from a `live-plan -json` document; `-history` adds each record's version ids and times. It writes nothing, starts no provider and prints no argument value (#2285). `live-plan -json` now carries `observed_at`, when its live read started.
- New: `choudoufu live-import -adopt=FILE -index-store=DIR -estate=NAME [-approve]` adopts the resources an adoption file selects (#2287). It reads an `adopt: v1` file (chant's schema, vendored with its sha, #2286), settles each Terraform type from the selection or the registry, and refuses before any provider call a type that is not importable or an AWS type whose tags are create-only. Import ids come from `pkg/identity`, which now also carries the Cloud Control id translation.
- New: a live root with no `record_store` takes its store and estate from the `backend` block kept beside the `live` block (#2293): `s3`, `gcs` or `azurerm` to the same kind of store, under `tofu-records/<estate>/`. An explicit `record_store` wins. The estate resolves from `-estate`, then `tofu-estate` tags, then the backend key, then the root path, so no existing root changes name. `init`, `plan` and `live-plan` print the store and estate on stderr every run, `live-check -json` carries `estate_source` and `record_store`, and `live-import` with no `-state` reads the old state through the backend block.
- Changed: the docs stop telling users to delete the `backend` block (#2294). It is kept and ignored for state, holds the records when no `record_store` is declared, and feeds `live-import`. The migrate pages gain a section on archiving the old state, which the outputs-only publish never overwrites.
- New: `choudoufu live-plan -resource=ADDR` plans one managed resource and its upstream cone without the sweep or a store listing, and prints one drift record per instance as NDJSON in chant's drift record v1 shape, with the run's own read account (#2245). The Kubernetes, GCP and Azure cone legs are covered by command-level tests (#2266, #2267), and Kubernetes instances whose names the evaluator refused now join the cone.
- New: joint-run plan files drop every sensitive planned value and keep an HMAC-SHA256 of each known one (#2277). `apply` plans again, checks each recomputed value against its hash and refuses (exit 3), naming the unit and address, on a mismatch or a missing key. The key is random per session and kept in the 0700 session directory, or taken from `CHOUDOUFU_PLAN_HMAC_KEY` when set. Each unit's `-out` file is written 0600 and leaves out the other units' sensitive inputs (#2270); an apply rebuilt from a plan file reads them back from those units' own files and refuses, naming the unit, when one is missing. Joint runs also gain tests for the single-unit path, one plan per set and per-unit inputs (#2218, #2219).
- New: an apply that publishes a configuration's outputs to the ignored backend now warns, naming each sensitive output it left out (#2217).
- Changed: GCP resource types whose names the server assigns (Vertex AI datasets, indexes, index endpoints, reasoning engines and tensorboards, Document AI schemas, Transcoder jobs, Service Directory namespaces, reCAPTCHA Enterprise keys, Managed AD domains) are listed through their own service at every project and location the configuration names, instead of from the lagging Cloud Asset Inventory index. Two objects on one address are a named collision, and a list that cannot be made warns and falls back (#2264). `gcpsweep` now derives a lister for 153 covered types at 28 services (#2264), and Cloud SQL, GKE clusters and Assured Workloads are listed per type too (#2274). List consistency is claimed for Cloud Storage only; every other GCP service binds, consistency unmeasured.
- New: `live-check` runs `live-plan`'s second identity pass offline (#2297), so a value only a provider knows, such as the acm module's route53 validation records, no longer reads as unresolved. A declared, writable `local`, `s3`, `gcs` or `azurerm` record store, or one derived from the backend, settles the offline stamp check (#2296); the report says when it assumed this (`store_assumed_writable`, `record_only`). A data-source read that `live-plan` resolves no longer counts as blocking: `blocked` skips it and `reads` counts the sites (#2295).
- New: a provider `ignore_tags` that covers the ownership markers is refused (`ignore-tags`), because the provider strips ignored keys on every read and the markers could never be seen or repaired through it (#2290). The text and the refusal name the standing `tags` diff this leaves.
- New: an AWS resource whose `tags`, `default_tags` and markers add up to more than 50 is refused (`aws-tag-count`), the AWS twin of `gcp-label-count` (#2131).
- New: a module compatibility table on the AWS compatibility page (#2292). `live/module-compat.json` holds two tiers: a static tier of 31 terraform-aws-modules examples (verdict, eligible-read count, linked refusal ids) and the gauntlet tier of estates whose last run is current. The `eks` row moves to terraform-aws-eks v21.29.0 (#2298), with a managed-node-group estate (#2291).
- Fixed: the `Optional+Computed` read no longer plans an unrecorded attribute unknown. A flat string attribute with no record is read again with a sentinel to find the projected prior (#2261, #2269), and a sensitive or marked value is never probed (#2269, #2278).
- Fixed: `LocalStore.PutIfAbsent` writes a temp file and links it into place, so a concurrent reader never sees an empty record (#2259).
- Changed: the six sweep and store packages (`staterecord`, the Kubernetes, GCP and Azure sweeps, `k8stest`) and per-type identity knowledge moved from `internal/` to `pkg/` (#2244, #2281). The sweeps take credentials, endpoints, HTTP client and marker keys from the caller.
- Changed: bucket contract checks for `s3`, `gcs` and `azurerm` stores are held to chant's shared fixtures (#2293).
- Changed: claims cite `go_test` proofs recorded from main's CI, and terragucci's rows as extra proofs (#2288, #2299, #2301); 39 claim numbers are retired or reserved, 13 remain. The example pipelines point at terragucci's scenarios (#2302), and the `terralith` estate is for scale only (#2303).
- Changed: the README and docs site describe choudoufu as "OpenTofu with per-resource locking." and name terragucci as the tool that runs it with `binary: choudoufu`. The claims, proof and board highlights are off the site and README; `EVIDENCE.md` now indexes the claims table and the gauntlet board, with its numbers updated at each release.

## choudoufu v0.31.0 (2026-10-24)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Board snapshot: [`live/history/v0.31.0.json`](live/history/v0.31.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.30.0.json live/history/v0.31.0.json`):

### Board movement

- Core estates: 23/23 clear -> 23/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

### Readiness

- `azure` (azurerm 5.10.0) and `google` readiness added to the snapshot.

- Added: a `-refresh=false` plan with `reads = "selective"` serves cached
  `aws_route53_record` instances from one listing per hosted zone (GitHub
  issue #2232). The listing goes through the record's own provider
  configuration and the provider's `aws_route53_record` list resource, and
  a record is served only when the listing holds exactly its zone, name,
  type and set identifier with values equal to the cache's; anything else
  is read. On floci, 60 records in one zone planned in 7 requests instead
  of 126, with identical output. Default plans are unchanged.
- Added: the 14 azurerm composite and association types derive their id as
  azurerm builds it (GitHub issue #2204). Eleven join two ARM ids with `|`
  (`commonids.CompositeResourceID`) and the three
  `azurerm_subnet_*_association` types use the subnet's id.
  `tools/azurerm-id-gen` checks each type against azurerm 5.10.0's id code
  before it records one, and a unit test holds the derived id to azurerm's
  own `ID()` format on a fixture. A type that fails a check stays refused
  with its reason. Not run against Azure.
- Changed: claims hold only the promise and its proof. A cell is `proven`
  or `n/a`; `unproven`, `open`, `restated` and the stale marking are gone,
  and each proof shows the date and commit it last ran. Claim 47 left the
  list, its number reserved. Removed caveats are GitHub issues. A Go test
  (`TestClaimWordingIsProofOnly`) fails on hedging words in the claims, the
  table and the site's proof pages and figures. The home page's figures
  read "Proven" with a count and a last run.
- Changed: a claim cell keeps its last measured result across releases. A
  scenario proof may carry `last_run` (status, claim, commit, date,
  version), and `live/CLAIMS.md` and the site mark any run older than the
  newest release stale instead of reading the cell unproven. 34 proofs
  get back the result #2028 dropped, restored from `claims.json` at
  958bcf7f2d (v0.26.0), so 18 cells read proven again, all stale;
  `live/claims_last_run_test.go` holds each entry to git history.

## choudoufu v0.30.0 (2026-10-18)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Board snapshot: [`live/history/v0.30.0.json`](live/history/v0.30.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.29.1.json live/history/v0.30.0.json`):

### Board movement

- Core estates: 23/23 clear -> 23/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

### Emulator

- Repinned from `ghcr.io/lex00/floci@sha256:ff46eb8d1b73a9727948d1a194a660972e44cc64164a486548da7cb468a09144` to `ghcr.io/lex00/floci@sha256:5ec92ae8046445d62c0009590dd09f04560886e5a5ef31248cb3fcc09b2961ec`

- Emulator repinned from `ghcr.io/lex00/floci@sha256:ff46eb8d...` to
  `ghcr.io/lex00/floci@sha256:5ec92ae8...` (lex00/floci#228, the old pin's
  `39d9c7c` plus `c688f52`): EKS `TagResource`, `UntagResource` and
  `ListTagsForResource` now accept node group and Fargate profile ARNs as
  well as cluster ARNs, as AWS does. Part of #2047.

- Changed: plan output for root outputs. With a record store, a
  non-sensitive root output's prior value is now the value the estate
  recorded under `tofu-outputs/<estate>/`, as a stock state file's stored
  output is, instead of the value evaluated from the configuration. A new
  output plans as `create` with `before: null`, and a changed constant
  output plans as `update` from the recorded value. Both used to plan as
  `no-op`. An estate whose outputs were never recorded (migrated before
  `tofu-outputs` existed and not applied since) plans its outputs as creates
  once, and the next apply records them. With no record store, for a
  sensitive output, or when the record cannot be read, the evaluated value is
  still used, as before. This reverses the rule #349 set (#2073, #2085).
- Fixed: `live-cone` and `plan -cone` read the base module of a root in a
  repository subdirectory. Before, the base listing came back empty and every
  cone for such a root fell back to a full plan under a provider, live or
  terraform block guard. The fallback reason now says a block was added when
  it has no counterpart at base (#2062, #2081).
- Fixed: `live-mv` on a `kubernetes_manifest` object re-reads the object and
  repeats the server's dry run when a controller wrote it between the read
  and the dry run, instead of refusing the move as a mutating webhook
  rewrite. After five tries it refuses with "Live object kept changing"
  (#2050, #2082).

- `live-cone` and `plan -cone=BASE` read a root in a repository subdirectory from the same subdirectory at `BASE`, at any depth and through a symlinked working directory, so several estates in one repository each plan only their own cone; before #2081 every such root read an empty base and fell back to a full plan naming the terraform block. A local module called through `./` or `../` resolves against the root's subdirectory. A root whose directory did not exist at `BASE`, or held no configuration there, now plans in full with the guard `root-new-at-base` saying so, instead of a guard naming whichever block tripped first (#2062).

## choudoufu v0.29.1 (2026-10-17)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Board snapshot: [`live/history/v0.29.1.json`](live/history/v0.29.1.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.29.0.json live/history/v0.29.1.json`):

### Board movement

- Core estates: 23/23 clear -> 23/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

- `live-import` no longer reports an attached `aws_iam_role` or `aws_iam_policy` as drifted when `managed_policy_arns`, `inline_policy` or `attachment_count` differ only by what the state's own attachments and inline policies wrote after the parent was read back; a hand-attached or undeclared policy still reads as drift (#2069).
- `examples/ci-pipelines` pins choudoufu v0.29.0 (#2068).

## choudoufu v0.29.0 (2026-10-16)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Board snapshot: [`live/history/v0.29.0.json`](live/history/v0.29.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.28.0.json live/history/v0.29.0.json`):

### Board movement

- Core estates: 23/23 clear -> 23/23 clear (0)
- All estates: 24/25 clear -> 24/25 clear (0)

### Newly cleared

- none

### Regressed

- none

- `live-mv` and `live-import -approve` take `-progress-json`, which writes one JSON line to stderr per resource as its marker write returns; stdout is unchanged (#2063, #2064).
- `live-mv`, `live-import` and `live-plan` help and synopses no longer say "experimental", and CONTRIBUTING.md, CHARTER.md and GOVERNANCE.md describe choudoufu by its scope, AWS and Kubernetes (#2065).
- The site lists Kubernetes as proven, and the README no longer calls the fork experimental (#2061).
- The maintainer's AWS account id is out of the current tree; examples, fixtures and evidence use `123456789012` and `oidc-bootstrap.sh` reads the account from `ACCOUNT_ID` or STS (#2060).
- The cross-estate docs cover planning a consumer on a producer's unapplied plan with `-estate-outputs-from` (#2058).
- `examples/ci-pipelines` pins choudoufu v0.28.0 (#2057).

## choudoufu v0.28.0 (2026-10-13)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Board snapshot: [`live/history/v0.28.0.json`](live/history/v0.28.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.27.0.json live/history/v0.28.0.json`):

### Board movement

- Core estates: 22/23 clear -> 23/23 clear (+1)
- All estates: 23/25 clear -> 24/25 clear (+1)

### Newly cleared

- `corpus-hongbomiao-labelbox`
- `reference-k8s-helm-argo-cd`
- `reference-k8s-helm-cloudnative-pg`
- `reference-k8s-helm-ingress-nginx`
- `reference-k8s-helm-kyverno`
- `reference-k8s-helm-metallb`
- `reference-k8s-workloads`
- `reference-k8s-yaml-rollouts`

### Regressed

- none

- `choudoufu live-cone <base>` prints the cone of the change since `<base>`: changed, deleted and refactored blocks and every block that reads them, as targets or as JSON with the guard's verdict (#1956).
- `choudoufu plan -cone=<base>` plans that cone only, opt-in. Deleted blocks' removals are proposed, co-managed type pairs widen the cone, the vouch listing narrows to the cone's types, and a saved cone plan's `apply` refuses a different cone. A guard (no base, provider, `terraform`, `live` block or lock file changed, a refactor nothing declares, over 30% of the estate, or a marked object outside the cone) plans the whole estate and says why (#1956).
- `plan -estate-outputs-from <estate>=<plan.json>` plans a downstream estate on an upstream's planned outputs, read from `show -json`; an unknown or sensitive planned output is refused, and `apply <planfile>` refuses with exit 3 until the upstream has applied the planned values. `live-plan-set` plans a reader after the root it reads and marks it `"reads": "planned"` (#2051).

- Changed: the Kubernetes sweep's clients set QPS 50 and burst 300 instead of client-go's 5 and 10, and so does the record store's Kubernetes client. One sweep against a kind cluster with 40 CRD kinds went from 17.8s to 11ms offline; in the gauntlet, day2_crash fell 35-40% on external-secrets and kyverno (#2041).
- Fixed: `live-import` re-reads a Kubernetes object whose controller wrote it between the read and the dry run, instead of refusing the stamp as a webhook rewrite (#2043, #2044). `live-mv` has the same race (#2050).
- Changed: `live-plan-set` loads each root's module tree after init, so a root whose tree does not load statically fails at the plan stage instead of planning (#2051).
- Changed: `gauntlet run` saves each estate's row as it finishes, stops every estate script on Ctrl-C and keeps finished rows, and accepts Enter sent as a carriage return (#2039). It takes `-lane`, `-not-clear` and `-stale <ref>`, sizes `-parallel auto` (the new default) from Docker's free memory, records each stage's seconds, prints the plan and an estimated time before asking, and `gauntlet status` shows progress (#2040).
- Fixed: gauntlet scripts. reference-k8s-workloads no longer reads its PodDisruptionBudget as a Pod (#2045); reference-k8s-helm-kyverno's teardown accepts that kyverno deletes its own webhooks (#2046); reference-eks's migrate expects its six untaggable instances skipped (#2048).
- Measured: the kubernetes lane reads 19 of 19 clear (#2042, #2049).

- Known: reference-eks's migrate stays red until floci tags EKS node groups (#2047, lex00/floci#228).
- Known: `plan -cone`, `-estate-outputs-from`, the rate-limit change and the runner changes are unmeasured on a cluster or emulator. Claim 47, "A plan costs its change", is unproven. `plan -cone` does not yet re-read data sources against the cache or narrow record reads (#1956).

## choudoufu v0.27.0 (2026-10-11)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Board snapshot: [`live/history/v0.27.0.json`](live/history/v0.27.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.26.0.json live/history/v0.27.0.json`):

### Board movement

- Core estates: 26/26 clear -> 22/23 clear (-4)
- All estates: 27/28 clear -> 23/25 clear (-4)

### Newly cleared

- none

### Regressed

- `corpus-hongbomiao-labelbox`
- `reference-k8s-workloads`

- Fixed: a Kubernetes object that leaves a `for_each` (a values change
  takes it out of a `helm_template` render) is destroyed at the address its
  `tofu-address` annotation names, as stock destroys the state orphan, not
  under a typed `<type>.orphan_<namespace>_<name>`. An object with no
  annotation, or one naming an instance still declared, keeps the `orphan_`
  address (#1996).

- Known: the board movement below lists corpus-hongbomiao-labelbox and
  reference-k8s-workloads as regressed. Neither failed: both took in a
  folded estate and their rows were reset to unmeasured until the
  maintainer runs them. The fixes above for #1996, #2006, #1917 and #2014,
  the no_local_state stage and the merged claim scenarios have not been
  measured on a cluster or emulator yet.

- Changed: CI now runs only gofmt, the Go unit tier and the ci-pipelines
  example's tests. The smoke, claims and gauntlet workflows are deleted; the
  scripts remain for running by hand.
- Changed: corpus-hongbomiao-harbor and corpus-hongbomiao-storage are folded into corpus-hongbomiao-labelbox and deleted. All three were 3-4 instance slices of the same repository at the same pin; the survivor now crosses all three sections (11 instances), keeping harbor's `aws_iam_user`/`aws_iam_user_policy` and storage's KMS key and alias, the only things the two carried that no other estate does. The survivor's row is reset to unmeasured until it is run again. Estates 51 -> 49, core 26 -> 24 (estate audit, 2026-10-11).
- Changed: corpus-iam-read-only-policy is deleted. It came from the same terraform-aws-iam repository as corpus-iam-policy, created one `aws_iam_policy` of the same type, and found the same defect class (#1275, the twin of iam-policy's #1271); only its eu-west-1 region was unique. Its #1275 test_apply verdict, `test_apply_count_verdict`, moved into corpus-iam-policy's script and its Go test now drives it there (`tools/gauntlet/iampolicy_counts_test.go`). Estates 49 -> 48, core 24 -> 23 (estate audit, 2026-10-11).
- Changed: reference-k8s-helm-cert-manager, reference-k8s-helm-traefik and reference-k8s-helm-sealed-secrets are deleted. helm-cert-manager renders the same 46 objects reference-k8s-cert-manager declares literally, and its whole-render pre-apply is metallb's; traefik's IngressClass and unused CRDs are covered by ingress-nginx and external-secrets; sealed-secrets' ownerless undeclared Secret is covered by argo-cd's. None was clear (all three failed day2_remove on #1996, which six kept estates still witness). live/kubernetes/COMPATIBILITY.md keeps the empty-`apiGroup` rule sealed-secrets measured; no remaining estate's chart writes the field, so it no longer names an estate. Estates 48 -> 45, kubernetes lane 23 -> 20, about 95 minutes off a full run (estate audit, 2026-10-11).
- Changed: reference-k8s-stateful is folded into reference-k8s-workloads and deleted. corpus-quickpizza already covers a StatefulSet with claim-template PVCs, and workloads already had a declared PVC, an HPA and the typed breadth. What only stateful carried moves into workloads' batch namespace: a 2-replica StatefulSet whose claim-template labels disagree with its selector (asserted at cold_deploy), a headless Service, a PodDisruptionBudget, and #1179's claim-template PVC exclusion probe in day2_remove. The survivor's row is reset to unmeasured until it is run again. Estates 45 -> 44, kubernetes lane 20 -> 19 (estate audit, 2026-10-11).
- Changed: the `[POSSIBLE DUPLICATE]` warning for `aws_route53_zone` and `aws_route53_health_check`, the two declarable types marked only after their create returns, now says that an apply killed between the create and the marker write leaves an unmarked object this check cannot tell apart from any other unowned one, and still prints the adopt command. Every other type's wording is unchanged. live/RECOVERY.md documents the window and its recovery (#2009).
- Fixed: a released `kubernetes_node_taint` no longer reads as held. A Node's `spec.taints` is an atomic list, so its manager's managedFields entry is the same leaf before and after a release; the sweep and the plan-time field-owner check now read the Node's taints back and treat that leaf over an empty list as owning nothing, so a removed block files no `orphan_<node>` and its estate is not named as the owner of another estate's taint (#1917).
- Fixed: the Kubernetes sweep lists every resource at a version that serves it. It listed each API group only at the group's preferred version, so a custom kind served at another version of its group (kyverno's ClusterPolicy at kyverno.io/v1 under a preferred v2, metallb's IPAddressPool at v1beta1 under v1beta2) was never listed: a for_each scale-down planned "No changes" and left the removed key's object on the cluster, where stock destroys it (#2006).
- Docs: live/RECOVERY.md says what a killed apply costs in residue: the re-run proposes one update for an instance whose step had returned, and records the residue then (#1953, ruled B: residue stays a final-pass write).
- Tests: 20 kubernetes-lane estate scripts now run no_local_state after greenfield, through a shared `gauntlet_kind_no_local_state` that deletes the local record store and state cache, replans, and counts both plans' API requests on the wire; corpus-govuk-cluster-services reports not_run with the reason (17 random values live only in its local store). A Go guard fails when a kubernetes-lane script never reports the stage (#1966). Not yet measured on kind.
- Changed: a claims cell reads `proven` only when every proof in it names a dated run, an evidence file with a `date` or a gauntlet stage that reads pass; otherwise it reads the new status `unproven`, and its note names the proofs with no run on record. 21 of 32 cells now read unproven, every AWS cell among them: 40 proofs had no dated run once #2018 removed the workflows that ran them. `live/proven_cell_ci_test.go` holds the rule both ways.
- Added: two proof forms in `live/smoke/claims.json`. A cell's proof may cite a gauntlet stage as `stage: "<estate>:<stage id>"`, resolved against `live/gauntlet.json` and counted only while it reads pass; a retired number may say `covered_by` a registered scenario or a stage, so its own scenario file can be deleted.
- Changed: ten claim and demo scenarios are gone, per the claims audit. Dropped as duplicates: `record-only-survives-cache-loss` (covered by claim 5's `a-killed-apply-hides-nothing`), `the-estate-answers-in-the-present-tense` (by `staleness-costs-reads`), `identity-is-a-tag.sh` (by claim 13's `two-estates-at-once` and the gauntlet's day2_rename), `backend-sets-itself-up` (by `two-writers-one-record` and the secure-configuration demo), and the `import` and `greenfield` demos (by `roundtrip`; the README's first run is now `just smoke roundtrip`). Merged: `a-new-estate-writes-its-first-record` and `objects-carry-the-estate-tag` are steps and the `BREAK_FIRST_WRITE` and `BREAK_UNTAGGED` arms of `one-bucket-many-estates`; `two-saved-plans-one-attribute` is steps 8-14 of `apply-what-was-approved` under claim 15, whose old inverse control is now `BREAK_UNMOVED=1`. `stock-when-you-need-it` loses its step 3, which was claim 14's. Retired 4, 17, 34, 36 and 41 now say `covered_by`. The merged scenarios have not run.
- Changed: claim 5 on Kubernetes is proven by the gauntlet stage `reference-k8s:day2_crash` instead of `k8s-recovery-is-a-rerun.sh`, the first stage-cited proof. `k8s-no-silent-orphans` stays: no kind estate's day2_remove strips an address annotation the way its main arm does, and its label-strip control has no stage equivalent.
- Changed: three claims merged whole into the claim whose statement already held theirs. Claim 9 "Unchanged is free" joins claim 3, now "The cache changes the cost, never the answer"; claim 8 "Stock when you need it" joins claim 6, now "Stock in, stock out, whenever you need it"; claim 44 "Reading another estate is declared" joins claim 28, now "An estate reaches only its own records, and what it declares". Their scenarios are unchanged and prove the survivor's cells. The three numbers are retired with `merged_into`, their pages are stubs, and their site URLs are aliases on the survivor's redirect. 13 claims remain.
- Docs: `live/smoke/README.md` no longer says CI reads smoke run logs, and the foreign-load benchmark and scenario stop citing the deleted `plan-cost-tracks-the-estate.sh`.
- Tests: greenfield's lost-store check in reference-k8s-helm-cloudnative-pg and reference-k8s-helm-kyverno accepts an in-place update of a `kubernetes_manifest` that touches only the recorded-only blocks `wait`, `timeouts` or `field_manager`: it prints the address and block, applies, and fails unless the replan after is empty. Any change to `manifest` or `object`, and any create, destroy or replace, still fails (#2014, ruled A).

## choudoufu v0.26.0 (2026-10-11)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Board snapshot: [`live/history/v0.26.0.json`](live/history/v0.26.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.25.0.json live/history/v0.26.0.json`):

### Board movement

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/28 clear -> 27/28 clear (0)

### Newly cleared

- none

### Regressed

- none

- New: eleven kubernetes-lane estates, each a published chart or manifest
  set rendered into `kubernetes_manifest`: traefik, metallb,
  external-secrets, cloudnative-pg, kyverno, cert-manager, keda,
  ingress-nginx, sealed-secrets and argo-cd through `helm_template`, and
  argo-rollouts' install.yaml through `file()` and `yamldecode`
  (#1974-#1989). Measured over three maintainer runs (#2008, #2010):
  external-secrets and keda clear, the other nine do not.

- Known: when a values change takes a rendered object out of a `for_each`,
  choudoufu destroys it under a typed `orphan_` address rather than the
  instance's own address, as stock does. The right object goes; the plan
  names it differently. This fails `day2_remove` on nine of the new
  estates (#1996).

- Known: on kyverno and metallb, a `for_each` scale-down after that removal
  plans "No changes" with planned imports and leaves the removed key's
  object in the cluster (#2006). Not yet known whether a later plan ever
  proposes it.

- Known: `no_local_state` reads not_run on the new estates; their scripts
  do not implement it yet (#1966).

- Changed: `gauntlet run`, `gauntlet live-cert` and every estate script ask
  the person at the terminal to type `run`, and refuse without one, so the
  gauntlet no longer runs in Actions or from an agent (#1972).
  `scripts/cut-release.sh` cuts and tags a release with no gauntlet run.

- Docs: the `helm_template` hazards `reference-k8s-helm-template` hit, one
  line each, in COMPATIBILITY (#1973).

## choudoufu v0.25.0 (2026-10-10)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Board snapshot: [`live/history/v0.25.0.json`](live/history/v0.25.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.24.0.json live/history/v0.25.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/28 clear -> 27/28 clear (0)
- Newly cleared: none
- Regressed: none

- New: `choudoufu live-history <address>` lists a record's versions, newest
  first, from the record store bucket's noncurrent versions: when each was
  written, never what it held. A `local` or `kubernetes` record store keeps
  none (#1954).

- New: a role scoped by address pattern inside one estate. Under a role
  limited to `module.app.*`, a change to `module.app` applies and the same
  change to `module.db` is refused by IAM; proven on floci with IAM
  enforcement, with its `BREAK` control. A module under `for_each` or `count`
  needs the second pattern `module.app:*` (#1955).

- New: `manifest = each.value` (or a traversal into it) on a
  `kubernetes_manifest` resolves its identity when the `for_each` element is
  wholly known and unmarked; a marked or partly unknown element is still
  refused by name (#1962).

- Fixed: with no live block, a provider's validation warnings print as stock
  OpenTofu prints them (#1925).

- Tests: the mid-apply record version chain on the Kubernetes record store
  (#1949). Gauntlet: a new kubernetes-lane estate,
  `reference-k8s-helm-template` (kube-prometheus-stack through `helm_template`
  into `kubernetes_manifest`, #1963), and the kubernetes lane re-measured,
  11 of 11 clear (#1967).

- New: `choudoufu live-history ADDRESS` lists the versions of one resource
  instance's record, newest first, from the record store bucket's noncurrent
  versions: when each was written, its version id, and which is current or a
  delete marker, never what it held. `-json` gives the same as one document.
  It takes `s3:ListBucketVersions`, which the estate's own role does not
  carry. A `local` or `kubernetes` record store keeps no past versions and
  the command says so (#1954).

## choudoufu v0.24.0 (2026-10-09)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Board snapshot: [`live/history/v0.24.0.json`](live/history/v0.24.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.23.0.json live/history/v0.24.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/28 clear -> 27/28 clear (0)
- Newly cleared: none
- Regressed: none

- Docs: "Two runs at once" says what a plain `apply` does when two runs
  change the same attribute the cloud echoes back (the last write to the
  cloud API wins) and that `apply <planfile>` refuses when one of its own
  changes went stale, with a new proof under claim 2,
  `two-saved-plans-one-attribute`, and its `BREAK` control (#1504).

- Fixed: a record was written only after the whole apply, so an apply killed
  after a create lost the record of a record-carried resource (the next plan
  created a second one and the first stayed live and unmanaged) or of a
  record-backed one (a `random_password` regenerated). A record-backed or
  record-carried instance's record is now written the moment its apply step
  returns, and a destroyed instance's record is removed the same way, with
  the same conditional write; the final pass expects the version that write
  produced and sends nothing for a record it already left as it would write
  it. A conflict on that write fails the apply at that instance and is
  reported once. internal/tofu gains one fork hook,
  `InstanceStateHook.PostInstanceStateUpdate`, for it (#1944).

## choudoufu v0.23.0 (2026-10-08)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Board snapshot: [`live/history/v0.23.0.json`](live/history/v0.23.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.22.0.json live/history/v0.23.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/28 clear -> 27/28 clear (0)
- Newly cleared: none
- Regressed: none

- Fixed: an apply rewrote the record of every resource in the estate under
  `If-Match`, including the ones its plan did not change, so two applies on
  one estate that changed different resources collided and one failed with
  "Record store write conflict". An apply now writes only the records whose
  content changed; a record it would write back as it read it is not sent,
  and its version is left alone. A changed record still writes conditionally
  and a destroyed one still deletes conditionally (#1938).

## choudoufu v0.22.0 (2026-10-06)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Board snapshot: [`live/history/v0.22.0.json`](live/history/v0.22.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.21.0.json live/history/v0.22.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/28 clear (0)
- Newly cleared: none
- Regressed: none

- Fixed: `live-check -json` on a root that exits 1 with `"blocked": true` now
  says why. A new top-level `refusals` array carries every refusal behind the
  verdict (`rule`, `reason`, `count`, and `types` or `sites`), including the
  ones no roster instance carries: a lone `terraform_data` resource resolves
  an identity and is refused by the logical-resource lint rule, so its
  instance had no `refused`/`rule`/`reason` and the JSON gave a CI consumer
  nothing to print. Existing fields are unchanged.
- Fixed: under `strict { secrets = "refuse" }` a resource whose schema holds
  any sensitive attribute had none of its arguments recorded, so an ordinary
  config-only one beside the secret was proposed on every plan
  (`kubernetes_secret_v1`'s `wait_for_service_account_token`). Refuse now
  drops each sensitive argument and records the rest (#1873).
- Emulator repinned from `ghcr.io/lex00/floci@sha256:6c3d5c2d...` to
  `ghcr.io/lex00/floci@sha256:ff46eb8d...` (lex00/floci#218): concurrent
  same-name IAM creates (`CreateRole`, `CreateUser`, `CreateGroup`,
  `CreatePolicy`, `CreateInstanceProfile`, `CreateServiceLinkedRole`) now
  leave one winner and answer the rest 409 `EntityAlreadyExists`, as AWS
  does, where the old pin answered every racer 200. This was the claims-smoke
  nightly's red (#1821).
- New: `record_store "kubernetes"` takes a `control_plane "eks" | "gke" |
  "aks"` block naming the managed control plane its cluster runs on, and
  `encryption_at_rest` is then read from that provider's API (EKS
  `DescribeCluster` `encryptionConfig` and its 1.28+ envelope default, GKE
  `databaseEncryption.currentState`, AKS `securityProfile.azureKeyVaultKms`)
  instead of reporting NOT CHECKED on every managed cluster. An EKS
  connection through `aws eks get-token --cluster-name` is recognised with no
  block. The answer is believed only when the provider's endpoint for the
  cluster is the host the store reaches. `live/managed-k8s/harness.sh` runs
  the store against a real managed cluster; it is a paid run and the
  maintainer's (#1524).
- New: `choudoufu live-plan-set ROOT...` plans a set of estate roots in one
  invocation, `-parallel-estates` at a time, with one provider cache shared
  across them so a provider release is installed once rather than once per
  root. Each root gets its own plan file under `-out-dir`, named by its path;
  a root that fails is reported and never stops the others; `-json` prints
  one document holding every root's stock machine-readable plan. Exit 0 when
  no root has changes, 2 when any has, 4 when any root failed (#1752).
- `choudoufu live-summary FILE` groups many plans by identical change
  (#1753, part of #1749): the set plan's `-json` document, one group per
  set of roots that change the same way, or one plan's JSON, one group per
  set of instances of one `for_each`/`count` expansion. Every destroy and
  replace is listed by address and a failed root is a line of its own.
  `-markdown` fits a GitLab merge-request note (1,000,000 characters),
  cutting whole groups and naming what it cut. `-help` says what
  "identical" means.
- `choudoufu live-affected RANGE` names the estate roots a git range
  touches and why (#1751, part of #1749; takes over #1106 section 4). It
  reads each root's module graph at both ends of the range from git, with
  no init: a file in a root names it (`changed`), a file in a module a root
  calls by a local path, directly or nested, names that root (`uses
  <module>`), a pinned `oci://`, registry or git call that moves names its
  root (`pin shared 1.0.0 -> 1.1.0`) while a change under the pinned
  module's own directory names none, and a root reading a named root's
  estate is named transitively (`reads <estate>`). A lock-file or provider
  version bump, module code under a floating source, a loose file a plan
  could read, or a root that does not load answers `indeterminate` with the
  reason and exits 2. Documentation and `-ignore` paths name nothing.
  `-json` prints a documented, golden-pinned document; `-root` restricts the
  roots.
- `choudoufu live-waves [ROOT...]` splits a set of estate roots into
  ordered waves (#1754, part of #1749): `-canary` roots form wave 1, and
  every other root lands after each root whose estate it reads through a
  marker-filtered data source or `terraform_estate_outputs`. A cycle, a
  canary reading a non-canary, and a read whose estate is not a literal are
  refused by name. `-plan-set` gives the set and each wave a set digest
  over the roots' planned changes, `-wave=n` prints one wave's roots one per
  line, and `-json` prints everything. It applies nothing.
- `choudoufu live-wave-apply` applies one wave of an approved set (#1754):
  given the set plan document, the approved `-digest` and `-wave`, it plans
  the wave's roots again and exits 3 naming any root whose plan moved,
  applying nothing. A failed root skips the roots that read it while the
  rest apply, every outcome goes to `-resume`, and a re-run with that file
  applies only what has not landed. `live-plan-set` now carries a `digest`
  for the set and for each root, and prints the set digest.

## choudoufu v0.21.0 (2026-10-02)

Built on OpenTofu 1.13.0 (upstream tag v1.13.0 `2b6193043d`). Earlier releases were built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`); the upgrade is #1778, and upstream's own 1.13.0 notes follow below under "OpenTofu". Board snapshot: [`live/history/v0.21.0.json`](live/history/v0.21.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.20.0.json live/history/v0.21.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none

What the evidence behind the board is. Every one of the 31 rows was measured
on the v1.13.0 engine against the new stock oracle (tofu 1.13.0, terraform
1.16.1), so none reads engine-stale or oracle-stale. 29 come from one
whole-set run, [37052508781](https://github.com/INTENTIUS/choudoufu/actions/runs/37052508781)
(`set=all`, main `f707182267`). That run found two regressions, both fixed
before this release and each re-measured on its merged tree:
`corpus-hongbomiao-labelbox` at `88c9810780` (#1795) and `corpus-quickpizza`
at `0b620164db` (#1796). Between those trees and the release tree, only
release bookkeeping and those two fixes changed.

- The stock oracle moves from tofu 1.12.6 to tofu 1.13.0, the engine's own
  base (#1789). Every gauntlet row records the engine's upstream version it
  was measured on, and a row measured on a different base reads stale (#1786).
- Fixed: in a root with two configurations of one provider, a removed
  module's inline child (an IAM role's inline policy) was proposed for
  destroy at a label minted from the live object, beside the record's own
  address, a regression from #1777 (#1795).
- Fixed: hashicorp/kubernetes 3.3.0 moved `kubernetes_namespace_v1` to the
  plugin framework. Its metadata block no longer declares `max_items = 1`, so
  the type read as unadmitted and live-import skipped stamping it. A
  framework resource removed out of band also reported its absence as a
  "Missing Resource Identity After Read" error. Both are fixed generically:
  object metadata is recognised by its name/uid shape, and that identity
  error on a read with no prior identity is absence (#1796).
- The corpus scoreboard is regenerated on the 1.13.0 tree (#1793). The engine
  moved no refusal; the totals changed only because six weeks of corpus drift
  had gone unmeasured.
- Docs and release text that contradicted main are corrected, including the
  four signals `ControllerMade` uses and the v0.20.0 evidence note (#1744).

- The base moves from upstream main at 1.13.0-dev to the OpenTofu v1.13.0
  release. `choudoufu version` prints `based on OpenTofu v1.13.0`, `version
  -json` reports `"terraform_version": "1.13.0"`, and so does a live-plan
  document's `upstream_version` (#1778).
- Security fixes that come with v1.13.0's dependencies. govulncheck on
  v0.20.0's tree reported 13 advisories in code choudoufu calls; on this
  tree it reports none. Cleared: `golang.org/x/crypto` v0.54.0 to v0.56.0 for GO-2026-6355
  (CVE-2026-56855) and GO-2026-6354 (CVE-2026-78662), two SSH channel
  deadlocks; `google.golang.org/grpc` v1.83.0 to v1.83.2 for GO-2026-6348
  (CVE-2026-84304) and GO-2026-6443 (v1.83.2 is one patch ahead of stock
  v1.13.0, which carries v1.83.1); Go 1.26.5 to 1.27.1 for seven standard-library
  advisories; the AWS SDK EventStream decoder panic (GO-2026-5764); and the
  OpenTelemetry log exporter's TLS bypass (GO-2026-6508). Advisories in
  imported packages that choudoufu does not call also clear, among them
  GO-2026-6303 (CVE-2026-56854, x/crypto/ssh) and GO-2026-6441
  (CVE-2026-84303, gRPC xDS).
- A plan file saved by an earlier choudoufu is refused by this one. The
  plan reader refuses any plan whose recorded version differs from the
  binary's, and that version moves from `1.13.0-dev` to `1.13.0`. Re-run
  `plan` after upgrading; this holds for any upgrade, including stock's.
- The CLI runs on v1.13.0's new command tree (urfave/cli v3), stock's
  default. The seven live-* commands are registered in it, and
  `-verbose`, `-adoption-only`, `-filter` and `-estate`, plus the
  live-markers guards on `force-unlock` and `state list|pull|push|rm|show|
  replace-provider`, move with it. What changes for a user: live-* flags
  may now follow positional arguments; a bad flag is reported in
  urfave's words (`flag provided but not defined: -x`) followed by the
  usage text; `live-mv` with the wrong number of addresses exits 1 with a
  pointer to `-help` rather than printing the usage text; and live-*
  `-help` prints the command's own help text without the generated options
  list. `TOFU_EXPERIMENTAL_CLI_ENABLED=false` still selects the legacy CLI
  for the 1.13.x line, as in stock.
- A symbol-library function (`symbols(...)`, experimental in v1.13.0) used
  where configuration must evaluate statically is refused by name, "Symbol
  library function in static context", rather than admitted (#1778
  ruling 8).
- Everything else upstream changed between the two bases is stock and
  listed in upstream's 1.13.0 notes below. Two behaviour changes a
  configuration can see: `base64gzip` returns different bytes for the same
  input (Go 1.27's DEFLATE), so an argument fed by it plans an update; and
  the length of a module instance with no resources or outputs is back to
  its pre-#3469 value (opentofu#4019).

- The Helm release check behind a controller-held object reads both of
  Helm's storage drivers, Secrets and ConfigMaps (`HELM_DRIVER=configmap`),
  so a ConfigMap-driver release's objects are no longer proposed for
  destroy; treats a release uninstalled with `--keep-history` as gone; and
  answers each namespace separately for a release with no namespace
  annotation. A role that cannot list either store gets a denied gap
  naming it, never an orphan (#1738).
- A Helm release holds an object only if the release's manifest lists it,
  matched on kind, namespace and name over the latest and last deployed
  revisions. An object annotated with a live release but missing from its
  manifest (a `helm.sh/resource-policy: keep` drop, a copied annotation)
  is reported as `Annotated with a live Helm release, not in its
  manifest` and never proposed for destroy. Release records are listed
  metadata-only and fetched once per release per run; the sweep's
  credential needs `get` on Secrets and ConfigMaps in release namespaces
  to read manifests (without it, objects stay held) (#1738).

## choudoufu v0.20.0 (2026-09-27)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.20.0.json`](live/history/v0.20.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.19.0.json live/history/v0.20.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none
- Readiness: a `kubernetes` table added (hashicorp/kubernetes 3.2.1): four admitted types, all marker-carried and in contract (#1600)

This release is epic #1579: AWS and Kubernetes on one approach in code, tests
and docs, before any third substrate. Its final report is on #1579.

What the evidence behind the board is. The four kubernetes-lane estates were
re-measured on main the day of the release, each 14/14 on kind, including
`day2_replace`, which runs on kind for the first time in this release
(#1641): `reference-k8s` and `reference-k8s-stateful` at `12059459de`
(#1725), `reference-k8s-cert-manager` and `corpus-quickpizza` at
`aa39998530` (#1724). Neither is the release tree `9e19aeff31`; from
`aa39998530` to it only the gauntlet harness (`tools/gauntlet`), example
version pins and release bookkeeping changed. (Corrected in v0.21.0, #1744:
this paragraph first said all four ran on the release tree.) The AWS rows were not re-measured. They carry v0.19.0's
evidence, which was measured against the same pinned floci image, so nothing
they were measured on has moved. They predate the per-row provider versions
this release records (#1253), so `gauntlet next` lists them as re-measure work.

UPGRADE NOTES:

Kubernetes:

- Every Kubernetes object now carries its block address in the annotation
  `choudoufu.intentius.io/tofu-address`, as the AWS `tofu-address` tag does
  (#1605, #1639, #1640, #1641). The first plan by this release over an estate
  an older release applied adds the annotation to every object, as in-place
  updates (`0 to add, N to change`). Apply it once; later plans read
  `No changes`. An older release planning an estate this one applied proposes
  removing the annotation.
- A rename under `create_before_destroy` now creates the new object before
  destroying the old one, as stock does (#1541). A rename through a `moved`
  block plans one in-place annotation rewrite, like the tag rewrite on AWS.
- An object a declared block names that exists on the cluster without the
  `tofu-estate` label is refused under the default `declared_untagged`
  instead of planning a create the API server would reject (#1546).
  `declared_untagged = "adopt"` adopts it.
- `lifecycle { ignore_changes }` that covers the estate label (`all`,
  `metadata`, `metadata[0].labels`, the label key, or the manifest's labels)
  is refused, as the same construct over AWS marker tags already was (#1645).
  A state-backed plan that would strip the label is refused by the
  un-migration guard (#1649).
- An object carrying Helm's release annotation, while its release exists, is
  controller-held: never swept, never adopted, listed with its release
  (#1607, #1625).
- `undeclared_tagged = "untag"` now releases a Kubernetes object's label and
  address annotation, including a `kubernetes_manifest` object (#1644, #1656).

AWS:

- A resource ACK or Crossplane made from a Kubernetes object is
  controller-held: never proposed for destroy or adoption, and listed as held
  (#1604, #1606). A declared create beside one warns (#1628).
- `live-plan -json` and `live-ls -json` report controller-held rows under one
  key, `held_by`, on both substrates (#1629). The AWS-only
  `controller_held`/`made_by` keys are gone.

Everywhere:

- `-filter unowned|adoptable|foreign` narrows the plan's report, never the
  plan (#1197).
- A provider no substrate claims no longer runs the AWS sweep legs; it gets a
  named gap or no leg (#1707). In a mixed root this removes roughly a thousand
  false AWS coverage gaps per unclaimed provider.
- In a multi-provider root, a record-orphan removal is proposed by the pass
  whose provider serves its type (#1715).
- `untag` releases each target through the provider configuration that found
  it (#1657).
- `data "terraform_estate_outputs"` reads another estate's recorded outputs,
  refusing by name when the grant is missing; a producer's destroy deletes
  its recorded outputs (#1371).
- #950's unmarked-apply refusal now steps aside when the run's record store
  is writable (#1637).
- Claims 21, 22 and 23 are retired into the Kubernetes proofs of claims 7, 1
  and 13 (#1112). Claims 43, 44 and 45 are new. Every proven claim runs in a
  CI workflow, enforced by a guard (#1590, #1591).


## choudoufu v0.19.0 (2026-09-23)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.19.0.json`](live/history/v0.19.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.18.0.json live/history/v0.19.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none
- Emulator repinned from `ghcr.io/lex00/floci@sha256:74ffd40e...` to `ghcr.io/lex00/floci@sha256:6c3d5c2d...`

The numbers did not move and the evidence behind them did. v0.18.0's own notes
said its board had not been re-measured as a whole, and that turned out to
matter: measured against this release's pin, four estates failed a count they
had been recorded as passing, and a fifth had carried a `test_plan` pass from
before a change that invalidated it. None was a product regression. Four were
counting tagged objects through the Resource Groups Tagging API alone, which
does not index IAM in the region these estates use, so the count asked a
question the API cannot answer (#1549); the fifth needed two real fixes and
then cleared (#1527, #1543).

So every row in this snapshot was measured against the pinned image above, and
that is the first time a release can say so. It is affordable now because the
board is measured one estate per job: about 50 minutes of wall clock against
the four and a half hours a serial run took, after two consecutive runs
measured every estate and published nothing when the job hit its own time
limit (#1550).

What that leaves open is the rule rather than the fact. Nothing makes carried
evidence fail, so a future board can read clear from rows measured against an
image that has since moved, exactly as this one did before it was re-measured.
That is filed as #1558.

UPGRADE NOTES:

Kubernetes:

- Re-apply the boundary policy, as a cluster admin, on every cluster that
  installed it from v0.18.0 or earlier:

  ```
  kubectl apply -f live/kubernetes/estate-boundary.yaml
  ```

  `record_store "kubernetes"` is new in this release, and its
  `estate_boundary` assertion compares the installed policy with the one the
  release ships (#1452). An estate that keeps its records in the cluster is
  refused on any run that writes a record until the policy is re-applied.
  The refusal carries the line above and names the match condition that
  differs, and `choudoufu live-cluster` reports the same. An identity that
  may not read a ValidatingAdmissionPolicy sees `estate_boundary` "could not
  be checked" and is not refused, so run `live-cluster` as a cluster admin
  to find out. Two changes to the policy make this necessary:
  - An object with an ownerReference is no longer exempt (#1449, PR #1451).
    Only an UPDATE of an already-owned object that leaves its `tofu-estate`
    label alone is skipped. Every create and every delete is judged.
  - The control plane is exempt by name (#1448, PR #1472): nodes, the API
    server, the scheduler and the kube-controller-manager's own controllers.
    Living in `kube-system` exempts nothing.

- Any other ServiceAccount in `kube-system`, and any other `system:kube-*`
  username, that writes objects labelled `tofu-estate` now needs `use` on
  that estate (#1448, PR #1472). That covers an add-on, a CNI, a load
  balancer controller, a third-party operator and `system:kube-proxy`. The
  denial names the username. The fix is one binding, here for estate `app`
  and a ServiceAccount called `NAME`:

  ```
  sed -e 's/ESTATE/app/g' \
      -e 's/PRINCIPAL_NAMESPACE/kube-system/g' \
      -e 's/PRINCIPAL/NAME/g' \
      live/kubernetes/estate-grant.yaml | kubectl apply -f -
  ```

  The named list was measured on kind (kubeadm, Kubernetes 1.36.1). A
  managed control plane may run its controllers under other identities,
  and the denial will name them.

- A third-party operator that creates objects carrying a `tofu-estate`
  label (cert-manager, an ingress controller) needs `use` on that estate,
  the same binding with its own namespace and ServiceAccount (#1449, PR
  #1451). One that only updates labelled objects it already owns, and
  leaves the label alone, needs nothing.

The rest of this section is about `record_store "kubernetes"`, which no
tagged release has carried. Nobody upgrading from v0.18.0 meets these as a
change. They are what moved on main after the store first landed (#1392,
#1393), for anyone who ran a build from main.

- `insecure = true` on the block is the `tls_verification` finding (#1448,
  PR #1465). It is refused unless `allow_insecure = ["tls_verification"]`
  names it, and a waived one warns on every run. To fix it, remove
  `insecure = true` and set `cluster_ca_certificate`.
- `read_isolation` is no longer a pass when namespaces cannot be listed
  (#1448, PR #1452). An identity scoped to its own records namespace sees
  three "could not be checked" warnings on a run that writes records, where
  it saw two: `read_isolation`, `encryption_at_rest` and `estate_boundary`.
  `choudoufu live-cluster -namespace=<ns>`, run by an identity that may
  list namespaces and Secrets, answers it.
- `encryption_at_rest` is NOT CHECKED when the API server carries
  `--encryption-provider-config`, where it passed (PR #1452). The file the
  flag names cannot be read through the API. The finding carries the
  `sudo cat <path>` line that reads it. A visible API server with no flag
  is still a failure.
- Two estates configured with the same `namespace` are refused by
  `read_isolation`, naming the other estate (PR #1452). Give each estate
  its own namespace, or waive it with `allow_insecure = ["read_isolation"]`.
- `live-mv` and `live-import -approve` assert the record store's contract
  before they write, as an apply does, for a bucket and for a cluster
  (#1448, PR #1456). `live-mv -dry-run` and `live-import` without `-approve`
  write nothing and are not checked.
- `live-cluster -namespace` uses the block's connection (`host`,
  `config_context`, `exec`) and overrides the namespace only, where it fell
  through to the ambient kubeconfig (PR #1456). The report and `-json` now
  say which cluster answered.
- `live-cluster` exits 0 on a warning, as it did. Its help said otherwise
  and is corrected (PR #1456).
- A record Secret that lost its `app.kubernetes.io/managed-by` or
  `tofu-estate` label is refused by name, where the listing left it out
  and the next plan proposed creating the resource again (#1448, PR #1450).
  The refusal carries the `kubectl label` line that puts the labels back.
- A records namespace that does not exist, or is being deleted, is refused
  by name where it read as an empty estate (PR #1450). The refusal carries
  the `kubectl create namespace` line. An identity that may not `get` the
  namespace cannot ask, and the store's sentinel covers that run.

FORK WORK:

- **Correctness a user hits, five defects and their proofs.** Every one was
  red before it was fixed, and each proof runs against the pinned emulator or
  a fake, never a real account.
  - *A type that cannot be tagged at creation is created, then marked, in the
    same apply* (#1084, PR #1489). `AWS::Route53::HostedZone` and nine others
    take no tags in their create call, so the marker used to arrive only
    through a call the provider made on its own, which this fork could not
    report on. The node writer now withholds the markers from the create and
    the live path writes them immediately after, through the Resource Groups
    Tagging API, before the apply reports the instance complete. A failed
    write is an apply error naming the unmarked object by ARN with the one
    `aws resourcegroupstaggingapi tag-resources` line that marks it. Keyed on
    the registry's own `tag_on_create`, which nothing read until now. The same
    rule reaches a replace's create half (#1512, PR #1518), which until then
    failed outright with "Provider produced inconsistent final plan" after the
    old object had already been destroyed.
  - *A `-target` run is no longer refused over a block it excludes* (#1470,
    PR #1494; #1514, PR #1516). An excluded block's non-static `for_each` was
    raised before the walk and survived the rollback, and the estate sweep
    took its needs-discovery set from the whole configuration, so a targeted
    run could be refused as "Unlistable marker-discovered type" for a block it
    was not acting on. Behind those, the plan's second pass and the
    provider-configuration fixpoint stop doing provider work for excluded
    blocks (#1258, PRs #1494 and #1536): on the counting fixture a targeted
    run goes from nine plans, an import, a read and a data read to one plan
    and nothing else.
  - *A least-privilege role gets one warning, not hundreds* (#1052, PR #1498;
    #1513, PR #1523). Every Cloud Control listing refused with
    `AccessDeniedException` collapses into a single "Incomplete sweep"
    warning carrying the count, the first five type names and the IAM action
    pattern to grant, across every provider configuration in the run. A
    listing that failed for any other reason keeps its own line, and every
    denied type and the action it named is in the log under `TF_LOG=WARN`.
  - *A provider's apply-time private state survives the live path* (#1239).
    A live plan's prior comes from import and read, so a private the
    provider wrote at apply time came back empty. In hashicorp/aws that is
    one resource: `aws_transfer_host_key` keeps a hash of `host_key_body_wo`
    there and was replaced on every apply. The part of a private an import
    cannot rebuild is now recorded beside the instance's residue after an
    apply and at migration, then restored on the next plan. This happens
    only under the default `strict { secrets = "store" }`.
  - *A framework resource's `timeouts` block survives the live path* (#1240,
    PR #1492). terraform-plugin-framework keeps the block in the resource's
    own state rather than in the private blob, so the projected prior carried
    a null and a destroy used the provider's hard-coded default. It is now
    re-derived from configuration, as #1185 did for SDKv2's carrier, and a
    prior seeded that way replans as no change.
  - *A `kubernetes_manifest` that reads another resource binds to its own
    object* (#1262, PRs #1461 and #1486). Its configured seed is evaluated
    with the tolerant evaluator, so a refused reference is an unknown rather
    than a dropped argument, and the estate label can be read back. The
    reference estate's crash pair takes its edge from that data reference
    again, and the lane run reads `day2_crash verdict=pass` with it.

- **The guards that could not fail.** Three checks asserted things they could
  never observe.
  - *The lookalike guard fires on a plain plan again* (#1480, PR #1533). A
    declared type is listed with the estate filter on, so a resource whose
    markers were stripped never crossed the wire and the guard documented in
    `live/MARKERS.md` as the last line of defense could only be reached
    through an environment variable. A plan with a pending create of a
    server-assigned type now makes one widened listing for that type; a
    steady-state plan makes none, counted rather than argued.
  - *`selftest-kill` lists the account itself* (#1279, PR #1532). The
    harness removed the emulator container as teardown's last step, so the
    driver's "independent verification" never ran and reported an empty
    estate over a leak. The container now outlives teardown for that driver
    only, on the emulator only, and a missing verification is a failure
    rather than a note.
  - *A killed apply hides nothing it marked* (#1519, PR #1534, claim 42). The
    first scenario to kill a real apply, pinned on a resource count read from
    the account rather than a timer. It also measured the window a
    `tag_on_create: false` object spends unmarked as the provider's whole
    create step, not the single round trip the code comments claimed (#1535).

- **corpus-eks-basic clears, and two defects it was hiding** (#1527, PR #1544;
  #1543, PR #1545). The Kubernetes estate sweep never authenticated against a
  cluster whose token comes from `data.aws_eks_cluster_auth`, because the
  token is sensitive and the sweep refused to read marked values; it dialled
  the cluster anonymously and every `kubernetes_*` type read `LIST_FAILED`.
  Separately, `live-import` had no provider-configuration data-read phase, so
  a provider configured from data sources could be planned but not migrated,
  `kube-system/aws-auth` never received its `tofu-estate` label, and the next
  plan proposed creating an object that already existed. Both are fixed, the
  estate's `test_plan` assertion now names what the plan proposed instead of
  guessing at a cause, and the estate passes every active stage.

- **The gate answers for the tree, not the machine** (#1509, #1510, #1511,
  PR #1522). The identity golden's render downloaded the AWS provider afresh
  on every run and hit the registry even with the package cached, so a gate
  could go red on a network blip or on a plugin start that lost a race under
  load; it now renders offline from the shared cache with byte-identical
  output. Four `kubesweep` tests waited out a client-go default timeout under
  load, and a `tools/gauntlet` test read `FLOCI_PORT` out of whoever ran it.

## choudoufu v0.18.0 (2026-09-19)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.18.0.json`](live/history/v0.18.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.17.0.json live/history/v0.18.0.json`):

- Core estates: 20/26 clear -> 26/26 clear (+6)
- All estates: 21/27 clear -> 27/27 clear (+6)
- Newly cleared: corpus-alb-complete, corpus-ec2-instance-complete, corpus-iam-policy, corpus-iam-read-only-policy, corpus-rds-complete-postgres, corpus-sqs-basic
- Regressed: none
- Emulator repinned from `ghcr.io/lex00/floci@sha256:d9207de1...` to `ghcr.io/lex00/floci@sha256:74ffd40e...`

The notes tool prints sets and not lanes. This snapshot is the first with
lanes, and one of them is new ground: `kubernetes`, four estates on a kind
cluster with a bar of its own (#1067).

How fresh that board is, stated plainly. It was not re-measured as a whole for
this release. Its rows were measured between 2026-09-10 and 2026-09-18, and
`gauntlet check` reports that the crossing script or the shared protocol
library has changed since the measurement for all but one of them. The one row
measured for this release is `terralith-scale`: its row from 2026-09-15
read `day2_remove=fail`, the issues naming that failure (#881, #1125) had
since been closed, and every fix for it landed after that measurement, so it
was run again at `a3864ec9a2` and clears. That commit is three before the tag,
and the two between them change no code. The six newly cleared estates are
the ones v0.17.0's notes attributed to registry mirror lag and one emulator
gap.

One thing this release is needed for, found the day it was cut:
`examples/ci-pipelines` pins a released binary, and the pinned v0.17.0 sends no
object tags, so the bucket policy this release publishes denies its first
write (`AccessDenied` on `s3:PutObject` for the store's sentinel, run
35453724296). The example cannot pass on real AWS until its pin moves to this
release, which is the first pull request after the tag.

FORK WORK:

- **The record store is a bucket** (#1332, fifteen issues, PRs #1350 to
  #1369). `record_store "s3"` is now how a shared estate is run, and this
  release makes it something that can be set up, checked, scoped and
  recovered from. One bucket serves any number of estates. Nothing is
  locked: every write is one conditional request, and a run killed with
  `SIGKILL` in mid-apply leaves nothing for the next run to trip over
  (claim 4, rewritten around that property).
  - *An estate's name can no longer be a prefix of another's.* Every
    namespace ends in `/`, so `prod` and `prod-eu` share no keys, no listing
    and no bulk read (#1335, claim 28).
  - *The bucket has to be a safe place for the only copy of something.*
    choudoufu asserts versioning, a lifecycle rule that expires noncurrent
    versions, and public-access block, on an estate's first contact with a
    bucket and before every apply, and refuses by name (#1339, claim 29).
    `allow_insecure = ["..."]` waives a setting by name and says what that
    costs on every run (#1340, claim 30). Encryption at rest is deliberately
    not asserted: S3 encrypts everything by default, so the check could not
    fail.
  - *`choudoufu live-bucket`* reports those three settings for any bucket,
    and `examples/record-store-bucket` stands a correct one up with
    `just up`, checks it with `just verify`, and refuses `just down` while
    any version of a record remains (#1341).
  - *The bulk read is parallel and all-or-nothing.* Eight `GetObject` calls
    in flight by default, `TOFU_LIVE_RECORD_READ_PARALLELISM` to change it,
    and a read that fails partway fails the run and never reaches a plan as
    a smaller estate (#1336, claim 31).
  - *Every object carries the estate's marker tags*, written in the same
    request as the object (#1337, claim 36).
  - *Two writers racing on one record get exactly one winner and one named
    conflict* (#1338, claim 32).
  - *Conditional writes hold under every SSE flavour*, measured on real S3.
    That run found that S3 answers a conditional update of a key that is
    gone with `404`, not `412`. The store now reports both as the same
    version conflict (#1344, claim 33).
  - *The IAM policy for an estate's role has one source*,
    `examples/record-store-bucket/iam/render-policy.sh`, in the shape
    measured against real AWS: allow by prefix, require the estate's tag on
    a write, deny a read of an object tagged as another estate's. The
    obvious policy, an allow conditioned on `s3:ExistingObjectTag`, denies
    every first write into a new estate (#1342, #1343, claims 34 and 35).
  - *The recommended configuration is measured*: a customer managed key
    whose policy names who may use it, the shipped bucket project, the
    rendered policy, an estate's whole life as that role, and a record
    destroyed by mistake recovered from its noncurrent version (#1345, claim
    37). `render-key-statement.sh` prints the key policy statement. A KMS
    refusal, which S3 relays as `AccessDenied` on its own operation, is now
    reported as `The record store bucket's KMS key refused this run`, with
    the key, the action, the role and which policy AWS blamed.
  - *New pages*: the three settings, encryption at rest, IAM, secrets, and
    reading a value from another estate. The storage and setup pages are
    rewritten (#1347, #1348).

- **`record_store "ssm"` is retired** (#1346, part of the bucket backend,
  #1332). Parameter Store is no longer a record store. A configuration that
  still declares it is refused at load with `Retired record_store backend`,
  which says why and what to declare instead: `record_store "s3"` with a
  bucket, which `examples/record-store-bucket` stands up. The reasons are
  the 10,000-parameter cap per account and region (the customer's quota,
  shared with everything else in the account), per-parameter billing past
  it, and no general conditional write, where the record store's
  consistency rests on every write being conditional. The `tier` argument,
  the plan-time capacity refusals (`Record store too small for this estate`,
  `Record store is close to its ceiling`, both added earlier in this same
  release window by #1146) and the throttle advice that
  quoted Parameter Store's numbers existed only for that backend and go
  with it. Nothing is migrated and no migration command exists, because no
  estate was on this backend when it was retired. This is about where
  records are kept: SSM for secret values is a separate, planned feature
  (#1244) and is not available yet. `examples/ci-pipelines` and the
  live-cert harness, which both declared `ssm`, move to a bucket.

Also in this release, 114 pull requests, listed by their own merged titles
and grouped by area. Titles are as merged and the grouping is by keyword, so a
line may sit under a neighbouring heading.

Kubernetes:

- smoke: k8s-greenfield, a Kubernetes estate on a per-run kind cluster (#1057) (PR #1058)
- markers, projection: the Kubernetes marker is one tofu-estate label; k8s-greenfield becomes claim 21 (#1061) (PR #1062)
- identity: the object-metadata rule admits every Kubernetes type; generateName refused (#1064) (PR #1068)
- discovery: the Kubernetes estate sweep, one label-selected list per kind, with controller-made objects excluded (#1065) (PR #1070)
- live/kubernetes: the estate boundary as one admission policy, and claim 23 k8s-the-label-is-the-boundary (#1066) (PR #1071)
- gauntlet: the kubernetes lane on the kind substrate, with reference-k8s as its first estate and a bar of its own (#1067) (PR #1074)
- live-import: the label surface is a marker carrier, so a Kubernetes estate migrates from a stock state (#1073) (PR #1078)
- gauntlet: corpus-quickpizza, the kubernetes lane's first published estate, and the two product gaps it found (#1067) (PR #1089)
- ci: the Kubernetes smokes and the kubernetes gauntlet lane on kind in GitHub Actions (#1080) (PR #1090)
- identity: a kubernetes_manifest block binds by the natural key inside its manifest, and claim 24 k8s-custom-resource (#1079) (PR #1091)
- projection: the tofu-estate label is stamped into a kubernetes_manifest block's manifest.metadata.labels, and mirrored from the live object (#1079) (PR #1092)
- kubesweep: the sweep lists every kind the cluster serves, a custom kind's orphan filed under kubernetes_manifest, and claim 24 proves the removal (#1079) (PR #1093)
- k8s: an api_version change is not a move, measured; helm_release is refused, pinned (#1081 items 2 and 4) (PR #1094)
- live-ls: a Kubernetes estate is listed through DIR, the sweep's own listing and join, and claim 21 proves it on kind (#1081) (PR #1095)
- live-mv: the Kubernetes answer - a rename has nothing to write, -from-estate is the governed relabel (#1081) (PR #1096)
- discovery: refuse a manifest block whose kind the cluster does not serve, by name, at the plan's first cluster contact (#1079) (PR #1097)
- plan: the API server's own dry run of every planned kubernetes_manifest object, printed above the plan and refused by name (#1081, item 3) (PR #1101)
- site: the Kubernetes pages say what is on main, everywhere a reader lands first (PR #1103)
- site: the two honest Helm paths, both stock, and the ruling on release-annotated objects (PR #1117)
- #1111: join kubesweep kinds on group and kind, not kind alone (PR #1163)
- #1109: a stock state's kubernetes_manifest entries migrate with their label, written as one API merge patch (PR #1165)
- #1108: the projection reads a Kubernetes object's label before admitting it (PR #1167)
- #1174: reference-k8s-cert-manager, the kubernetes lane's CRD estate (lands red on two stages, with an issue naming each) (PR #1181)
- #1175: reference-k8s-stateful, the kubernetes lane's stateful estate - and the PVC the sweep cannot tell from a declared object (PR #1182)
- #1110: day2_crash reads on the kind substrate - an apply of several objects, killed between two creates (PR #1189)
- #1190: a kubernetes_manifest gets a residue record, so its field_manager block stops being a perpetual diff (PR #1205)
- #1177: a kubernetes_manifest label or annotation edit is an ordinary change (PR #1218)
- #1178: a counted (and for_each) kubernetes_manifest never binds - the configured seed had no repetition data (PR #1224)
- #1188: the Kubernetes record holds residue, not identity - measured, and the issue's premise is wrong (PR #1234)
- live: reference-k8s-cert-manager's first measured row - 12 pass, day2_replace n/a, day2_crash never written (#1237) (PR #1238)
- #1235 #1237: day2_crash measures the record with a type that has one, the k8s estates get the lost-store control, and cert-manager gets the stage at all (PR #1263)
- #1211: a label deleted from the configuration is removed, from a residue record (PR #1277)
- #1278: k8s-custom-resource raced the CRD's status - wait for the conditions to exist, then wait on the condition (PR #1284)
- #1285: an empty `kubectl wait --all` match is not a 300-second timeout (PR #1289)
- #1288: day2_crash reads what a kubernetes_manifest's record now holds (PR #1290)
- #1114: the kubesweep client authenticates through an exec credential plugin, and says which of four things failed (PR #1297)

Discovery, markers and IAM:

- discovery: enumerating a type is not the same as reading its marker (#881) (PR #1129)
- discovery: fix stale aws_iam_role routing assertions (#1050) (PR #1130)
- #1132: a type with no readable marker is not a type that is swept clean (PR #1153)
- #881: the emulator indexes no IAM tags, so #1134's cheap repair cannot be proven here (PR #1155)
- #1133: survey-gen stops claiming a tag-filtered-list route IAM doesn't serve (PR #1156)
- discovery: the native leg must say so when no leg can read a marker, and foreign must not call such an object a stray (#1136) (PR #1159)
- #1160: stage 4's test-apply oracle counts IAM directly instead of assuming GetResources sees it (PR #1199)
- #1192: a marker the server discarded is no longer reported as written (PR #1201)
- #1176: -target reaches the estate sweep and the projection (PR #1202)
- #1206: the empty tofu-address was a paged AWS CLI listing, and a guard so an empty marker is never ownership (PR #1213)
- #1125: the native sweep leg reads IAM markers through IAM's own tag API (PR #1217)
- #1166: declared_untagged does not reach an object marked for another estate (PR #1227)
- #1143: index_wait polls a target the tag index can hold, and a timed-out wait stops reading as a converged one (PR #1266)
- #1212: a name_prefix policy is recoverable from its own tag - pin it (PR #1272)
- [gauntlet:corpus-iam-policy/greenfield] count IAM through IAM's own tag APIs: one loud failure fixed and two checks that could not fail (PR #1276)
- #1274: live-mv reads an IAM marker through the service's own tag API (PR #1282)
- #1152/#1144: retire the expired emulator exceptions, and key the tag index's coverage by type and region (PR #1319)
- #1318: a served tag index that held nothing is not an untaggable type (PR #1320)
- #1322: the sweep stops reading CloudFormation's update-tags claim as "can this object carry a marker" (PR #1326)
- #1327: registry-gen records CloudFormation's silence about tagging separately from its denial (PR #1329)
- #1328 #1321: the sweep's gates and its fallbacks, made to agree with what the body does (PR #1331)

Records and the record store:

- #1124: claim 1's step 6 reads the admission table, and its last green run is recorded (PR #1210)
- #1142, #1149, #1187: a tool that cannot measure says so, and a scale record is published where it is written (PR #1221)
- #1172: record the ruling on the internal live-mode identifiers in live.go and drop the hedge (PR #1243)
- #1145: the s3 record store is checked, named and torn down (PR #1250)
- #1233: an estate with no scale ladder records its refusal on a shelf beside the ladder (PR #1273)
- #1283: chunk a long record key across segments instead of one filename (PR #1286)
- #1291: the 41-site record-count audit, and a store root is refused rather than documented against (PR #1293)
- #1287: a failed record write refuses later reads instead of reading as absent (PR #1302)
- #1301: RunCache.List stops naming keys that hold no record (PR #1305)
- #1146: state SSM's record ceiling, refuse before the first write, and make the tier selectable (PR #1309)

Scale, live-cert and the gauntlet:

- site: funnel redesign with per-provider slots; claims, gauntlet, readiness and fork-surface decoupled from layout (#1055) (PR #1056)
- examples/ci-pipelines: pin choudoufu v0.17.0 (PR #1036)
- examples/cross-estate-dependency: two estates, one reading the other's live VPC (#1059) (PR #1072)
- scale: terralith-scale measured at 10,069 resources, and two carry-forward defects it exposed (#1051, #1069) (PR #1075)
- live-cert: the three gates collapse to none - spend is bounded at the account, and every gate here constrained only the maintainer (#1102) (PR #1123)
- live-cert: the two ceilings that could not carry a real run (#1102) (PR #1126)
- corpus-alb-complete: re-tense the day2_rename RegisterTargets attribution, comment-only follow-up to #1005 (PR #1135)
- gauntlet: pin hashicorp/aws in every crossing script, not just #1034's five (#1041) (PR #1138)
- corpus-ec2-instance-complete: a failed foreign-object count must show the list (#1137) (PR #1157)
- #1131: a per-service tag-read leg, and #881's day2_remove passes (PR #1161)
- #1173: cold_deploy grows a declared pre-apply, and the stock oracle performs the identical one (PR #1180)
- #1183: refuse an unpopulated .corpus instead of writing a collapsed artifact (PR #1198)
- live: a retry block, so a transient 400 stops ending runs the estate was fine for (PR #1200)
- #1207: a crossing script that calls the aws pin must not also carry a copy of it (PR #1215)
- #1139: crossing-script pin guard now checks coverage, not just presence (PR #1229)
- #1150/#1151: one live-cert per estate at a time, and a refusal that lands beside the rung below it (PR #1231)
- #1204: the greenfield fail verdict stops naming #1097's refusal when it saw 0 of it (PR #1246)
- #1264: say when a gauntlet row predates its own estate script (PR #1270)
- #1267: wire the five unrun live-cert selftests, and two that were green for the wrong reason (PR #1281)
- #1292: script staleness watches the shared protocol library, not only the estate's own directory (PR #1296)
- #1141: the greenfield half was the emulator repin, not a flake; the day2_count half's evidence was thrown away, so failing runs now keep it (PR #1298)
- #1333: live/e2e/estates/ gets the .gitignore its singular sibling has had all along (PR #1334)

Plan, apply and targeting:

- #1110: claim 26, admission runs after the plan and the server gets the last word (PR #1193)
- live-plan: the unclaimed reach the -json document (PR #1209)
- #1185: re-derive a destroy's timeout meta from the timeouts block (PR #1236)
- #1232: apply the refusal TestLiveCertRefusalDoesNotDisplaceARealRun was only describing (PR #1245)
- #1203: audit every live-path pass for the missing target set (PR #1255)
- #1256: the target set reaches internal/live/lint (PR #1265)
- #1257: the reconciliation threshold counts what this run will destroy (PR #1269)

Site, docs and wording:

- #1171, #1172: stop saying a live block removes or has no state file (PR #1225)
- #1172 item 1: the fork's old name for live mode leaves the strings a user reads (PR #1241)
- #1242: one ownership sentence, shared, and true for a resource with no tags (PR #1251)
- #1325: a recovery runbook, and two corrections it turned up (PR #1330)

Tooling and CI:

- gitignore: the gate's launch log is scratch, never tracked (PR #1099)
- live/e2e: sum tagged-object pages instead of counting per page (#1042) (PR #1127)
- #1069: per-stage provenance, so a carried verdict stops reading as a pass (PR #1128)
- #1040: honor a caller-supplied FLOCI_PORT instead of forcing 20000 (PR #1140)
- #1110: claim 25, a delete the platform accepted but has not finished is not a finished delete (PR #1186)
- #1158: print full evidence on failure instead of a discarding grep (PR #1219)
- #1179: judge a controller-made object by who wrote its content, not by owner references (PR #1223)
- #1228: fail when live/LIMITATIONS.md's counts disagree with the rows they count (PR #1247)
- #1216: reference-ec2-vpc reads the aws pin instead of hand-spelling 6.58.0 nineteen times, and is re-measured at 6.63.0 (PR #1254)
- #1214: widen the per-page --query guard from one idiom to the class, derived from botocore (PR #1261)
- #1294: the four NUL bytes were an incidental paste, and no swept shell script may be binary to grep again (PR #1304)
- #1308: a merge driver for the rendered files, and a board that has to describe its own rows (PR #1311)
- #1307/#1299: wait on the gate's identity, and keep the floci container that died so something can read it (PR #1313)
- #1300: one plugin-cache convention, and the lock only real terraform needs (PR #1315)
- #1280: floci-tier.yml installs the terraform (and tofu) it never had, plus the guard that would have caught seventeen blind nights (PR #1317)

## choudoufu v0.17.0 (2026-09-09)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.17.0.json`](live/history/v0.17.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.16.0.json live/history/v0.17.0.json`):

- Core estates: 26/26 clear -> 20/26 clear (-6)
- All estates: 27/27 clear -> 21/27 clear (-6)
- Newly cleared: none
- Regressed: corpus-alb-complete, corpus-ec2-instance-complete, corpus-iam-policy, corpus-iam-read-only-policy, corpus-rds-complete-postgres, corpus-sqs-basic

Stated plainly, because the maintainer chose to release on this measurement
rather than hold for it: the bars dropped for two reasons, both external to
this tree. Five of the six regressions - corpus-ec2-instance-complete,
corpus-iam-policy, corpus-iam-read-only-policy, corpus-sqs-basic,
corpus-rds-complete-postgres - fail migrate on registry mirror lag:
hashicorp/aws 6.64.0 is on registry.terraform.io and not yet on
registry.opentofu.org, so stock's `cold_deploy` locks a version choudoufu's
stages cannot resolve. Not a defect in this tree; filed as #1034. The
sixth, corpus-alb-complete, fails greenfield on PriorityInUse, the #673
pattern recurring on the current emulator pin; #673 is reopened. Stale
evidence fell from 26 estates to 1 in the same re-measure (PR
live/board-remeasure-chant-0.62, gate GREEN at
e9320d1565e498e09a320a1b74c8437dfd20132e).

FORK WORK:

- **The three-forge parity epic closes** (#1018, all thirteen sub-issues
  closed, including #1008). `examples/ci-pipelines` generates GitHub,
  Forgejo and GitLab pipelines from one chant project, and this cycle is
  the first time all three have actually been run rather than read as
  YAML. GitLab CE 17.11 took ten pipelines and seventeen jobs across all
  four triggers with no edit needed to the generated file (#1026);
  Forgejo 12.0.4 settled four things this tree asserted and had never
  observed, including that `gh` reaches Forgejo when handed a full
  `/api/v1` URL (#1027); the GitLab governance policy now exists and is
  applied against a real GitLab CE 17.11, closing the two-entry forge
  check (#1008, #1021); staging is now protected on GitHub and Forgejo,
  the branch set derived from #1021's parity table rather than
  hand-written (#1024); and the chant pin moved to 0.62.0, which carries
  per-Op Forgejo credentials so a pull request's `live-check` and
  `live-plan` hold no credential that can apply, `live-plan` and
  `live-discover` share a read pair, and `live-adopt` and `live-apply`
  each get their own write pair (#1028). Running the three forges for
  real found six upstream defects, chant#2299 to chant#2303 and
  chant#2305, four of them fixed in 0.62.0. The pin is now tied to this
  repository's own release rather than able to drift silently behind it
  (#1029), and the CI/CD docs page was corrected and cut from 363 lines
  to 213 to say what each forge has actually run rather than what it was
  assumed to do (#1020, #1025, #1030).

- **gate: init hugo-book submodule, stop swallowing docs errors, scope
  hugo cache to worktree** (#1031). Concurrent `scripts/ci-gate.sh run`
  invocations across worktrees were contending on a shared, unconfigured
  Hugo cache, and the docs step failed with no diagnostic because the
  recipe ran `hugo --minify --quiet`. A fresh worktree also had no
  `site/themes/hugo-book` submodule, failing the same step a different
  way. Both are fixed; the per-worktree cache lands on the mechanism
  alone, stated as such rather than claiming a reproduction that was not
  had.

- **identity golden: render the estate-gen cohorts and pin their
  identities again** (#997, #930). `TestIdentityGolden` renders the 31
  verification cohorts with `internal/live/flocitest.GenerateCohorts` and
  pins their identities by value in a delimited section of the golden,
  with `TestIdentityGoldenCohortsAreDeterministic` proving two renders of
  the same roster produce the same rows in the same order.

## choudoufu v0.16.0 (2026-09-09)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.16.0.json`](live/history/v0.16.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.15.0.json live/history/v0.16.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none

Two headline stages activated, `day2_crash` and `day2_teardown` (#804,
#805, PRs #998, #1004, #1009), and they are the first stages ever
activated on tier-1 fixtures - `live/e2e/crash-interrupt/run.sh` and
`live/e2e/destroy-teardown/run.sh` - rather than on 26 hand-written
per-estate sections. What made that possible is #999's ruling: a
`not_run` verdict on a `Tier1Gated` stage is neutral for `clear` rather
than a miss, because #491 and #643 retired the sweep model that used to
supply those sections, so an estate carrying no section for such a stage
is not an estate that fails it - it is one nothing has asked. On the old
rule the flip was unaffordable, and PR #998 deliberately held it:
activating `day2_teardown` alone would have taken both bars from 27/27 to
0/27. A genuine `fail` still fails such a stage, and a genuine per-estate
`pass` still counts, which is why `day2_crash` reads 1 pass and 26
`not_run` - reference-ec2-vpc's own, a survivor of the retired model.

`BehaviorsProven` did not move: it still reads 1 of 14. Both fixtures
pass, but each is short of the identity kinds #522 makes mandatory for an
identity-touching stage - both carry `server-minted` alone, where the
ruling wants `deterministic` and `none` beside it - and `crash-interrupt`
is scalar-only where the three mandatory shapes are `count`, `for_each`
and `module-nested`. Activation cleared the tier-1 gate; it did not clear
the proof bar, and the two are deliberately separate.

For the first time the board is measured entirely against its own
declared oracle. Every row in v0.15.0's snapshot recorded terraform
1.15.8 while `live/oracle-versions.json` declared 1.16.0; all 27 rows now
record 1.16.1, which is what the pin now declares. The pin moved because
1.16.0 makes the ORACLE itself nondeterministic: hashicorp/terraform#39089,
a spurious `Error: Cycle` on an acyclic configuration, measured at 9
cycles in 20 runs of `corpus-rds-complete-postgres`'s own `day2_replace`
stock oracle plan against one frozen `cold_deploy` state, where 1.16.1
gave 0 in 20. hashicorp/terraform#39076, a planned destroy-then-create
applied create-before-destroy with the destroy silently dropped, lands at
the same commit (038c6f72, PR #38840) and is fixed by the same one (PR
#39091, 1.16.1). That is #1010, off #947 and #1005, and it is why the
previous board's 26/26 was not what it appeared: every row was a verdict
against a version the pin did not name.
`TestOraclePinIsNotAKnownBrokenRelease` now refuses a pin that walks back
onto 1.16.0.

The re-measure is PR #1011, all 27 estates on the 1.16.1 oracle, which
landed at core 25/26 and all 26/27 with `corpus-alb-complete` short; PR
#1015 repinned the emulator to floci's ELBv2 concurrency fix (#1005) and
that estate cleared, restoring 26/26 and 27/27. The snapshot's emulator
digest moves with the repin, from `sha256:a39185cc...` to
`sha256:d9207de1...`.

FORK WORK:

- **`choudoufu version -json` carries the fork tag** (#968). The fork's
  own release version was readable by a machine only out of the human
  first line (`choudoufu v0.15.0 (based on OpenTofu v1.13.0-dev)`) or out
  of `live-plan -json`, which needs a configuration and a cloud call to
  produce. `version -json` itself named only the upstream base version, as
  `terraform_version`. It now prints `choudoufu_version` beside it - the
  same key, from the same `tfversion.Fork`, that `live-plan -json` already
  carries:

  ```json
  {
    "choudoufu_version": "v0.15.0",
    "terraform_version": "1.13.0-dev",
    "platform": "darwin_arm64",
    "provider_selections": {}
  }
  ```

  On a development build the value is `""`, and the key is still written -
  `live-plan -json` made the same choice, and it is the one that matters
  to the caller this was filed for. INTENTIUS/behold checks a version
  floor before it spawns any of the four `-json` verbs, because a binary
  older than v0.14.0 answers an unknown verb with an exit code it would
  otherwise have to pattern-match. Without `omitempty` that caller can
  tell a development build (key present, empty) from a binary too old to
  have the field (key absent); with it, both read as absent and the caller
  is back to parsing the human line. `terraform_version` keeps its name
  and its meaning, so anything written against stock still reads it.

- **Every `live-plan -json` `bound[]` row carries the live identity it was
  matched on** (#967). The row's `identity` was read off the
  pre-projection `identity.Resolution`, which holds one only for the
  paths that settle an identity before anything reads the live system. So
  a marker-bound row - the one shape that was FOUND by its live identity -
  arrived as `{addr, type, source}` with no identity at all, and a reader
  (behold, chant #2104) joining a plan row to a `live-ls` item fell back
  to `addr`. Two other shapes were affected the same way: a
  parent-derived row, whose formula only renders once its parents are
  materialized, arrived with `identity_values` and no `identity`; and a
  record-located one, whose id lives in the record store by design. The
  id now comes from the projection - what the build actually imported and
  read back, recorded per address in `builder.materialize` and read
  through `projection.Result.BoundIdentity` - so `identity` is populated
  wherever a live object was bound, whichever admission path found it.
  `identity_values` is unchanged, and no other key moves.

  `identity` is now ALWAYS on the wire: it lost its `omitempty`, so a row
  with no live id renders `"identity": ""` rather than dropping the key.
  Exactly one materialize path has no live id - a record-backed instance
  (#73, `identity.ClassRecordBacked`), whose values ARE the record and
  which names no cloud object - and it says so rather than inventing one.
  Lint refuses that class today, so no run produces such a row yet;
  `TestLivePlanDocument_topLevelShapeIsPinned` carries one by hand so a
  consumer cannot come to read the key's presence as a fact about the
  estate. Proven red first: a fake-backed command test with one row per
  reachable source (`derived`, `marker`, `record`) asserting each identity
  by literal value fails on both the marker and the record row before the
  fix; `cache` is unreachable from this pipeline, which never sets
  `projection.Options.StateCache`.

  One thing found and deliberately not moved: `source` is classified from
  the PRE-sweep needs-discovery set, so an instance the estate-wide sweep
  failed to bind - a real account's tag index lags a write by minutes -
  is reported as `marker` even when #364's record-first read is what
  materialized it. The identity such a row carries is the record's and
  names the same live object; only the provenance is approximate.
  Narrowing `source` changes what an existing key means and wants its own
  issue.

## choudoufu v0.15.0 (2026-09-08)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.15.0.json`](live/history/v0.15.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.14.0.json live/history/v0.15.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none

The board is carried forward from v0.14.0 unchanged: its 27 rows still
date from PR #939 at 7841ac337f, before the stamp retirement (#644, PR
#944) and before the two fixes below merged. Since v0.14.0 the stamp
retirement is measured clear on `corpus-eks-basic` (Gauntlet runs
34155541362 and a local run) and `corpus-rds-complete-postgres` (run
34148414213) only; nothing has re-measured the rest, because the nightly's
verdicts PR still cannot land (#948). This release exists to ship #962 to
its consumer, not to move the board.

Live-certified: `gauntlet live-cert reference-ec2-vpc -target aws` in
us-east-2 at 4d72968cdb, all four stages pass (cold_deploy, migrate,
test_plan, test_apply), 5 objects, under the 5 USD ceiling. The verdict is
recorded in `live/gauntlet.json`'s `live_cert` row and in the snapshot.

FORK WORK:

- **The estate-wide sweep signs as each provider configuration's
  principal** (#957). The Cloud Control and Tagging clients the sweep
  builds for a provider configuration were built with no credentials at
  all, so region was the only thing read out of a provider block for
  them, and against an endpoint override they were never signed. On a
  two-account estate (claim 19) the tag index was therefore fetched once
  per pass as the same nobody, and the emulator, which resolves the
  calling account from the access key id on the wire, filed both fetches
  under its default account; the per-provider plugin legs covered for it,
  so the board stayed green and the second account's sweep was simply
  never measured. The sweep clients now resolve the block's own principal
  the way the provider does - static `access_key`/`secret_key`/`token`,
  then `profile`, with an `assume_role` block layered on either or on the
  default chain, all deferred to first use - and sign with it even against
  an endpoint override when the block names one, so the account travels
  on the wire. A block that names nothing keeps the old behaviour. The
  client's own `HTTP Request Sent` line gains `signed_as=<access key id>`
  (or `unsigned`), read back off the request's Authorization header, and
  claim 19 counts the tag-index fetches per account off it: one signed as
  each account and none unsigned, in both the bind and the recovery
  steps. Proven red against the v0.14.0 binary, which fails that step
  with "the estate-wide tag index was never fetched signed as account
  000000000000", and by a fake-backed command test whose two provider
  configurations must produce two `GetResources` calls signed as two
  different key ids ("[unsigned]" before the change).

- **`live-plan -json` carries the content match** (#962). A declared
  resource whose identity the server assigns, an `aws_vpc` say, is an
  omission (`NEEDS_DISCOVERY`) in the document, and the live object the
  estate-wide sweep matched to it by content - the row the `-adoption-only`
  human render prints under "Adoptable", with the arguments it matched on
  and the two marker values that adopt it - appeared nowhere in the
  document. INTENTIUS/chant's terraform lexicon, which proposes claims
  straight off the document, measured that on the v0.14.0 binary against
  the pinned emulator and found no way to the row: `-adoption-only` is
  refused beside `-json`, and `TOFU_LIVE_COLLECT_UNCLAIMED=1` ran the sweep
  and dropped its answer. The document now has two more top-level sections.
  `adoptable` is one row per content match: `addr`, `type`, `identity`,
  `matched` (a list of `attribute`/`value` pairs, the "matched on:" line),
  `adopt_tofu_estate`, `adopt_tofu_address`, and the same `adopt_command`
  the human render prints. `swept` names every resource type the sweep
  listed in full, so an empty `adoptable` reads as "looked and found
  nothing" when the declared type is in `swept` and as "this run did not
  ask" when `swept` is empty; the run asks under `-adoption-only` or
  `TOFU_LIVE_COLLECT_UNCLAIMED=1`, as before. `unowned` is unchanged and
  disjoint from it: an object read at an identity the configuration
  declares, against one the sweep found for a declaration that declares
  none. `TestLivePlanDocument_topLevelShapeIsPinned` pins the new shape by
  value; chant #2168 is the consumer told.

## choudoufu v0.14.0 (2026-09-07)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.14.0.json`](live/history/v0.14.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.13.0.json live/history/v0.14.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none

The headline counts did not move, but the board was re-measured rather than
carried forward. Stage 12, plan approval, went from planned to active (#888,
PR #903), which took both bars to 0/26 and 0/27 until every estate had been
re-run carrying the new leg; the catch-up landed in PRs #923, #925, #926,
#927 and #931. All 27 rows now carry a 2026-09-07 run, and `plan_approval`
reads 27/27 pass where v0.13.0's snapshot read 27/27 `not_run`.

Those 27 rows were measured at 7841ac337f (PR #939), before the stamp and
`module_prefix` retirement (#644, PR #944) merged, so the board carries
that change forward unmeasured on 25 estates. It is measured on two: after
#944, `corpus-eks-basic` reads clear on the runner (Gauntlet run
34155541362) and on a laptop, and `corpus-rds-complete-postgres` reads clear
on the runner (run 34148414213). The nightly that would have re-measured
the rest cannot land its verdicts yet (#948).

Live-certified: `gauntlet live-cert reference-ec2-vpc -target aws` in
us-east-2 at e6a9698161, all four stages pass (cold_deploy, migrate,
test_plan, test_apply), 5 objects, under the 5 USD ceiling. The verdict is
recorded in `live/gauntlet.json`'s `live_cert` row and in the snapshot.

ENGINE WORK:

- **A tombstone records only what this estate's own apply destroyed** (#854,
  PR #900; #908, PR #913; #901, PR #920; #938, PR #943). v0.13.0's replace
  tombstone was written from one fact about the record: its identity changed
  at an address the final state still has. An `import` block pointing an
  address at a second live object, a `live-mv` onto an address that already
  held a record, and a `lifecycle.destroy = false` create all produce that
  same fact and destroy nothing, so a displaced object still wearing the old
  marker was pruned as "destroyed by an earlier apply of this estate" while
  it was running. The signal now comes from the plan: `LiveRun.WriteBack`
  is handed the addresses whose action is `DeleteThenCreate` or
  `CreateThenDelete`, an entry is written only when the plan names the
  address and the identity moved, and import and live-mv write nothing, so a
  displaced live object is refused as a collision rather than described as
  destroyed. The superseded-claimant detail now says which cases write an
  entry and which do not.

  That plumbing shipped inert. `replacedInstances(plan)` was evaluated after
  `Core.Apply` had drained the applied changes out of `plan.Changes`, so the
  replace set reaching the write side was empty on every real run
  (`BEFORE-APPLY replacedInstances=[aws_instance.web]`, then `AFTER-APPLY
  replacedInstances=[]`), no replace recorded a tombstone, and one ForceNew
  replace blocked the estate on its next plan. The set is now read before the
  apply goroutine starts, and `TestWriteBackSeesTheReplaceSetAfterApply`
  observes the value the call site actually passes after a real apply rather
  than the function against a synthetic plan nothing drains.

  Two shapes on the deposed path were then settled. A `create_before_destroy`
  replace whose destroy leg fails leaves the old object deposed and alive
  while the plan still says `CreateThenDelete`; the write side now asks the
  address's final state whether the superseded identity may still be one of
  its deposed objects and writes no entry when it may. The recovery apply
  that later destroys that deposed object schedules a deposed destroy, not a
  replace, so neither fact held and the identity this estate terminated was
  recorded nowhere; its lingering tags then made it a second claimant, and
  `reference-ec2-vpc`'s `day2_crash` refused with `Two live resources
  claiming one address`. `WriteBack` now also takes the plan's deposed-key
  `Delete`s and writes the entry once the key has left the final state's
  deposed set. `day2_crash` moved from `verdict=fail` (`the post-recovery
  plan exited 1`) to `verdict=pass` with the other twelve stages unchanged.
  `pruneSupersededEntry`'s deposed-over-tombstone ordering stays as the
  compatibility leg for records an older build wrote, and is now pinned by a
  case that sets both for one object.

- **An ordinary ForceNew replace is not a displaced marker** (#885, PR #902).
  `displacedFrom` compared the identity the configuration computes for a
  declared address against the one the cloud attached to the live object
  wearing that address's marker, and reported any mismatch as `Live resource
  displaced from the address it is marked for`. Those two strings also differ
  in the plan before a ForceNew replace, so on
  `corpus-giantswarm-crossplane`'s `day2_replace` the warning asserted "Two
  different live resources therefore answer to one address" with exactly one
  role in the account, and "Nothing is proposed for this resource" directly
  beneath the same plan's own `must be replaced` line. The estate's own
  current-identity record now tells the two apart: a record naming this
  object is the estate's statement that the address still owns it, and the
  mismatch is a pending change the ordinary diff owns. That verdict is silent
  and hands out no cache vouch. A record naming a different object, no
  record, an unreadable record and no record store at all warn exactly as
  before, and the `BREAK=replace` control still refuses by name. The
  warning's detail no longer describes the plan, which a scan cannot see;
  `TestOwnershipAddress_forceNewReplaceIsNotDisplacement` and
  `TestOwnershipAddress_displacedDetailDoesNotDescribeThePlan` were both red
  against the old sources.

- **A multi-provider estate keeps the tag-index vouch for client-named
  instances** (#905, PR #912). `discovery.Merge` concatenated every other
  field a pass produces and dropped `VerifiedDeclared`, #692's vouch for a
  CONCRETE declared instance. `MarkerVerified()` is built from it, so in any
  estate with more than one provider configuration the `-refresh=false`
  state-cache hit could never fire for a client-named instance;
  needs-discovery instances were unaffected because their vouch rides
  `Bindings`. A straight append is sound because a declared address belongs
  to exactly one resource block and so to one provider configuration, and a
  repeated entry from a global service's sweep collapses in the address-keyed
  map. Measured on claim 16's two-region estate against the pinned emulator:
  with the fix reverted, 2 of 5 instances were served from the cache and
  per-pass requests read `aws.east (us-east-1) 43, aws.west (us-west-2) 15`;
  restored, all 5 hit and the requests read `26` and `13`. The scenario's
  step 2 now asserts the CONCRETE log group's cache hit beside the VPC's.

- **A region change refuses instead of abandoning the old region's marked
  object** (#906, PR #914). Repointing a block from `aws.west` to `aws.east`
  planned the create in us-east-1 and said nothing about the VPC still in
  us-west-2 carrying `tofu-estate` and `tofu-address` for that address, and
  the coverage line beside the create promised "Marker discovery will find
  it", which cannot come true because discovery for that address now lists
  the region the object is not in. The sighting classifiers now file which
  provider configuration saw a marked object, and `Merge` refuses every
  address whose object was sighted only by configurations that do not declare
  it, with `Marked resource outside its address's provider configuration`,
  naming the object, both regions and three remedies. An object also sighted
  by its own pass (an account-global list such as IAM or S3) is untouched,
  and a single-provider estate cannot produce the finding. Per the 2026-09-06
  ruling the refusal sits behind a fourth `strict` toggle, `provider_change =
  "refuse" | "recreate"`, pinnable at `"refuse"`; under `"recreate"` the plan
  proceeds as stock does and warns, `Marked resource abandoned by a provider
  configuration change`, while the coverage line reads "Marker discovery will
  NOT find it". Claim 16's step 5 now asserts the refusal by value, and
  `TestLivePlan_needsDiscoveryDoesNotBindAcrossProviders`, which had asserted
  the abandoning create since #283, is split into a refusing default arm and a
  `"recreate"` arm carrying its original assertions.

- **One live object seen by two enumeration legs is one claimant** (#928, PR
  #935). Three legs file claimants on a declared instance and only
  `Discover`'s own scan loop deduplicated; the Cloud Control scan and the
  estate-wide tagging sweep appended unconditionally. A declared type in a
  service the Resource Groups Tagging API does not index (#692) and that the
  provider cannot list natively (#881) is scanned by both, so
  `corpus-overture-tiles`'s `day2_rename` refused a moved block with `Two
  live resources claiming one address` and printed the one instance
  profile's identity twice as both sides of the collision. The guard now
  lives on the entry as `addClaimant`, keyed by import identity, and all
  three legs go through it; a claimant with no identity is never
  deduplicated. Measured against hashicorp/aws 6.59.0 the exact routing
  reaches 2 admitted types today (`aws_iam_instance_profile` and
  `aws_iam_service_linked_role`) and the guard covers all 1027
  cloud-observable admitted types.
  `TestTwoDifferentLiveObjectsAcrossTheTwoLegsStillCollide` is the control:
  two different objects at one address still refuse and the refusal still
  names both. The stage reads `verdict=pass` with 0 add, 0 destroy and 16 tag
  rewrites; the board already recorded the row clear, and it is now true.

- **The HCL-rewriting stamp and `module_prefix` are retired** (#644, PR
  #944). `internal/live/stamp` still carried the pass that wrote markers by
  rewriting configuration bodies, dead on the default path since
  `CHOUDOUFU_NODE_RESOLVE` defaulted on (#451, 2026-08-25), and
  `${tofu.marker_module_prefix}` existed for that rewrite alone, because
  several instances of one module call share one `*hclsyntax.Body`. The
  ruling on #644 was to delete rather than split: `stamp.go` (2633 lines),
  `perinstance.go`, `sharedbody.go` and the 21 test files that drove them go,
  along with `markers.ModulePrefix*`, the `GetTerraformAttr` arms in
  `internal/configs/static_scope.go` and `internal/tofu/evaluate.go`,
  `StaticEvaluator.WithModuleInstance`, lint's `RuleReservedSymbol` and its
  fixture. The package goes from 15,758 lines across 62 files to 5,593 across
  39; the branch is 929 insertions and 12,109 deletions over 59 files. The
  static evaluator stays, as HANDOFF item 3 says it must.

  Five of LayerStamp's eight refusals retire with the mechanism that raised
  them; `Ownership marker conflict`, `Ownership markers not stamped` and
  `Unmarked apply of a marker-only resource` stay, and `live/LIMITATIONS.md`
  goes from 223 refusals to 215 and 28 lint rules to 27. The deletion forced
  one fix: with the rewrite gone, `CHOUDOUFU_NODE_RESOLVE=0` would have run
  with no marker writer at all and created every resource unmarked, silently.
  `NodeResolver` is now installed as `tofu.ConfigValueAdjuster` on every run
  and the flag governs only identity resolution; `TestLivePlan_identityFatal`
  caught the one call site that had used the resolver's presence as a stand-in
  for the flag. Two things this removes are named rather than dropped:
  `declared_tagged = "untag"`'s marker suppression, inert since 08-25 and
  still without a node-path port (`live_policy.go` carries the note), and the
  plan-time `Unstamped marker-only resource` error, which `live-check` still
  reports offline at the same 55 sites.

  The refusal registry was re-measured with `refusal-probe -schemas
  -allow-partial-corpus` before and after, per entry: 8247 sites, 4632
  instances, 193 blocked over 228 corpus entries, and not one of the 27
  entries moved. The issue's older baseline (10363, 4912, 203) does not
  reproduce because the corpus manifest has moved since, which is why the new
  baseline was taken on the unmodified tree first. The eight registry entries
  deleted here measured zero sites before the change. The core-set gauntlet
  was not re-run for this change; the board line is whatever the release
  re-measure records.

- **One config-subset evaluator, in `internal/live/staticeval`** (#826, PR
  #934). Six packages each carried their own copy of the "what can be
  evaluated statically" subset: identity's `evalPure` and `isSymbolic`,
  lint's `staticCount` and `staticForEachKeys`, dataread's `staticEvalExpr`,
  discovery's `staticArgumentValue` and foreign's `staticString`, about 290
  lines together, with nothing in the tree comparing what they accepted, and
  two doc comments arguing for the copies on import-cycle grounds. The new
  package imports nothing under `internal/live` itself (`markerkey` and
  `markers` arrive only through `configs`, checked with `go list -deps`), so
  no consumer can cycle back into it. It exports `Allowed`, `Evaluable`,
  `FirstDisallowed`, `Evaluate`, `EvaluateOK`, `Scoped`, `Count`,
  `ForEachKeys` and `Argument`; all six copies and five more instances of the
  same five-root switch inside identity now call it, with each behavioural
  difference kept explicit rather than averaged away. `Allowed` (the five
  roots the static scope answers) and `Evaluable` (those plus `count`,
  `module`, `data`, `self`) stay two predicates because only identity's
  symbolic check wants the second, and one refusal sentence in discovery
  gains an "a" so foreign's stays byte-identical.

  The identity golden did not move: 1810 rendered identities across 654
  configuration directories. The allowlist is pinned by value and the recover
  was proved load-bearing by deleting it and watching the test process crash.
  One finding is left as its own change: `Argument` has no recover because
  neither copy it replaced had one, so discovery's content match and
  foreign's classification can still crash on an ancestor's `each.key`
  reaching through a `local.*`, where lint, dataread and identity degrade to
  a refusal. stamp's five copies were not migrated; they died with #644.

- **Every package that branches on `identity.Class` has a handler table and
  an exhaustiveness guard** (#810, PRs #932 and #937). Adding a class was a
  change across 34 non-test files that nothing failed loudly on; the gauntlet
  found the misses. `internal/live/identity/classes.go` now exports
  `AllClasses()` and `ClassTableGaps`, with `TestAllClassesMatchesTheConstBlock`
  parsing `identity.go`'s const block so the list cannot drift from the
  declarations. Each consuming package has a `classes.go`
  (`internal/command`'s is `live_classes.go`) holding one
  `map[identity.Class]handler` with a field per decision and the old branch
  bodies moved verbatim: projection (4 sites), command (5), mv (3),
  liveimport (1) and discovery (12 comparisons at 10 sites across 7 files),
  each with a `TestClassTableIsTotal` that was proved red by deleting a row.
  Fallbacks are each site's own: where a site compared for equality against
  one named class, a plain map index with the zero handler is the old answer;
  projection's `classFor` keeps the needs-discovery fallback that
  `orderWork`'s `default:` arm used to supply. Not converted, and measured
  with a `go/ast` scan rather than grep: lint's three sites are `lint.Class`,
  #73's logical-type axis, and `tools/refusal-probe/schemas.go` holds one
  comparison outside the named packages. The identity golden did not move.

FORK WORK:

- **`live/rowgen-convergence.json` is retired** (#695). Its headline,
  adopted-unchanged, is the metric on record as not predicting onboarding
  success -- three sessions read it as coverage and planned work around
  raising it -- and measured against its readers, one per-type fact and four
  counts out of a 516KB artifact were load-bearing. Those are now
  `live/rowgen-mismatches.json` (`row-gen -mismatches`), and the separate
  #387 measurement it had absorbed is `live/schema-precedence.json`
  (`row-gen -schema-precedence`); both are value-identical to what the old
  artifact recorded. The ratio, the per-service breakdown of the same ratio,
  and seven per-row fields nothing read are gone.
  `live/artifact_readers_test.go` is the new guard: no generator under
  `tools/` may write a committed artifact nothing outside it reads.

- **`live-plan -json` is reachable on a configuration that declares its own
  estate** (#894). `#788`'s document could be produced only through
  `live-plan -estate=NAME -json`, and that flag is refused beside a `live`
  block or an `estate.chdf.hcl` sidecar -- so the shape the docs recommend
  was the one shape the document could not be produced for. `choudoufu plan
  -json` and `choudoufu live-plan -json` now print it there too, from the
  same pipeline and byte-identically to the `-estate` form. `-estate` beside
  a declared estate is still refused; an `apply -json` still has no document
  and still says so.

- **`-json` keeps stdout to the document** (#894). The plan graph's own UI
  hooks wrote to stdout, so a configuration with a data source printed
  `data.x.y: Reading...` ahead of the document and piping stdout into a
  parser failed. Progress and diagnostics now go to stderr, as stock `plan
  -json` does. `live-check -json` was checked for the same defect and does
  not have it.

- **Stage 12, plan approval, is active and measured on every estate** (#888
  and #903; PRs #904, #923, #925, #926, #927, #931, #936 and #939). The
  stage's `Proves` line had described #878's mechanism since before that
  mechanism existed, and it was `Headline: true`, but `live/gauntlet.json`
  read `plan_approval: not_run` on all 27 rows: the behaviour a consumer gates
  on (INTENTIUS/chant#2081) was proved by one smoke scenario on one fixture
  and by unit tests, which is evidence for the mechanism and not for the
  board. Every `live/e2e/<estate>/run.sh` now carries a `PART P` leg between
  `drift_reconverge` and the day-2 parts: edit exactly one argument reaching
  exactly one instance, `plan -out=approved.tfplan` asserting the change set
  is that instance alone, move the world out of band on a different object
  through the AWS CLI (each estate's own `drift_reconverge` mutation, lifted),
  `apply approved.tfplan` asserting exit 3, the refusal by name, the extra row
  by address and by the live identity it was computed against, and, read back
  through the CLI, that the reviewed change did not land; then put the world
  back and apply the same file, which must succeed. `BREAK_APPROVAL=1` runs
  the stage's recorded Break line literally and must fail, and did on all 27.

  The leg landed on `corpus-giantswarm-crossplane` and `corpus-iam-policy`
  first, then on the other 25 estates in five batches, then one line in
  `tools/gauntlet/stages.go` flipped the status, and a re-measure of all 27
  estates at `-parallel 4` (44m11s) wrote the rows. The flip alone took both
  bars to zero, because no row had been re-measured since the leg was
  written; the number the re-measure produced is in the board movement
  section. Writing 27 legs taught a few things now recorded in the scripts: a
  resource with a dependent data source cannot carry the reviewed edit (the
  bucket policy joins the change set), `corpus-leynos-monitoring`'s `-target`
  scoping needs no exemption because `apply <planfile>` re-plans from the
  apply's own arguments, an `aws_db_instance`'s identity is its
  `DbiResourceId` and a Route 53 record's carries no trailing dot.

  The re-measure exposed one regression, `reference-ec2-vpc`'s `day2_crash`
  (a planned stage, so neither bar moved): #920 stopped tombstoning a deposed
  object whose destroy had not run, and nothing wrote the tombstone when that
  destroy finally did, so the next plan refused with `Two live resources
  claiming one address`. It was left in the artifact as measured rather than
  signed off in `live/gauntlet/regressions.json`, and fixed separately (#938).

- **The boundary holds across provider configurations, measured on two
  regions and then on two accounts** (#845, PR #909; #907, PR #921). No smoke
  claim ran a second provider configuration, so the first real multi-region
  defect (#745, fixed in PR #837) was proven by fake-backed unit tests only
  and the questions a two-region estate raises had no answer anyone could
  run. Claim 16, `just smoke the-boundary-holds-across-regions`, declares
  `aws.east` and `aws.west` under one `tofu-estate` marker and one record
  store, with a log group of the same name in each region. It reads both
  objects back with the AWS CLI, plans empty, and prints the per-pass request
  count off the SigV4 credential scope (43 for us-east-1, 15 for us-west-2)
  alongside the listing count per type: the mirrored type listed once per
  region, the east-only account-global bucket once across both passes.
  Deleting the west log group out of band produces a plan that names
  `aws_cloudwatch_log_group.west` and nothing else while east's instances
  stay served from the cache; deleting the cache and the record store yields
  an identical change set with a different coverage report. Two answers are
  pinned as they are: the unit of the sweep is the provider configuration,
  so dropping a region's last declaration drops the region from the sweep
  and its marked objects sit there with `No changes.`, and a region change
  is a replace whose old object is left behind (#906, filed). `BREAK=1`
  strips the surviving object's markers and points `aws.west` at us-east-1,
  which makes the deleted instance read `state cache hit ... ownership
  record-attested` for an object that no longer exists, and step 2 fails on
  that line. 48s measured against a 2 min budget. Writing it also found
  #905: `discovery.Merge` drops `VerifiedDeclared`, so the tag index's vouch
  is empty for every concrete instance in any multi-provider estate.

  The cross-account leg was the one question the region scenario asserted by
  construction. floci turns out to present two account ids, either by
  reading a 12-digit access key id as the account or through `assume-role`,
  and its stores are partitioned by account, so claim 19, `just smoke
  the-boundary-holds-across-accounts`, measures the same estate with
  `aws.home` and `aws.other_account` in one region: 13 requests signed as
  each account, a delete in account 111111111111 planned as one create there
  and nothing in 000000000000, and an empty plan after losing the cache and
  the record store. Its `BREAK=1` swaps the second alias's credential for
  the home account's and catches the same silent unchanged read on the
  account axis. 32s. Two things were left for the maintainer: EC2 in the
  emulator stamps every object's `OwnerId` with the default account
  (lex00/floci#196), and the sweep's own tagging and Cloud Control clients
  are built from the process environment's credentials for every provider
  configuration, so the estate-wide tag index is fetched from one account.

- **A record-only identity survives cache loss, and losing the record itself
  proposes exactly one create** (#852, PR #910). PR #851's located-fallback
  fix for a wire-composite identity was proven against fakes only. Claim 17,
  `just smoke record-only-survives-cache-loss`, applies an `aws_iam_group`
  and an `aws_iam_group_policy` with no `name` argument, so the policy's
  two-part identity is assigned by the provider and no tag, listing or
  configuration expression carries it; the scenario prints the recorded
  group and policy name by value, wipes the cache and `.terraform`, and
  requires `No changes.` together with a `GetGroupPolicy` read in the debug
  log that used exactly the recorded pair. `BREAK=1` also deletes the
  identity record before that re-plan and must see `Plan: 1 to add` naming
  `aws_iam_group_policy.app`. The resource is not one of the 27 types PR
  #851 named, and the claims page says why: the three that reach the wire
  fallback are not implemented by the pinned emulator, and the other 24
  carry ratified identity rows that rebuild the same identity from
  configuration with or without a record, measured by applying
  `aws_lb_target_group_attachment` and re-planning with its record deleted.

- **A replaced object's shadow is pruned by tombstone, a live duplicate
  refuses, and a refused destroy writes no tombstone** (#850, PR #911; #919,
  PR #942). PR #849's tombstone mechanism had fake-backed tests only, and
  before it the live-duplicate case warned and exited 0, so a control
  written against the old behaviour would have passed while proving
  nothing. Claim 18, `just smoke a-shadow-is-not-a-claimant`, replaces an
  `aws_instance` twice through a ForceNew `subnet_id`, reads each terminated
  instance back with the CLI still wearing `tofu-estate` and `tofu-address`,
  and asserts by value that the record's `tombstone` is a list holding both
  destroyed ids under the live `import_id`. The next plan exits 0 with both
  dead identities in `Live resource displaced from the address it is marked
  for` warnings that propose nothing. `BREAK=1` manufactures a second
  running instance carrying the survivor's markers with nothing recorded as
  having destroyed it, and the plan must refuse with `Two live resources
  claiming one address` naming both ids. Writing the scenario found that no
  replace on merged main recorded a tombstone at all: `backend_apply.go`
  read `replacedInstances(plan)` after `Core.Apply` had drained the changes
  (#908, fixed by PR #913).

  Step 7 covers the write-side change from #901: a `create_before_destroy`
  replace whose destroy leg fails must not record the deposed object as
  destroyed. Of the two mechanisms the issue proposed, only an IAM deny of
  `ec2:TerminateInstances` under `FLOCI_IAM_ENFORCEMENT=true` works on the
  pinned image (`disable_api_termination` is accepted and ignored), so the
  step proves the fence on a throwaway instance first, then applies a third
  replace under a `no-terminate` role. The apply exits non-zero with the
  replacement created, the CLI lists both instances `running`, the record
  names the old one under `deposed[]` and not under `tombstone[]`, and the
  next plan proposes `aws_instance.web (deposed object ...) will be
  destroyed` rather than pruning it. `BREAK=1` now runs both arms on one
  estate; the second patches the record to list the running deposed
  instance as a tombstone, which is what the pre-#901 write side produced,
  and the read must refuse it. The table's budget is 3 min.

- **The head-of-line fixes are measured on real AWS** (#867, PR #917). #683
  and #839 split the read pass's and the sweep's single bounded channel into
  an in-flight bound and a buffered-answers bound, proven against fakes,
  with the real-AWS number owed. Three steady-state plans of the 745-instance
  terralith in us-east-2 on provider 6.59.0 span 50.0s to 57.1s with 6% to
  20% idle and a largest stall of 4.68s; three stock plans of the same
  estate in the same session read 0% to 42% idle with a largest stall of
  8.04s. In #683's session the fork idled 49% to 56% against stock's 20%,
  and the comparison that survives is the fork's share next to stock's in
  one session, since an account does not throttle the same way twice. Every
  one of the nineteen stalls on both sides ends in a `retrying request`
  line, and all nine of the fork's read-pass stalls fall in the last quarter
  of their run, which is the shape the split predicts. The sweep showed two
  throttled list calls across three runs, 1.23s and 1.51s, and this estate
  cannot test `DefaultSweepBufferFactor = 10`: 32 of its swept types are
  answered by one estate-filtered `GetResources` and only three take the
  per-type list path, so a factor of one would have produced the identical
  run. The doc comment cites the negative result and names the estate shape
  that would test it.

  The instrument had to be recovered first, because #683's
  `live/wallclock-trace` branch no longer exists. It is now
  `live/live-cert/wallclock-gaps.py`, with two corrections: the gap window
  is closed on the right, since the SDK's retry line lands in the same
  millisecond as the request that ends the stall and the old bound dropped
  it (12 of 12 of #683's own gaps are retry-closed, where it had read 6 of
  12), and stalls are attributed by `tf_rpc` rather than by the clock,
  because the sweep's client-side-filtered `aws_iam_policy` listing is still
  arriving at t=24s. `terralith-scale.sh` gains `WALLCLOCK_TRACE=1`, and
  `site/content/docs/model/plan-cost.md` gains a stamped "What the split was
  worth, measured" subsection in place of the sentence saying read-side
  throttling had never been measured: 43 to 46 throttled requests per
  steady-state plan at width ten, every one retried and answered. The
  live-cert harness's `ssm` record store cannot open against real AWS
  because its `key_prefix` starts with `/` (#916, filed); the run used
  `RECORD_STORE_BACKEND=local`, which is what #683 used.

- **`gauntlet notes` no longer prints `readiness.json`'s whole types array**
  (#897, PR #899). The release procedure at the top of this file points at
  `go run ./tools/gauntlet notes`, and for v0.12.0 to v0.13.0 that command
  produced 51,800 lines and 1,559,007 bytes, of which the board movement was
  the first 17. `diffReadiness` was a shallow key compare written before
  `live/readiness.json` existed, and the file's top level is one `types` key
  holding 1699 entries, so any change to any type rendered both arrays as a
  single bullet. The `types` key is now diffed by each entry's `type`
  against its `tier` and rendered as one bounded line, with named movers
  capped at 10 and a `+N more` tail; the other top-level keys keep the
  before-and-after render. The same pair now produces 16 lines and 381
  bytes, and because the only difference between those two snapshots is
  `aws_wafv2_api_key`'s `rejected_reason` wording, the Readiness section is
  omitted rather than invented. Three tests in `tools/gauntlet/notes_test.go`
  hold the size bound and the omission, each proved red against the old
  code.

- **`live/LIMITATIONS.md`'s refusal sections are rendered from
  `check.AllRefusals()`** (#698, PR #924). Hand-typed refusal prose is the
  class the repository keeps catching stale. Measured before the change, the
  document was 378397 bytes with 59.1% inside a generated span, and of the
  catalog's 223 refusals 188 had a generated entry and 35 did not: the 28
  lint rules and 7 non-lint refusals that defer to a hand-written entry.
  `tools/limits-gen`, which has owned the `refusal-table` and
  `refusal-entries` spans since #110, now writes a third span,
  `lint-roster`, at the head of "Enforced today" with one row per rule, its
  severity, the entry that documents it and that entry's fixture directory
  under `live/e2e/limits/` (25 of 28; the three receipt rules are specified
  in `live/RECEIPTS.md`), and the entries span widens from 188 to all 195
  non-lint refusals, the 7 deferring ones getting a section that names the
  fuller hand-written entry. The render itself now refuses and writes
  nothing when a refusal it would give an entry to has no description, when
  a lint rule's heading has no fixture directory, or when a refusal cites a
  heading nobody wrote; each was proved red by breaking the tree, and a
  hand edit inside a span still fails `TestSpansAreCurrent`. `just limits`
  regenerates it and is idempotent. The page grows to 388039 bytes rather
  than shrinking, because the roster and the widened entries are new
  content; the shrink the issue asks for arrives when the 28 lint rules'
  prose moves into their doc strings, which is a doc-string change left for
  the maintainer, and the #613 unmigrate guard is still outside the registry
  and so uncovered.

- **The `ssm` and `s3` record stores applied `key_prefix` twice** (#916, PR
  #918). `newRecordStore` handed the prefix to the backend as its own
  namespace, and every key it was then asked for already began with it, so
  against real AWS `record_store "ssm" { key_prefix = "chdf916probe/e1" }`
  wrote `/chdf916probe/e1/chdf916probe/e1/.store-sentinel`, `s3` did the
  same, and the default derived from the estate landed at
  `/tofu-records/<estate>/tofu-records/<estate>/...`. Nothing inside the
  package could see it, because both halves of every round trip went through
  the doubled name and agreed with each other. What broke was everything
  outside it: an operator's IAM policy, `aws ssm get-parameters-by-path`, the
  reference page's example and the live-cert harness's own teardown, all of
  which name the prefix once. The backends are now built with no prefix of
  their own, `NewSSMStore` no longer turns an empty prefix into `"/"` (which
  rendered a `//<key>` name real SSM rejects), and
  `TestRecordStoreRendersTheKeyPrefixExactlyOnce` asserts the rendered name
  against a literal rather than through a round trip. The `local` backend,
  whose `path` is a directory, was never affected. The harness's `key_prefix`
  loses the leading `/` that #688 refuses, so `TARGET=aws` live-cert can open
  its store again. Every probe resource was deleted and verified gone.

- **`TestMkConfigDir_new` asserts the mode `mkConfigDir` actually promises**
  (#895, PR #898). `mkConfigDir` creates the directory with `os.ModePerm`,
  which the kernel masks with the process's umask, and the test asserted
  `0755`, true only under `umask 022`. On a developer machine with `umask
  077` `scripts/ci-gate.sh` read red on an unmodified checkout (`Expected
  mode: 0755, but got: 0700`), which is how it surfaced while gating the
  v0.13.0 release. Nothing in the tree reads that directory expecting a fixed
  mode and the code is upstream's unchanged shape, so the test now computes
  `0777 &^ currentUmask()`, with the helper split by build tag the way
  `signal_unix.go` and `signal_windows.go` already are. It was proven
  load-bearing by changing `mkConfigDir`'s base mode to `0700` under `umask
  022`, where the old assertion would have passed by coincidence, and
  watching it fail.

- **estate-gen cohorts render at run time; the committed cohorts retire**
  (#699, PR #929). `live/e2e/estates` held 32 committed estate-gen cohorts,
  generator output kept in git: every working copy grew an ignored
  `.terraform/` in each of the 31 rendered directories, `.gitignore` carried
  an exception block to manage exactly that, and a regeneration was a
  213-file diff nobody read. `tools/terralith-gen` had already chosen the
  other model. `internal/live/cohorts` now holds the 31-entry roster (each
  cohort's pinned `-types` list and the supporting types the generator adds),
  `tools/estate-gen -all` renders the whole roster into `-out/<cohort>`
  sharing one schema acquisition (all 31 in 13 seconds; `-out` is required
  now, since the old default would re-create the deleted tree), and
  `flocitest.GenerateCohorts` shells out to it into `t.TempDir()`. The 32
  `README.md` files stay: 9161 lines of hand-written ratification evidence
  and emulator findings that a dozen files cite by path. The
  `live/e2e/estates/*` glob leaves `live/corpus-manifest.json`, which is the
  writer that put `.terraform/modules` there in the first place.

  A full render was diffed against the committed tree before anything was
  deleted: 30 of 31 cohorts byte-identical, and `route53-cloudfront` one line
  apart (`vpc_region = "placeholder"`, a generator force-fill the committed
  copy predated), so that is generator drift and the ruling moved to the
  cohort's README. The identity golden lost 704 rows and changed none: 1810
  identities across 654 directories to 1106 across 623, every removed row
  under `live/e2e/estates/`. The cost is said in the pin's own note: the
  cohorts' rendered identities are no longer pinned by value anywhere, and
  what covers them is the acceptance tier's apply-and-replan over freshly
  rendered trees. `TestEstatesHoldsNoConfiguration` and
  `TestGeneratedCohortsMatchTheRecordedRoster` are the new guards, both
  proved red. Left for a follow-up: `tools/estate-gen/files.go` still writes
  the old `-out` path into each rendered `GENERATED.md`, and
  `live/fork-surface.json` and `live/cohort-triage.json` still name the
  deleted files until their own generators next run.

- **`corpus-fetch` is guarded against reaching an estate-gen cohort** (#940,
  PR #941). Right after #699 merged, worktrees still showed 31 untracked
  `live/e2e/estates/*/.terraform/` entries, and the issue read that as
  `just corpus-fetch` still writing there. Measured, the writer was already
  gone: #699 had removed the glob, and `corpus-fetch`'s module pass writes
  `.terraform/modules/modules.json` only into directories `Manifest.Resolve`
  returns. The stray directories were written by a `corpus-fetch` run in a
  worktree created before #699 and survived the rebase onto it, and the
  primary checkout's copies date from August. What this adds is the guard
  the issue asked for: `TestManifestReachesNoEstateGenCohort` in
  `tools/corpus-fetch` resolves the real manifest against a temp root where
  every roster cohort holds a `main.tf`, so a glob cannot hide behind
  `Resolve`'s empty-directory skip; re-adding the old glob fails it naming 32
  directories. A worktree still carrying the leftovers clears them with
  `git clean -fd -- live/e2e/estates`.

## choudoufu v0.13.0 (2026-09-06)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.13.0.json`](live/history/v0.13.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.12.0.json live/history/v0.13.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none
- Emulator: repinned from `ghcr.io/lex00/floci@sha256:c55d74e13e96c8b132056677337dba0084bb0b427cb039be2dbf9a8b7efc0948` to `ghcr.io/lex00/floci@sha256:a39185cc3971d0188663d61043cb038dff1260d8a975b1aa72c4e2bb1feac3cb`

Unlike v0.12.0, this board was re-measured rather than carried forward: the
emulator was repinned (PR #862), the whole board was then swept against the
new pin and read 19/26 with eight regressions filed (PR #876), and every one
of those was repaired and re-measured back to 26/26 and 27/27 (PRs #886, #893).

ENGINE WORK:

- **One slow call no longer stops the window sliding** (#683, PR #840; #839,
  PR #860). The read pass's prefetch and the sweep's each used one bounded
  channel as both the concurrency limit and the backpressure, so an answer
  that had already landed went on holding a slot until the consuming loop
  reached it, and a stalled call stopped the launcher outright. Each is now
  two bounds: an in-flight count the worker releases when its call returns,
  and a buffer of fetched-but-unconsumed answers the consumer releases.
  `TOFU_LIVE_READ_PARALLELISM` and `TOFU_LIVE_SWEEP_PARALLELISM` keep their
  names, defaults and refusals; the buffer follows the width. Both are `Refs`
  rather than `Closes`, because the share of wall clock is proven only
  against a fake: floci never throttles, so the emulator cannot produce the
  straggler.

- **A cache vouch belongs to the pass that saw it** (#745, PR #837).
  `CacheVouchSightings` was keyed by type and import identity and unioned
  across every pass. In a multi-region estate mirroring one client-chosen
  name into two regions, region B's sighting therefore vouched for an object
  deleted out of band in region A, and the `-refresh=false` plan reported the
  dead instance unchanged. Sightings now carry the provider configuration
  their pass listed through and are looked up under it, and the vouch pass
  skips a type no in-scope block declares.

- **A record-only composite identity binds, and one object can have two
  names** (#746, PR #851; #855, PR #877; #879, PR #892). The located fallback
  skipped every record with an empty `ImportID`, which is exactly what a
  wire-identity composite is written as, so an instance the estate had
  already recorded went unbound and the plan proposed a second copy of a live
  object. It now binds from the record's components, never a joined string.
  Measured against hashicorp/aws 6.59.0 the exposed population is 27 types,
  three of which reach the fallback, and none carries a sensitive identity
  attribute. Separately, a type whose wire identity is `family`+`revision`
  while its documented import string is a whole ARN was recorded only one
  way, so a replace's tombstone could never be matched against the destroyed
  object's lingering tag; `LocatedRecord.SecondaryID` now records both, read
  only to let a claimant leave a collision set.

- **A replace tombstones what it destroyed, and orphan recovery reads the
  record first** (#670, PR #849; #872, PR #883; #875, PR #891; #881, PR
  #890). Pruning a superseded claimant on "the record names a different
  object" could not tell a terminated tag shadow from a second genuinely live
  object wearing the address's marker. A replace now records the identity it
  overwrote in the same tombstone member a destroy already writes, bounded at
  eight per address, and a claimant is pruned only when it matches one. Three
  orphan-recovery defects the board sweep exposed are fixed alongside it: a
  declared parent answered only by the record store counted as unheld and
  withheld its untaggable children (#872), the parent-read legs ran ahead of
  the record store and minted a child's address from the live object's own
  name (#875), and an unserved-service type the provider cannot list was
  routed to the native leg and so never enumerated at all (#881).

- **`plan -out` and `apply <planfile>` are an approval gate** (#878, PR
  #889). Both were refused under live markers, so the shape a pipeline
  actually runs in (plan on the pull request, a human approves, apply exactly
  what was approved) had nothing to hold. Apply now reads the file for its
  change set and its estate and then drops it, plans live the ordinary way,
  and compares the two: address, action, the identity of the live object the
  change was computed against, and the planned values on both sides,
  canonically rendered, with unknowns excluded and sensitive values compared
  as a digest. A difference refuses by name, `The approved plan no longer
  matches the live system` (or the sibling `The approved plan belongs to a
  different estate`), and exits **3**, which is neither an ordinary failure
  nor `-detailed-exitcode`'s 2. Claim 15,
  `live/smoke/scenarios/apply-what-was-approved.sh`, proves it; its `BREAK=1`
  arm is inverted, because the risk here is a comparison that refuses every
  plan file rather than one that never fires.

FORK WORK:

- **The emulator is repinned** (#672, PRs #847 and #862; lex00/floci#190 and
  #191). floci's `CreateSubnet` accepted a CIDR conflicting with an existing
  subnet in the same VPC, which real EC2 refuses as `InvalidSubnet.Conflict`.
  `CreateSubnet` carries no idempotency token, so an SDK transport retry
  created a second live subnet, and that is `corpus-vpc-complete`'s 18-vs-19
  greenfield flake. floci gained the conflict check, `live/floci-image` moved
  to `sha256:a39185cc...`, and `live/floci-capabilities.json` was regenerated
  for the new digest. `plan-budget.json`, `cohort-acceptance.json` and
  `cohort-triage.json` are recorded as measured against the old pin rather
  than silently re-measured.

- **`internal/command/e2etest` now gates something** (#755, PRs #836 and
  #856). `TestStaticPlanVariables` was red on main: `unlock.go` called the
  live-mode guard before parsing variables, so the guard's own config load
  could not see a `-var` the backend depended on, while the other four
  guarded commands parse first. A four-day-old fork defect sat behind a
  package no tier ran, so per the maintainer's 2026-09-05 ruling the package
  joined the fast tier in both `.github/workflows/ci.yml` and the `justfile`,
  at a measured 42s and no `TF_ACC`.

- **A nightly that fails says why** (#496, PR #842). Every nightly gauntlet
  run since 08-21 computed real verdicts and then failed to open the verdicts
  pull request, with the reason at the bottom of a 300-line log. That step now
  runs under `continue-on-error` followed by one that emits a `::error`
  annotation naming the issue and the two likely causes, and `scripts/pickup.sh`
  prints the workflow's own state and the artifact's last measured date. The
  org-level Actions permission is still owed and the workflow stays disabled.

- **Published figures carry their provenance** (#679, PR #857). Eleven ranked
  site figures, `live/SURVEY.md`'s hand-typed provider-wide paragraph, and
  `live/COVERAGE.md`'s "Admitted" row and "Other providers" section were
  uncited, stale, or both. `forkdiff-gen`, `readiness-gen` and `survey-gen`
  grew build stamps, every remaining figure got a commit or a "Stale" stamp,
  and `TestSiteContentMeasuredFiguresCarryProvenance` fails a number followed
  by a unit word with no sha, no "Stale" and no anchored link anywhere in its
  heading section.

- **The terralith ceiling table is re-measured** (#708, PR #841; #838, PR
  #866). The bench's fixture loader stopped on any module call, so it could
  not run at all against a `terralith-gen` that has emitted a module-nested
  bucket since #574; it now resolves a local module source the way
  `check.LoadOverlay` does. All six tiers then ran against the new pin: 79 to
  5925 resources, 113 to 7697 API calls, apply settling to about 0.28s per
  resource from scale=4 on. Peak memory is the one finding that changed shape:
  the old flat 225-300MB band is real, gradual, sub-linear growth, 1.50x for
  the harness and 1.59x for floci across a 75x range of resource counts.

- **The record store's sentinel is not a record** (#861, PR #865).
  `.store-sentinel` sits under every record store's key namespace and was
  swept up by every crossing script's `find`, so every record-file assertion
  read one file too many and `corpus-security-group-complete` could not reach
  `day2_replace` at all. A shared `gauntlet_record_count` helper spells the
  name once, 24 scripts and 29 call sites route through it, and
  `TestNoScriptCopiesTheSentinelBlindFind` bans the raw pattern. That guard is
  what found `corpus-mastino-dns`, which `grep -r` had been skipping as binary.

- **Prose held against code, and denominators against their artifacts**
  (#658, PR #844; #843, PR #859; #853, PR #884). Five sites stated a rule the
  code does not enforce or named a remedy that does nothing: the child-module
  diagnostic refused a `count.index` read the analyzer admits, two projection
  refusals named a `record_store` block implied since #364, a doc comment
  cited a file that does not exist, and `live/GAUNTLET.md`'s and
  `iamref-gen`'s hand-typed totals had drifted from their own artifacts.
  reach.md's "17 of 180 services" divided by a population including 17
  services never checked; a new `checked-count` shortcode field renders 17 of
  157 out of the same filtered slice the named/unnamed split already uses.
  `live/COVERAGE.md`'s #427 breakdown summed to 77 against a 76-member bucket.
  Two pages that led with a withdrawn figure before stating the current one
  were reordered (PRs #798, #800), and claim 14
  (`plan-cost-tracks-the-estate`) was published: the scenario was fully built,
  unlisted, and carrying a header number that collides with claim 10 (PR
  #802).

## choudoufu v0.12.0 (2026-09-04)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.12.0.json`](live/history/v0.12.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.11.0.json live/history/v0.12.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none

The board was not re-measured against this release's engine changes;
the snapshot carries forward the last run's verdicts.

ENGINE WORK:

- **`live-ls`** (#789): a new verb, an inventory read for what an estate
  holds under live markers -- no plan, no apply, just a listing.
- **`live-check -json`** (#790) and **`live-plan -json`** (#788): both
  offline/diagnostic commands gain a machine-readable document (the
  declared roster and cross-estate references for check, the
  bound/omissions/unowned breakdown for plan) beside their existing
  human-readable report.
- **`live-mv -json`** (#791): the move as one JSON document -- the live
  resource, the address and marker on each side, the followers that move
  without a write of their own, and `found_by` as the admission path's own
  `LIST` or `IDENTITY`. Printed on a refusal as well as a success, with the
  refusal's stable code beside its prose, so a preview or a receipt reader
  has one parse target rather than a reconstruction of the human report's
  rows. (Recorded here after the release: it shipped in `e4e897de8c`,
  `ce79fbf43b`, `7072d2cab3` and `dc3e48487c` and this section named the
  other three of the four.)

FORK WORK:

- **The example moves to `examples/live-mv-workbench`**, named for the tool
  it is becoming: a phased live-mv workflow with the terralith as its demo
  seed. The page is `workbench.py`; the package stays `tlmig` for now.
  Paths in the v0.11.0 entry below are as shipped.

- **A live, watchable demo** (`demo.py`, PR #796): a single-screen page and
  a two-container compose stack (`just up`) that splits the terralith by
  retagging against a pinned floci, live, with no credentials and nothing
  to clean up. Picked up from an in-progress handoff and taken through a
  full watched run: the container now defaults to the pinned choudoufu
  release rather than always building from source (`just up source` opts
  into a source build), receipt stops burning its full two-minute
  CloudTrail-lag budget against an emulator that never logs it, and a run
  of UX fixes made from actually watching it -- a pulsing "working"
  indicator and a live elapsed-seconds counter, a ghosted preview of the
  planned split before Move makes it real, a payoff line for every phase
  (four of eight had none), a warning before Move's second, undocumented
  act, and a real scene for the read-only receipt phase instead of a
  static, unmoving map. `.claude/skills/live-mv-demo/SKILL.md` and updated
  docs (the example's README and its docs-site page, whose CLI examples
  had drifted onto verb names the CLI no longer answers to) point at it.

## choudoufu v0.11.0 (2026-09-03)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.11.0.json`](live/history/v0.11.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.10.1.json live/history/v0.11.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none

The engine is unchanged since v0.10.1. This release adds the
terralith-migration example; the board was last measured at
`bb45512c9b` (2026-08-31) and was not re-run.

FORK WORK:

- **The terralith-migration example** (PR #770): `examples/terralith-migration`,
  a uv project whose package `tlmig` runs the blog's decomposition story
  against a real account, nine phases behind one command
  (`uv run tlmig <phase> --run <id>`, or `all`): `preflight`, `setup`,
  `slow-plan`, `decompose`, `fast-plan`, `carve`, `guard`, `receipt`,
  `teardown`, plus `status` and `reset`. The story is a monolith one
  estate owns; the slow plan that refreshes all of it; the decomposition
  that retags each team's resources into its own estate with
  `live-mv -from-estate`, no state surgery; the fast plan of one estate
  served from cache; a team dissolving, its role carved into another; and
  a governance guard proving the carve left nothing behind. Every phase is
  a standalone beat that reads its inputs from the run directory, so the
  notebook can run them one cell at a time and a rehearsal can run them
  in sequence.

- **Fenced execution** (`tlmig/guard.py`). Every command the example runs
  goes through one place: preflight asserts the caller's account and the
  pinned binary before anything is touched; a destructive `choudoufu`
  call must run inside the run's own tree and a raw `aws` delete must name
  a resource carrying the run's prefix; a human confirms every
  destructive call unless `--auto`. The fences decide what can be
  destroyed, and the confirmation is only the last stop. Teardown works
  from the manifest setup wrote and refuses to call the run clean while
  anything carrying the run's prefix or estate tags remains.

- **The event feed and the receipt** (`tlmig/events.py`, `tlmig/receipt.py`,
  `tlmig/measure.py`, `tlmig/govern.py`). Every command, phase, inventory
  read, measurement, fact and verdict lands in `runs/<id>/events.jsonl`,
  append-only, with captured output filed beside it. Plan cost is measured
  live under `TF_LOG=debug` by counting provider requests and state-cache
  hits, and shown beside the claim smoke's reproducible receipt as a
  separately labelled panel, never dressed up as the same measurement. The
  payoff beat settles the tagging index before it measures the fast plan,
  and a repeated measurement no longer double-counts, because the log it
  counts is unlinked before each plan (PR #772). The governance guard
  reads the moved role's tags, inline policies and attachments through the
  plain CLI and grades both estates' plans by their text.

- **The stage and the renderer** (`migration.py`, `tlmig/stage.py`,
  `tlmig/viz.py`). The marimo notebook is the stage
  (`uv run --extra viz marimo run migration.py`): a cell per phase carries
  the beat's narration and a button that runs
  `python -m tlmig.cli <phase> --run <id> --auto` as a background
  subprocess, one phase at a time, with the phase's own ledger rows and
  its picture as the phase left it; a live picture at the top follows
  `events.jsonl` on a timer. Replay mode plays a recorded run with no
  account. The renderer, stdlib only, draws a run directory as one
  picture: a phase strip, an estate-ownership map with every resource as
  a cell keyed by ARN and coloured by the estate its live `tofu-estate`
  tag names, untaggable children coloured by their parent role's tag, a
  ledger of every command and the platform's answer, and the plan-cost
  bars beside the receipt. Two recorded runs ship under `tests/fixtures`,
  one a synthetic walk of every phase and one written by the real
  emitters.

- **The pin.** The example pins `CHOUDOUFU_VERSION` to the release its
  numbers were measured against and refuses a drifted binary at
  preflight. A pinned release that is not cached is fetched the way the
  smoke harness fetches it, and `CHOUDOUFU_VERSION=local` builds the
  checkout's own binary, stamped with its git describe, when the release
  lags the engine.

## choudoufu v0.10.1 (2026-09-03)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.10.1.json`](live/history/v0.10.1.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.10.0.json live/history/v0.10.1.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none

The board was last measured at `bb45512c9b` (2026-08-31) and was not
re-run for this release; the fix below is proven by its own unit tests,
by the two claim smokes whose subject it touches, and by a binary rerun
of the plan that showed the defect.

FORK WORK:

- **A declared inline policy is no longer reported as a removal** (PR
  #768). Every plan of an estate with a declared `aws_iam_role_policy`
  printed `[WILL BE DESTROYED]` for that policy in the parent-read
  section under a `No changes.` summary, with a `[SUPERSEDED]` entry at
  an address minted from the policy's name. Moved or not, `-refresh=false`
  or not. The parent-list leg keyed its declared set on
  `Resolution.ImportID`, which the schema-aware resolver leaves empty on
  purpose for an identity-object-only type (several identity attributes,
  no documented separator): with the provider's identity schema in hand,
  which is every plan the command runs, `aws_iam_role_policy` is such a
  type, its identity lives in `IdentityValues`, and the declared set read
  as one empty string nothing could match. The three parent-read legs now
  key declared children by the same composed identity a list result's
  attributes compose to (`declaredChildImportIDs`), so the two sides agree
  by construction. The unit harness had never seen the shape because it
  resolves without schemas; the fake cloud can now serve a provider
  identity schema, and the new tests prove the plan's shape red then
  green with the stray policy still found.

## choudoufu v0.10.0 (2026-09-03)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.10.0.json`](live/history/v0.10.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.9.0.json live/history/v0.10.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none

The board was last measured at `bb45512c9b` (2026-08-31) and was not
re-run for this release; the engine changes below are proven by their own
claim smokes and unit tests, not by a fresh gauntlet pass.

FORK WORK:

- **A cross-estate move: `live-mv -from-estate`** (PR #760). The rename
  verb finds a resource by (estate, old address) and writes (estate, new
  address). With `-from-estate` it finds by (source estate, old address)
  and writes (this estate, new address), which may be the same address:
  the split `live/MARKERS.md` describes as a tag rewrite, performed
  through the same tags-only provider apply with the same refusals. It
  runs in the destination's configuration after the block moves there,
  one resource per call; the source's record for the resource stays
  behind. Refusals added: an invalid or same-as-destination source
  estate, a resource owned by a third estate, and a move that already
  ran.

- **The live tag decides** (maintainer ruling 2026-09-03; PRs #759, #760,
  #763). A parent whose live `tofu-estate` names another estate never
  anchors a child read for this one, whatever a left-behind record says.
  The parent-read legs record the tag the sweep saw and skip such a
  parent (#759, which also adds parent-list-recovered orphan recovery
  for inline IAM policies); the record-orphan leg reads that same map
  first and, for a parent whose tag was never read, skips the child
  unless something in the pass holds the parent (#760, #763). Found by
  the carve claim: after a role moved estates, the source's next plan
  proposed destroying the role's inline policy and attachments.

- **Claims 11, 12 and 13** (PRs #761, #760, #762; #764). Three more
  narrated smoke scenarios with BREAK controls proven to catch:
  `count-is-a-fungible-set` (a pool scales down by slot and rebuilds
  nothing; BREAK strips a slot and the run refuses by name),
  `carve-by-retag` (a stock terralith is adopted with one command, then
  carved into estates by tag writes, every side plans clean, and the
  six-resource team estate plans for 39 requests against the monolith's
  166; BREAK moves the blocks and skips the retag, and both sides show
  the two-ledger window), and `the-tag-is-the-boundary` (two roles fenced
  to halves of one estate by a condition on the ownership tag, denied by
  the platform when they reach across, and the carve itself refused for
  the role that may not make it; BREAK drops the condition and the
  denial vanishes). The smoke stack gains `FLOCI_IAM_ENFORCEMENT=true`,
  which a scenario exports before `stack_up` to turn the emulator's IAM
  enforcement on for its run, and a portable `sed_i` helper after the
  BSD-only form died on Linux. Claim 13 also carries a real-account
  receipt (PR #765): the same carve run in us-east-2 under two assumed
  roles, with all five `CreateTags` calls read back from CloudTrail event
  history, two of them `Client.UnauthorizedOperation` naming the role
  session and the instance, recorded on the claims page and in
  `live/smoke/evidence/the-tag-is-the-boundary.cloudtrail.json`.

- **The cache serves the whole estate** (#692 increment 3; PR #758).
  On `-refresh=false` every converged instance is served from the state
  cache, server-assigned needs-discovery types included, so one estate
  of a terralith plans without re-reading the cloud; claim 10 pins it,
  and its BREAK deletes a resource out of band and the plan must surface
  it rather than serve a gone object.

- **Count scale-down surplus rule pinned** (#756; PR #757): the highest
  slot orphans, whatever its address says.

- **Discovery splits verdicts from reports** (#751; PR #754), and the
  dead surface goes with it. **The model docs tell the whole truth**
  (#752; PR #753): the slot marker, the record store's four jobs, and a
  page for the disposable cache. The architecture review's three
  verified falsehoods are corrected in docs and comments (PR #749).

## choudoufu v0.9.0 (2026-09-02)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.9.0.json`](live/history/v0.9.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.8.0.json live/history/v0.9.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none

FORK WORK:

- **The claim smokes: nine runnable claims, and the docs lead with them**
  (#713, #727, #732; PRs #718-#726, #729-#731, #733, #735, #737, #739).
  Every promise the fork makes is now a narrated smoke scenario with a
  BREAK control proven to catch the corruption it guards against:
  no-silent-orphans, no-self-managed-locks, staleness-costs-reads,
  backend-sets-itself-up, recovery-is-a-rerun, roundtrip,
  identity-is-a-tag, stock-when-you-need-it, and unchanged-is-free (the
  last needs no Docker, no emulator, and no credentials). The docs site
  gains a claims page walking each one phase by phase with a
  paste-and-go agent prompt, and the smoke harness gains per-run
  isolation, scenario listing, and narration throughout. Building claim
  2 surfaced and fixed a gap: `force-unlock` now refuses with the true
  reason - there is no lock to force open.

- **Record-envelope vouching, and reads that actually vanish** (#692
  increment 2; PRs #734, #744). On the `-refresh=false` path,
  record-attested ownership may stand in for the per-instance tags read
  when existence and identity are proven by the same run's listing pass
  (maintainer ruling on #692), and the prefetch launcher now skips
  planning wire reads for cache-served instances - a hit used to leave
  its read in flight anyway. Measured on real AWS where the tagging API
  does not index IAM: `plan -refresh=false` fell from 13 requests and 0
  hits to 5 requests with all 3 instances served; the staleness smoke's
  own fixture fell from 45 requests to 33. An adversarial review of the
  new surface then made the vouch pass hermetic: its failures degrade
  to reading instead of aborting the plan, and none of its products can
  make a run's output depend on whether a cache file was present.

- **The reads toggle** (#732; PR #737). The live block accepts
  `reads = "selective"` (the default) or `"full"`, with
  `CHOUDOUFU_READS` as the per-run override: full makes every plan pay
  every read regardless of flags. The toggle prices the plan and never
  changes it - the unchanged-is-free smoke asserts the outputs are
  byte-identical under both policies. Default plans read fully either
  way; drift detection never depends on this setting.

- **Migration gets its end state, and the trap before it a breadcrumb**
  (#716; PR #741). The documented migration now ends by turning the
  live block on, after which the ordinary commands run the live backend
  - and a stock-mode plan that would create marker-stamped resources
  from an empty state warns, naming the estate and both readings
  (bootstrap: proceed; mid-migration: turn the block on). A warning and
  never a refusal, silent whenever the prior state holds any managed
  resource. Guard warnings now print BEFORE the apply acts, including
  under -auto-approve and saved plans.

- **Number identity components record, and their records match** (#671;
  PRs #742, #744). An identity component the resource block carries as
  a number - an ECS task definition's revision - no longer skips the
  instance's record silently (the terralith's 78-of-79), and the
  superseded-claimant, tombstone and deposed matchers now compare
  number attributes through the same canonical rendering the writer
  uses. Write-back's unrecordable branch says so out loud once per
  type, because silent and deliberate must never look the same.

- **Leaving is documented, and the guard that makes it deliberate**
  (#659; PR #740). migrate.md now carries the deliberate exit (the
  roundtrip: one file, one edit, stock strips the markers) beside the
  unmigrate guard's exact boundary and its `CHOUDOUFU_UNMIGRATE`
  override - an unmigrated estate never meets the guard, which is what
  keeps the stock-parity claim's measurement intact.

- **The doc site's prose passed its own linter** (PR #728). Every
  hand-written page linted with the `sentences` trope linter and
  reworked: 332 findings down to 195 with genuine tropes at zero, and
  every claim scenario's narration held to score ~0 since.

## choudoufu v0.8.0 (2026-09-01)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.8.0.json`](live/history/v0.8.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.7.0.json live/history/v0.8.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none

FORK WORK:

- **Fix: a fresh state cache no longer hides drift on default plans**
  (#712, PR #714). v0.6.0's cache hit rule substituted the per-instance
  read whenever the estate sweep vouched for an instance's marker, and
  the read is drift detection - an out-of-band attribute change on a
  verified instance was invisible while the cache was fresh. Affected:
  v0.6.0 and v0.7.0. Now a default plan reads every instance, restoring
  plan parity with stock's default, and only `-refresh=false` serves
  sweep-verified instances from the cache - the same trade stock's own
  flag names, made cheaper and safer here because the sweep verified
  existence and ownership moments earlier, where stock's flag verifies
  nothing. The unit guards gained the drift condition the equality
  guard could not see, red-proved from the failure itself.
- The user-path smoke test passes end to end again (#712, PR #714).
  `just demo` had been failing at its foreign-resource step since the
  account-inventory question became opt-in (#604), and - with nothing
  in CI running it - every later step was unreachable, which is how the
  drift regression above shipped twice. The harness now tests the #604
  narrowing both ways, asserts the cache half of the #685 ruling
  (written by plain apply, deleting it changes nothing), and its lint
  tables carry all 33 fixtures. Reviving it is what caught the fix
  above; making it un-rottable is #713, the versioned docker-compose
  smoke stack.

## choudoufu v0.7.0 (2026-09-01)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.7.0.json`](live/history/v0.7.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.6.0.json live/history/v0.7.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none

The board did not move; this release is the repository telling the truth
about itself. No resource-facing behavior changed.

FORK WORK:

- The stale-state ruling is pinned where it cannot drift (PR #701).
  HANDOFF's foundation section opens with the maintainer's ruling - the
  cache is never consulted for ownership, live wins any disagreement,
  losing it costs a slower run and nothing else - and
  `live/stale_state_ruling_test.go` fails if the lines are ever edited
  away.
- The prose-authority mechanism is dissolved (PR #701). The rulings/
  directory (previously rfc/, renamed once and regrown within two days)
  is gone: every decision document was re-homed verbatim onto the
  tracker issue its own header names, all 126 code and doc citations now
  name the issue, guard or fixture that holds the decision, and
  `live/decision_authority_guard_test.go` refuses a tracked rfc/,
  rulings/ or decisions/ directory, any dated decision-document
  citation, and any rfc/* or rulings/* branch. Upstream's website/ tree
  (448 files, never published by this fork) went with it.
- The language layer speaks v0.6.0's present tense (PR #701). The eleven
  live-mode refusal texts and meta_backend's diagnostic now refuse for
  the true reason - these commands operate on an AUTHORITATIVE state
  file, which a live block deliberately does not have - instead of
  claiming no file exists while the cache sits in the data dir. The
  refusals themselves are unchanged. storage.md becomes the first
  user-facing page to document the default cache: the file name, the
  `CHOUDOUFU_STATE_CACHE` override, and the `off` switch.
- The against-a-real-service test tier gates something (PR #704, #691).
  `floci-tier.yml` runs `make test-floci` nightly with no `|| true`; the
  recipe's scope now covers the seven gated files under tools/ it
  silently missed; and `live/floci_tier_gate_test.go` derives the gated
  roster from `flocitest.Gate` call sites, failing when a gated package
  escapes the recipe or the workflow disappears. The staterecord
  conformance run that would have caught v0.6.0's silent-List defect
  before it shipped is in that tier.

## choudoufu v0.6.0 (2026-09-01)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.6.0.json`](live/history/v0.6.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.5.0.json live/history/v0.6.0.json`):

- Core estates: 26/26 clear -> 26/26 clear (0)
- All estates: 27/27 clear -> 27/27 clear (0)
- Newly cleared: none
- Regressed: none

The board did not move because this release changes what runs underneath
it: every row's evidence predates the cache default below and stands at
the commit its own `last_run` records. The next sweep re-measures with
the cache on.

FORK WORK:

- The state file is back, as a cache (#685, PR #705). The maintainer's
  ruling - the cache is never consulted for ownership, live wins any
  disagreement, losing it costs a slower run and nothing else - is pinned
  by `live/stale_state_ruling_test.go`, and the cache now writes by
  default to `choudoufu-cache.tfstate` under the data dir (`.terraform`,
  or `TF_DATA_DIR`), the directory every OpenTofu gitignore already
  covers. `CHOUDOUFU_STATE_CACHE` overrides the path; the literal value
  `off` disables persistence. A plan serves an instance from the cache
  only when the estate sweep vouched for its marker in the same run.
- The guard that keeps the ruling true (PR #706):
  `TestCacheConditionsPlanIdentically` proves a fresh cache, a stale
  cache claiming the world is empty, and no cache at all plan
  byte-identically, with a built-in negative control that fails the test
  itself if the comparison goes vacuous.
- Record-store reliability, from a real failure (#688, #689, #693; PRs
  #702, #703). A leading-slash key was accepted then handled three
  different ways across the local, SSM and S3 stores - writes succeeded
  while List returned empty, which read as an empty estate and surfaced
  as a plan proposing to re-create live resources. Keys are refused
  loudly at validation now, conformance pins the contract across all
  three stores, and every store provisions a sentinel at construction
  and reads it back through List, so a store whose List is broken
  refuses the run instead of shaping the plan.
- Sweep vouching and IAM visibility (#692, PR #709). A sighting of a
  live object carrying a declared address's marker now vouches that
  instance for the cache instead of being discarded; IAM routes through
  the native sweep leg (the tagging API does not index IAM, probed
  against real AWS), which also closes a real hole: a second marked
  object carrying a declared IAM address was previously invisible to
  every leg. `Request.CacheVouchTypes` lists cache-candidate types once
  per run so their sightings reach the classifiers.
- Real-AWS wall-clock work (#654, #666, #683, PRs #676-#687): the
  plan-side throttle analyzer, choudoufu's own client request logging in
  the provider's wording, the scale-10 timeline, and the withdrawal of
  every earlier wall-clock ratio that compared a cached stock plan
  against an uncached choudoufu one (PR #684) - superseded by v0.5.0's
  like-for-like call-count figures.
- Cleanup (#694, #700; PRs #694, #707): three orphan tools and the
  artifact nothing read are gone; one `just demo-run <name>` recipe
  replaces 54 hand-cloned demo recipes, with every retired recipe's
  comment moved into its estate's own `run.sh` (line-level audit, zero
  lost lines).

## choudoufu v0.5.0 (2026-08-31)

Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.5.0.json`](live/history/v0.5.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.4.0.json live/history/v0.5.0.json`):

- Core estates: 25/25 clear -> 26/26 clear (+1)
- All estates: 26/26 clear -> 27/27 clear (+1)
- Newly cleared: none. Both sets were already whole at v0.4.0; the +1 is `terralith-scale`, a new core estate that clears on entry.
- Regressed: none
- Emulator repinned from `ghcr.io/lex00/floci@sha256:1c6450b8fe3618fca892ba5c2847f65e8d5ac29fe07f6eb497487b708ca85844` to `ghcr.io/lex00/floci@sha256:c55d74e13e96c8b132056677337dba0084bb0b427cb039be2dbf9a8b7efc0948`

PERFORMANCE:

A steady-state `choudoufu plan` on an adopted estate now costs what a stock plan costs, to within a handful of API calls, and issues them with the same concurrency. Measured on real AWS at 745 resources: 1399 calls against stock's 1392. Five changes, each measured with call counts held constant so the gain is overlap rather than doing less work:

- The estate-wide sweep no longer enumerates the whole admission table on an ordinary plan. It narrows to types the estate has evidence of, and takes the full universe when there is no record store, when the store will not list, or when its listing is empty - so a fresh or mid-migration estate still pays in full. `-adoption-only` and `TOFU_LIVE_COLLECT_UNCLAIMED` turn it back on.
- The read pass, the sweep's list calls, and `live-import`'s stamping all run concurrently, bounded by `TOFU_LIVE_READ_PARALLELISM`, `TOFU_LIVE_SWEEP_PARALLELISM` and `live-import -parallelism`, each defaulting to stock's 10.
- The record store is read once per run instead of per instance. A scale-1 plan made 377 round trips; it now makes one.
- A migrated estate's reads were still serialised after all of the above, because the record-first path intercepted them before the concurrent phase began. Provider requests now overlap ten-wide where they previously went one at a time.

BUG FIXES:

- A stateful plan on a migrated estate proposed removing every marker, and applying it silently un-migrated the estate. That plan is now refused, with `CHOUDOUFU_UNMIGRATE=<estate>` for a deliberate revert.
- A failed import proposed creating a duplicate of a live resource the run had listed alive seconds earlier. It now refuses when the provider's own enumeration saw the object, and still proposes the rebuild when only the tag index did.
- A `count.index` identity inside a module expanded with `for_each` was refused although stock plans it and the rendered names are distinct.
- A declared address refused after a replace because the destroyed object's tags stayed readable; the fix for that then pruned the deposed object a crash recovery needed.
- `aws_customer_gateway` was misclassified as not listable, so scaling a count down proposed no destroy at all.
- `live-plan` and `plan` under a live block had two separate refusal lists that had already drifted apart on `-destroy`, and the help text described neither.

DOCUMENTATION:

- Twenty-one claims on the compatibility reference were checked against source and twenty were stale, every one understating what the tool accepts - `for_each` keys containing `.` or `:`, identity arguments reading data sources, module outputs or functions, `count` on a module call, provisioners, `random_*` and `tls_*`, `local_file`, provider aliasing, and `live-import`'s module traversal. Two tests now hold that page to the constants and the linter.
- The record store's contents are stated plainly: it may hold any value the state file would have held, including secrets, unless `strict { secrets = "refuse" }` is set. `values.md` and its diagram said the opposite.
- The marker specification called a count-expanded module address "spec-only" while this fork writes it. A pin now holds that claim across all four pages that make it.
- Design records moved to `rulings/`, and the inherited upstream RFC directory and its process documents are gone.

## choudoufu v0.4.0 (2026-08-26)

[Release, notes and binaries](https://github.com/INTENTIUS/choudoufu/releases/tag/v0.4.0). Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.4.0.json`](live/history/v0.4.0.json).

BOARD MOVEMENT (from `go run ./tools/gauntlet notes live/history/v0.3.0.json live/history/v0.4.0.json`):

- Core estates: 20/25 clear -> 25/25 clear (+5)
- All estates: 21/26 clear -> 26/26 clear (+5)
- Newly cleared: `corpus-alb-complete`, `corpus-autoscaling-complete`, `corpus-ecs-fargate`, `corpus-eks-basic`, `corpus-rds-complete-postgres`
- Regressed: none
- Emulator repinned from `ghcr.io/lex00/floci@sha256:a9dc5342c8f1ade656cd1c0cbd258dcadffda953fd1e33ecd345f1217085c79d` to `ghcr.io/lex00/floci@sha256:1c6450b8fe3618fca892ba5c2847f65e8d5ac29fe07f6eb497487b708ca85844`

ENHANCEMENTS:

- Four gauntlet crossing scripts (the security-group lookup in `corpus-autoscaling-complete`, the instance lookup in `corpus-sumaform-aws`, and the EIP lookups in `corpus-ec2-instance-complete` and `corpus-xancloud-iac`) no longer trust an AWS CLI server-side filter that floci's emulator silently ignores and pick the first result back. Each now lists candidates unfiltered where the filter cannot be trusted, matches the distinguishing attribute exactly on the client side, and fails loudly with the full candidate list if it finds zero or more than one match, instead of guessing.

BUG FIXES:

- `choudoufu live-mv` now moves the renamed resource's own record in the local record store on every rename, not only when the rename also crosses a module boundary. A same-module rename (for example, renaming `aws_sqs_queue.this` to `aws_sqs_queue.this_renamed` with no module step differing) previously left that resource's record filed under its old address forever, even though the live marker itself was rewritten correctly.
- The gauntlet runner now warns, instead of staying silent, when a crossing script speaks its protocol line but dies before reporting a single stage result. Previously the estate's entire prior stage row - including a full pass - was silently carried forward untouched and re-stamped with the new run's commit and exit code, so a genuine failure could be indistinguishable from an unrelated pass; a new test now asserts that a nonzero exit code always leaves visible evidence in the stage table.
- The public progress page and its homepage summary no longer claim a single "measured at commit X" instant for the whole board of estates. No procedure ever produced that fact honestly, since one gauntlet run measures a single estate, not the whole board, and rendering never advanced it either; they now show the pinned emulator image every estate ran against and the true range of each estate's own last-run dates instead.

## choudoufu v0.3.0 (2026-08-24)

[Release, notes and binaries](https://github.com/INTENTIUS/choudoufu/releases/tag/v0.3.0). Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). Board snapshot: [`live/history/v0.3.0.json`](live/history/v0.3.0.json), taken at commit `9520a21de6` against emulator `ghcr.io/lex00/floci@sha256:a9dc5342c8f1ade656cd1c0cbd258dcadffda953fd1e33ecd345f1217085c79d`. There is no `v0.2.0.json` to diff it against, so the board figures below are the release's own, not a generated delta: 20 of 25 core estates clear, 21 of 26 overall, up from 16 of 24 core at v0.2.0's close.

ENHANCEMENTS:

- Record-primary identity (#364). Every managed instance now has one record - a single per-instance envelope holding identity, the arguments the provider never echoes back, sensitivity, provisioner taint and the managing provider - written by `live-import` and by every apply, and read first on the next plan, verified against the ownership marker, with a stale record falling back loudly rather than binding wrong. `terraform { live {} }` alone implies a local record store, the way stock implies local state.
- Schema-first identity (#387). Where the provider's own resource identity schema reproduces a hand-ratified table row (134 of 161 rows with a schema at aws 6.59.0), the schema wins at runtime; `live/rowgen-convergence.json` carries the measurement (retired in #695; the measurement is `live/schema-precedence.json` now).
- The plan-node seam (#388), experimental and off by default. Behind `CHOUDOUFU_NODE_RESOLVE=1`, identity is resolved during the plan walk - record, then marker index, then the identity table over the instance's real evaluated values - which resolves configuration shapes the static pass must refuse.
- Strict toggles (#365). `strict { secrets }` governs `aws_iam_access_key` and `aws_iot_certificate` (stored by default, the way stock stores them; refused under the toggle), and the new `strict { no_source_create }` picks refuse-or-create for an instance with no record, no marker and no derivable identity (default: refuse).
- Day-2 rename evidence (#357). The `day2_rename` stage passes on two estates: a `moved` block and `choudoufu live-mv` both rename with zero churn, the marker rewritten in place, stock's plan as the oracle.
- `choudoufu live-plan` now prints an unobtrusive discovery progress heartbeat to stderr - "discovering: N types scanned, M live resources found" - while it sweeps a large estate, instead of going silent for the whole scan. It never appears on stdout, so it cannot land in anything a script reads from the command.
- Tagged releases now also publish Windows binaries (amd64 and arm64), as `.zip` archives alongside the existing macOS/Linux `.tar.gz` ones.
- The `overlong-address` lint refusal now reports the exact split between a resource's module path and its own address, plus concrete remedies (shorter module names, flattening a level of nesting, a shorter label or `for_each` key, or `choudoufu live-mv`), instead of only the total character count.
- The pinned floci image is now built from the fork's own `main`, adding EC2 launch-template/metadata, autoscaling-policy, CloudWatch-alarm, SSM public-AMI-parameter and RDS fixes.

## choudoufu v0.2.0 (2026-08-12)

[Release, notes and binaries](https://github.com/INTENTIUS/choudoufu/releases/tag/v0.2.0). Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). No board snapshot: the gauntlet did not exist yet. macOS and Linux binaries, amd64 and arm64.

UPGRADE NOTES:

- The Go module path is now `github.com/intentius/choudoufu`, not `github.com/opentofu/opentofu`, and the fork's own tree moved from its original top-level directory and the matching `internal/` package (both named for the mode's first name) to `internal/live` and `live/`. Every path and import in this repository and in the docs moved with it; `tools/rename-phase/rename.sh`, in git history at `492490cc2`, records the transformation.

ENHANCEMENTS:

- Release binaries embed the tag they were built at, so `choudoufu version` names the fork release and the upstream OpenTofu version it is built on.
- The admitted AWS type list grew over four batches (#19): KMS keys and aliases, Route 53 zones and records, the four S3 bucket children, CloudWatch metric alarms, IAM role policies, SNS topics, and the ELBv2 chain with the account-derived pair that goes with it. One place counts the admitted types and a test holds it there, instead of a number repeated across pages.
- The identity table is checked against the provider's own served identity schemas, and the AWS admission survey is generated from those schemas rather than hand-maintained.
- A docs site, a logo, and an install path that points at the release binaries.

## choudoufu v0.1.0 (2026-08-12)

[Release and binaries](https://github.com/INTENTIUS/choudoufu/releases/tag/v0.1.0). Built on OpenTofu 1.13.0-dev (upstream main `03743ce6e8`). The first tagged build of the fork; macOS and Linux, amd64 and arm64. Its GitHub release carries no notes, so this entry is written from the tree at the tag.

UPGRADE NOTES:

- The built binary in this fork is named `choudoufu`, not `tofu`. Build with `go build ./cmd/choudoufu`; every command's help and usage text names the binary accordingly.

EXPERIMENTS:

- **Live resource markers** - fork-only, experimental: no state file, backend, or lock; prior state is rebuilt from the live system each run via ownership tags (tofu-estate/tofu-address/tofu-slot). Opt in with a `live` block; new `choudoufu live-plan` and `choudoufu live-mv` commands, EXPERIMENTAL in their help. At v0.1.0 this covered AWS only, 16 types, and the root module only; the admitted list and the module shapes have grown in every release since. The current limits are [`live/LIMITATIONS.md`](live/LIMITATIONS.md); the marker format is [`live/MARKERS.md`](live/MARKERS.md); the [documentation site](https://intentius.io/choudoufu/docs/) is the narrative version. (Through v0.4.0 this entry used the mode's first name and pointed at a docs page under that name that has never existed under either name.)
- Unowned live resources are rendered as their own section of the plan, rather than being invisible.
- The marker lint refusals shipped with the release: the 256-character marker address cap, receipt hash-only values and secrets discipline, and the unadmitted-type rule.

# OpenTofu

Everything below this line is upstream OpenTofu's changelog for the version this fork is built on. Fork changes are recorded in the choudoufu section above.

The v1.14.x release series is supported until **February 1 2028**.

## 1.14.0 (Unreleased)

UPGRADE NOTES:

- We are no longer producing official builds for 32-bit CPU architectures (`*_386` and `*_arm` platforms). ([#4530](https://github.com/opentofu/opentofu/pull/4530))

    If you are currently relying on our official releases of OpenTofu on one of these platforms then you will need to migrate to running OpenTofu on a 64-bit CPU architecture (`*_amd64` or `*_arm64` platforms) before upgrading from OpenTofu v1.13.

    Third parties may continue to offer their own OpenTofu builds targeting platforms that we don't officially support. This only affects the official packages published directly by the OpenTofu project in this repository's release artifacts.

- `provider_meta` blocks in `terraform` blocks are now just silently ignored by OpenTofu, behaving as if they were not declared at all. ([#4600](https://github.com/opentofu/opentofu/pull/4600))

ENHANCEMENTS:

- `tofu plan` no longer prints iterative warnings for multiple resources but instead it shows one warning with all of the affected resources. ([#4201](https://github.com/opentofu/opentofu/issues/4201))
- For provider installation, registry and network mirror sources can now optionally forward authentication credentials to the package download URL if the server explicitly opts in. Previously the package download requests were always made without any credentials. ([#4584](https://github.com/opentofu/opentofu/issues/4584))
- `mock_provider` now supports the `source` argument that can get a file or directory with specific provider overrides ([#4532](https://github.com/opentofu/opentofu/pull/4532))
- `tofu test` now supports the `error_message` as optional in `assert` blocks ([#4642](https://github.com/opentofu/opentofu/pull/4642))
- Module outputs now support specifying their type. ([#4645](https://github.com/opentofu/opentofu/pull/4645))
- The `tofu` cli will now read `*.tfrc` file to load its configuration from system standard directories. ([#4624](https://github.com/opentofu/opentofu/pull/4624))
- `override_data`/`override_resource` blocks may override non-computed fields in tofu test. ([#4777](https://github.com/opentofu/opentofu/pull/4777))
- `tofu version` now includes the list of modules and their versions. ([#3270](https://github.com/opentofu/opentofu/issues/3270))

BUG FIXES:

- `tofu fmt`: Fixed wrong resolution of paths when the working directory is a symlink; output now shows absolute file paths instead of giving error `Invalid file or directory path`. ([#3879](https://github.com/opentofu/opentofu/issues/3879))
- OpenTelemetry tracing support now honors the standard OpenTelemetry environment variable `OTEL_RESOURCE_ATTRIBUTES` for specifying arbitrary additional resource attribute values to be added to traces. Previously we only supported `OTEL_SERVICE_NAME` for overriding the `service.name` attribute. ([#4621](https://github.com/opentofu/opentofu/issues/4621))

## Previous Releases

For information on prior major and minor releases, refer to their changelogs:

- [v1.13](https://github.com/opentofu/opentofu/blob/v1.13/CHANGELOG.md)
- [v1.12](https://github.com/opentofu/opentofu/blob/v1.12/CHANGELOG.md)
- [v1.11](https://github.com/opentofu/opentofu/blob/v1.11/CHANGELOG.md)
- [v1.10](https://github.com/opentofu/opentofu/blob/v1.10/CHANGELOG.md)
- [v1.9](https://github.com/opentofu/opentofu/blob/v1.9/CHANGELOG.md)
- [v1.8](https://github.com/opentofu/opentofu/blob/v1.8/CHANGELOG.md)
- [v1.7](https://github.com/opentofu/opentofu/blob/v1.7/CHANGELOG.md)
- [v1.6](https://github.com/opentofu/opentofu/blob/v1.6/CHANGELOG.md)
