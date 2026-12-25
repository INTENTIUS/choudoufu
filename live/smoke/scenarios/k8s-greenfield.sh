# k8s-greenfield
# CLAIM 7 (kubernetes) - Identity is a tag you can read, move and carve by. ~2 min.
#
# This proof: The marker is a label on a real cluster, with the block
# address in an annotation beside it: both ride the create, any kubectl
# reads them back, live-ls lists the estate by the label alone, the
# annotation binds an object whose name is read at plan time, a stripped
# label takes the object out of the estate and the next plan refuses it by
# name, and the estate lives its whole life without a state file.
#
# The first Kubernetes claim (#1061, under #1016's ruling of an estate-only
# label; #1057's harness made it a demo first). The marker is ONE label,
# tofu-estate, in metadata.labels; group, kind, namespace and name are the
# join key back to configuration. The block address rides beside it in the
# annotation choudoufu.intentius.io/tofu-address (#1639, #1605's ruling),
# which step 2 reads back, and step 6 shows it binding: a block whose name
# is read at plan time applies, and replans empty because the sweep binds
# the object by its annotation (#1640, #1641). BREAK_ANNOTATION=1 strips
# the annotation there and requires the replan to refuse the block by name.
# Step 3 (#1081) is the inventory: live-ls learns the substrate from the
# provider block and lists the estate the way the sweep does, one
# label-selected list per kind, each object joined back to its block on
# the kind and the natural key. BREAK=1 strips the label with kubectl and
# requires both the listing to lose the object and the replan to refuse it
# by name, which proves the inventory and the empty-replan assertions are
# real and the label is what both read. The refusal rather than a repair is
# #1108: an unlabelled object is nobody's, exactly as a stripped
# tofu-estate tag makes an AWS resource nobody's, and adoption is a write
# an operator makes.

SMOKE_WORK="$SMOKE_WORKROOT/k8s-greenfield"
mkdir -p "$SMOKE_WORK"; export SMOKE_WORK
cp -R "$ROOT/live/e2e/estate-k8s/." "$SMOKE_WORK/"

cluster_up

step "1. a Kubernetes estate, one plain apply"
explain \
  "The configuration has a live block, a Kubernetes provider, and nothing" \
  "else - no AWS provider, no backend, nothing pre-created. Four objects:" \
  "a namespace, a ConfigMap, a ServiceAccount and a Service. The cluster is" \
  "a real API server (kind), not an emulator. Stock OpenTofu would write" \
  "an authoritative terraform.tfstate here; choudoufu writes the" \
  "local state file under .terraform/."
cmd "choudoufu init && choudoufu apply -auto-approve"
logged k8s-greenfield-init "k8s-greenfield" "init failed" -- in_dir "$SMOKE_WORK" chdf init -input=false -no-color
APPLY_OUT="$(cd "$SMOKE_WORK" && chdf apply -auto-approve -input=false -no-color 2>&1)" \
  || fail "k8s-greenfield" "apply failed: $APPLY_OUT"
grep -E 'Apply complete!' <<< "$APPLY_OUT" | evidence
grep -qE 'Apply complete! Resources: 4 added' <<< "$APPLY_OUT" \
  || fail "k8s-greenfield" "apply did not report 4 added: $APPLY_OUT"
[ ! -f "$SMOKE_WORK/terraform.tfstate" ] \
  || fail "k8s-greenfield" "a terraform.tfstate appeared - a live-block apply must never write an authoritative state file"
proof "a namespace, a ConfigMap, a ServiceAccount and a Service created, and no terraform.tfstate exists. Two of those types have no ratified identity row: they resolve through the object-metadata rule (#1064)."

step "2. the marker, read back with kubectl - no choudoufu in the loop"
explain \
  "If the ownership record really is on the object, any Kubernetes tool" \
  "can read it. This asks the API server for the ConfigMap's labels" \
  "directly. One label, tofu-estate, says which estate owns it. There is" \
  "no tofu-address label on purpose: an address is often not a legal" \
  "label value (#1016). The address rides beside the label in an" \
  "annotation, choudoufu.intentius.io/tofu-address, which has no such" \
  "limit (#1639); the label is the ownership marker and the fence."
cmd "kubectl get configmap app-config -n smoke-k8s -o jsonpath='{.metadata.labels}'"
CM_LABELS="$(kc get configmap app-config -n smoke-k8s -o jsonpath='{.metadata.labels}' 2>&1)" \
  || fail "k8s-greenfield" "kubectl could not read the ConfigMap: $CM_LABELS"
echo "$CM_LABELS" | evidence
grep -q '"tofu-estate":"smoke-k8s"' <<< "$CM_LABELS" \
  || fail "k8s-greenfield" "the ConfigMap carries no tofu-estate=smoke-k8s label: $CM_LABELS"
if grep -q 'tofu-address' <<< "$CM_LABELS"; then
  fail "k8s-greenfield" "the ConfigMap carries a tofu-address label; the Kubernetes marker is the estate alone (#1016)"
fi
cmd "kubectl get configmap app-config -n smoke-k8s -o jsonpath='{.metadata.annotations.choudoufu\.intentius\.io/tofu-address}'"
CM_ADDR="$(kc get configmap app-config -n smoke-k8s -o jsonpath='{.metadata.annotations.choudoufu\.intentius\.io/tofu-address}' 2>&1)" \
  || fail "k8s-greenfield" "kubectl could not read the ConfigMap's annotations: $CM_ADDR"
echo "choudoufu.intentius.io/tofu-address: $CM_ADDR" | evidence
[ "$CM_ADDR" = "kubernetes_config_map.app" ] \
  || fail "k8s-greenfield" "the ConfigMap's address annotation reads '$CM_ADDR', want kubernetes_config_map.app (#1639)"
NS_ADDR="$(kc get namespace smoke-k8s -o jsonpath='{.metadata.annotations.choudoufu\.intentius\.io/tofu-address}' 2>&1)"
[ "$NS_ADDR" = "kubernetes_namespace.app" ] \
  || fail "k8s-greenfield" "the namespace's address annotation reads '$NS_ADDR', want kubernetes_namespace.app (#1639)"
NS_LABELS="$(kc get namespace smoke-k8s -o jsonpath='{.metadata.labels}' 2>&1)"
grep -q '"tofu-estate":"smoke-k8s"' <<< "$NS_LABELS" \
  || fail "k8s-greenfield" "the namespace carries no tofu-estate label: $NS_LABELS"
SA_LABELS="$(kc get serviceaccount app -n smoke-k8s -o jsonpath='{.metadata.labels}' 2>&1)"
grep -q '"tofu-estate":"smoke-k8s"' <<< "$SA_LABELS" \
  || fail "k8s-greenfield" "the service account, a type with no ratified row, carries no tofu-estate label: $SA_LABELS"
proof "the label and the address annotation rode the create call itself, on the ConfigMap and on the namespace. Any tool that can read a label can list this estate: kubectl get all -A -l tofu-estate=smoke-k8s."

# live_ls runs the inventory from the estate's directory and prints it, so
# each assertion below reads the same text a watcher sees.
live_ls() { ( cd "$SMOKE_WORK" && chdf live-ls -estate=smoke-k8s -no-color . 2>&1 ); }

step "3. the inventory - live-ls lists the estate by its label, read from the live system"
explain \
  "The AWS inventory is one tag-index call; the Kubernetes one is what the" \
  "sweep does - one cluster-wide, label-selected list per kind the cluster" \
  "serves. live-ls reads the provider block to learn which, builds the" \
  "client from it, and joins each object back to the block that declares" \
  "it on the kind and the natural key, because the object carries no" \
  "address. Four objects, all declared, is the answer; nothing was read" \
  "from a state file to produce it."
cmd "choudoufu live-ls -estate=smoke-k8s ."
LS_OUT="$(live_ls)" || fail "k8s-greenfield" "live-ls failed: $LS_OUT"
grep -E 'carry its marker|^kubernetes_|^  kind:|^  address:' <<< "$LS_OUT" | evidence
grep -q 'Estate "smoke-k8s": 4 resource(s) carry its marker' <<< "$LS_OUT" \
  || fail "k8s-greenfield" "live-ls did not list exactly the 4 objects the apply made: $LS_OUT"
for want in "ConfigMap (v1)|smoke-k8s/app-config" "Namespace (v1)|smoke-k8s" "ServiceAccount (v1)|smoke-k8s/app" "Service (v1)|smoke-k8s/app"; do
  kind="${want%%|*}"; key="${want##*|}"
  grep -qE "^kubernetes_[a-z_]+ +${key}\$" <<< "$LS_OUT" \
    || fail "k8s-greenfield" "live-ls did not list the natural key ${key}: $LS_OUT"
  grep -qF "  kind:    ${kind}" <<< "$LS_OUT" \
    || fail "k8s-greenfield" "live-ls did not list a ${kind}: $LS_OUT"
done
grep -q '  address: kubernetes_config_map.app  (declared)' <<< "$LS_OUT" \
  || fail "k8s-greenfield" "the ConfigMap was not joined back to kubernetes_config_map.app: $LS_OUT"
grep -q '  address: kubernetes_namespace.app  (declared)' <<< "$LS_OUT" \
  || fail "k8s-greenfield" "the namespace was not joined back to kubernetes_namespace.app: $LS_OUT"
if grep -q 'undeclared' <<< "$LS_OUT"; then
  fail "k8s-greenfield" "live-ls reports an undeclared object in an estate whose every object has a block: $LS_OUT"
fi
if grep -qiE 'Tagging index|IAM (role )?listing|Listing disabled' <<< "$LS_OUT"; then
  fail "k8s-greenfield" "live-ls tried the AWS listing against a configuration with no aws provider: $LS_OUT"
fi
proof "4 objects listed by kind and natural key, each joined to the block that declares it, from the cluster's own labels. No AWS call was attempted: the substrate came from the provider block."

if [ "${BREAK:-0}" = "1" ]; then
  step "BREAK control - strip the label; the listing must lose the object and the replan must refuse it by name"
  explain \
    "You asked for proof the assertions can fail. This removes the" \
    "tofu-estate label from the ConfigMap with kubectl, behind" \
    "choudoufu's back - the kind of edit a hostile or careless hand" \
    "would make. If live-ls still lists the ConfigMap, the inventory is" \
    "not reading the label; if the next plan is still empty, the marker" \
    "is not what the plan reads and this whole scenario is scenery." \
    "An object with no marker is nobody's (#1108), so it is refused by" \
    "name rather than relabelled. And because the API server would" \
    "answer the create of an existing namespace and name with 409, the" \
    "plan stops with an error instead of proposing that create (#1546)." \
    "Adoption is a write an operator makes."
  cmd "kubectl label configmap app-config -n smoke-k8s tofu-estate-"
  kc label configmap app-config -n smoke-k8s tofu-estate- >/dev/null || fail "k8s-greenfield" "BREAK: could not strip the label"
  cmd "choudoufu live-ls -estate=smoke-k8s ."
  BLS="$(live_ls || true)"
  grep -E 'carry its marker' <<< "$BLS" | evidence
  if grep -q 'smoke-k8s/app-config' <<< "$BLS"; then
    fail "k8s-greenfield" "BREAK: live-ls still lists the ConfigMap after its label was stripped - the inventory is not reading the label: $BLS"
  fi
  grep -q 'Estate "smoke-k8s": 3 resource(s) carry its marker' <<< "$BLS" \
    || fail "k8s-greenfield" "BREAK: live-ls should list the 3 objects that still carry the label: $BLS"
  BRC=0
  BOUT="$(cd "$SMOKE_WORK" && chdf plan -input=false -no-color 2>&1)" || BRC=$?
  printf '%s\n' "$BOUT" > "$SMOKE_WORKROOT/logs/k8s-greenfield-break.plan"
  BFLAT="$(tr '\n' ' ' <<< "$BOUT" | tr -s ' ')"
  if grep -q "No changes." <<< "$BOUT"; then
    fail "k8s-greenfield" "BREAK: the plan is still empty after the label was stripped - the marker is not what the plan reads"
  fi
  grep -E '^Error: |^Plan:' <<< "$BOUT" | head -2 | evidence
  echo "plan exit: $BRC" | evidence
  [ "$BRC" = "1" ] \
    || fail "k8s-greenfield" "BREAK: the plan exited $BRC, want 1: an unlabelled object holding the declared name must stop the plan (#1546) (full plan in $SMOKE_WORKROOT/logs/k8s-greenfield-break.plan)"
  grep -q 'Error: Unlabelled live object holds the declared name' <<< "$BOUT" \
    || fail "k8s-greenfield" "BREAK: the plan does not refuse the unlabelled object by name - it was adopted in silence, or planned as a create the server will refuse (full plan in $SMOKE_WORKROOT/logs/k8s-greenfield-break.plan): $(grep -E '^Plan:|^Error|~ ' <<< "$BOUT" | head -5)"
  grep -q 'kubernetes_config_map.app declares, and carries no tofu-estate label' <<< "$BFLAT" \
    || fail "k8s-greenfield" "BREAK: the refusal does not name the block and the missing label: $BOUT"
  grep -q 'policy { declared_untagged = "adopt" }' <<< "$BFLAT" \
    || fail "k8s-greenfield" "BREAK: the refusal does not name the setting that adopts the object: $BOUT"
  grep -q 'write the label tofu-estate="smoke-k8s"' <<< "$BFLAT" \
    || fail "k8s-greenfield" "BREAK: the refusal does not offer the one label write that would adopt it: $BOUT"
  if grep -q 'tofu-address' <<< "$BOUT"; then
    fail "k8s-greenfield" "BREAK: the plan names a tofu-address on a Kubernetes object; the marker here is the estate label alone (#1016): $BOUT"
  fi
  if grep -qE '^Plan:' <<< "$BOUT"; then
    fail "k8s-greenfield" "BREAK: a plan was produced alongside the refusal; the create it proposes is one the API server answers with 409: $(grep -E '^Plan:' <<< "$BOUT")"
  fi
  kc get configmap app-config -n smoke-k8s >/dev/null 2>&1 \
    || fail "k8s-greenfield" "BREAK: the unlabelled ConfigMap is gone - a refused object must be left alone"
  proof "caught, twice. The stripped label took the ConfigMap out of the listing AND out of the estate: the plan refuses it by name with exit 1, rather than proposing a create the API server would answer with 409, and names both ways to adopt it. The inventory and every empty-plan claim in this scenario are real checks, and nothing here leans on the cluster - no admission policy is installed."
  exit 0
fi

step "4. the replan - prior state rebuilt from the cluster"
explain \
  "The next plan asks the cluster what exists. Each" \
  "resource is found by the name and namespace the configuration" \
  "declares. If binding is right, the plan is empty."
cmd "choudoufu plan"
PLAN_OUT="$(cd "$SMOKE_WORK" && chdf plan -input=false -no-color 2>&1)" \
  || fail "k8s-greenfield" "plan failed: $PLAN_OUT"
grep -E 'No changes\.' <<< "$PLAN_OUT" | head -1 | evidence
grep -q "No changes." <<< "$PLAN_OUT" || fail "k8s-greenfield" "replan is not empty: $PLAN_OUT"
proof "an empty plan, with nothing stored anywhere that could have remembered the estate."

step "5. the local state file - written, and never read for ownership"
explain \
  "The apply wrote a local state file under .terraform/. Same three rules" \
  "as on AWS: ownership is never read from it, live wins, and the plan is" \
  "the same without it. Delete it, replan, require the identical answer."
cmd "rm .terraform/choudoufu-cache.tfstate && choudoufu plan"
CACHE="$SMOKE_WORK/.terraform/choudoufu-cache.tfstate"
[ -f "$CACHE" ] || fail "k8s-greenfield" "no local state file at $CACHE after a plain apply"
rm -f "$CACHE"
PLAN2="$(cd "$SMOKE_WORK" && chdf plan -input=false -no-color 2>&1)" \
  || fail "k8s-greenfield" "plan without the local state file failed"
grep -E 'No changes\.' <<< "$PLAN2" | head -1 | evidence
grep -q "No changes." <<< "$PLAN2" || fail "k8s-greenfield" "deleting the local state file changed the plan: $PLAN2"
proof "the file was there, and the plan without it is the same."

step "6. a name read at plan time is bound by its address annotation"
explain \
  "A block whose name reads another resource's data - not an identity" \
  "attribute - cannot be resolved before the plan runs, so nothing but" \
  "the object itself can say which live ConfigMap is this block's. That" \
  "is what the address annotation is for (#1605): the first apply creates" \
  "the object carrying kubernetes_config_map.reader, and the next plan" \
  "binds it by that annotation instead of planning a second create over" \
  "it (#1539). Before #1641 the first apply refused, because the marker" \
  "was the label alone; now the refusal stands only where the sweep finds" \
  "an object of the type with no annotation, and here it finds none."
cmd "cat > reader.tf && choudoufu apply -auto-approve && choudoufu plan"
cat > "$SMOKE_WORK/reader.tf" <<'TF'
resource "kubernetes_config_map" "reader" {
  metadata {
    name      = "reader-${kubernetes_config_map.app.data["greeting"]}"
    namespace = "smoke-k8s"
  }
  data = { reads = "app-config" }
}
TF
RAPPLY="$(cd "$SMOKE_WORK" && chdf apply -auto-approve -input=false -no-color 2>&1)" \
  || fail "k8s-greenfield" "the apply of a block whose name is read at plan time failed (before #1641 this was #1617's refusal): $RAPPLY"
grep -E 'Apply complete!' <<< "$RAPPLY" | evidence
grep -qE 'Apply complete! Resources: 1 added, 0 changed, 0 destroyed' <<< "$RAPPLY" \
  || fail "k8s-greenfield" "the apply did not create exactly the reader ConfigMap: $RAPPLY"
R_ADDR="$(kc get configmap reader-hello -n smoke-k8s -o jsonpath='{.metadata.annotations.choudoufu\.intentius\.io/tofu-address}' 2>&1)" \
  || fail "k8s-greenfield" "kubectl could not read reader-hello: $R_ADDR"
echo "choudoufu.intentius.io/tofu-address: $R_ADDR" | evidence
[ "$R_ADDR" = "kubernetes_config_map.reader" ] \
  || fail "k8s-greenfield" "reader-hello's address annotation reads '$R_ADDR', want kubernetes_config_map.reader"

if [ "${BREAK_ANNOTATION:-0}" = "1" ]; then
  step "BREAK_ANNOTATION control - strip the address annotation; the replan must refuse by name"
  explain \
    "This removes the address annotation from reader-hello with kubectl," \
    "leaving its estate label. Nothing else ties the object to its block:" \
    "if the replan is still empty, the annotation is not what bound it." \
    "An unannotated object of the type is exactly what an older build or" \
    "a migration leaves, so the node refuses rather than planning a" \
    "create over it or destroying it as an orphan (#1617, #1641)."
  cmd "kubectl annotate configmap reader-hello -n smoke-k8s choudoufu.intentius.io/tofu-address-"
  kc annotate configmap reader-hello -n smoke-k8s choudoufu.intentius.io/tofu-address- >/dev/null \
    || fail "k8s-greenfield" "BREAK_ANNOTATION: could not strip the annotation"
  ARC=0
  AOUT="$(cd "$SMOKE_WORK" && chdf plan -input=false -no-color 2>&1)" || ARC=$?
  AFLAT="$(tr '\n' ' ' <<< "$AOUT" | tr -s ' ')"
  grep -E '^Error: |^Plan:|No changes' <<< "$AOUT" | head -2 | evidence
  if grep -q "No changes." <<< "$AOUT"; then
    fail "k8s-greenfield" "BREAK_ANNOTATION: the plan is still empty with the annotation stripped - the annotation is not what bound the object"
  fi
  [ "$ARC" = "1" ] || fail "k8s-greenfield" "BREAK_ANNOTATION: the plan exited $ARC, want 1: $AOUT"
  grep -q 'Error: Identity not resolvable, and the marker carries no address' <<< "$AOUT" \
    || fail "k8s-greenfield" "BREAK_ANNOTATION: the plan does not refuse the block by name: $AOUT"
  grep -q 'ConfigMap smoke-k8s/reader-hello' <<< "$AFLAT" \
    || fail "k8s-greenfield" "BREAK_ANNOTATION: the refusal does not name the unannotated object: $AOUT"
  kc get configmap reader-hello -n smoke-k8s >/dev/null 2>&1 \
    || fail "k8s-greenfield" "BREAK_ANNOTATION: reader-hello is gone - a refused object must be left alone"
  proof "caught. Without its annotation the object cannot be told apart from a new one, and the plan stops and names it."
  exit 0
fi

RPLAN="$(cd "$SMOKE_WORK" && chdf plan -input=false -no-color 2>&1)" \
  || fail "k8s-greenfield" "the replan over reader-hello failed: $RPLAN"
grep -E 'No changes\.' <<< "$RPLAN" | head -1 | evidence
grep -q "No changes." <<< "$RPLAN" \
  || fail "k8s-greenfield" "the replan is not empty: the ConfigMap the first apply made was not bound by its annotation: $RPLAN"
rm -f "$SMOKE_WORK/reader.tf"
RDEL="$(cd "$SMOKE_WORK" && chdf apply -auto-approve -input=false -no-color 2>&1)" \
  || fail "k8s-greenfield" "removing the reader block failed: $RDEL"
grep -qE 'Resources: 0 added, 0 changed, 1 destroyed' <<< "$RDEL" \
  || fail "k8s-greenfield" "deleting the reader block did not destroy exactly its object: $RDEL"
proof "created on the first apply, read back with kubectl carrying kubernetes_config_map.reader, bound by that annotation on the replan, and removed as an orphan once its block was deleted."

step "7. an api_version change is not a move"
explain \
  "The provider ships two spellings of most kinds: kubernetes_config_map" \
  "and kubernetes_config_map_v1 both manage a ConfigMap, and the suffix" \
  "names the API version the block is written against, not a different" \
  "object. Uniqueness on a cluster is group, kind, namespace and name, so" \
  "this edits the block's type from the plain spelling to _v1 with the" \
  "same metadata and no moved block. On AWS a type change with no moved" \
  "block is a destroy and a create; here the natural key is unchanged" \
  "and the replan must find the same object. An in-place update is" \
  "allowed - a representation difference, or the address annotation" \
  "naming the new spelling (#1639) - and a create or a destroy is not" \
  "(#1081, item 2)."
cmd "sed -i 's/resource \"kubernetes_config_map\" \"app\"/resource \"kubernetes_config_map_v1\" \"app\"/' main.tf && choudoufu plan"
sed_i "$SMOKE_WORK/main.tf" 's/^resource "kubernetes_config_map" "app"/resource "kubernetes_config_map_v1" "app"/'
grep -q '^resource "kubernetes_config_map_v1" "app"' "$SMOKE_WORK/main.tf" \
  || fail "k8s-greenfield" "the type rewrite did not take; main.tf still declares the plain spelling"
PLAN3="$(cd "$SMOKE_WORK" && chdf plan -input=false -no-color 2>&1)" \
  || fail "k8s-greenfield" "plan after the api_version change failed: $PLAN3"
if grep -qE 'will be (created|destroyed|replaced)|must be replaced' <<< "$PLAN3"; then
  fail "k8s-greenfield" "the api_version change planned a create or a destroy; the object's natural key did not change, so it should have been found: $PLAN3"
fi
if grep -q "No changes." <<< "$PLAN3"; then
  grep -E 'No changes\.' <<< "$PLAN3" | head -1 | evidence
  proof "an empty plan. The ConfigMap the plain spelling created is the one the _v1 block now declares: same kind, same namespace and name, same label."
else
  grep -E '^Plan:|will be updated in-place' <<< "$PLAN3" | head -3 | evidence
  grep -qE '^Plan: 0 to add, [1-9][0-9]* to change, 0 to destroy\.' <<< "$PLAN3" \
    || fail "k8s-greenfield" "the api_version change planned something other than an in-place update: $PLAN3"
  grep -q 'kubernetes_config_map_v1.app will be updated in-place' <<< "$PLAN3" \
    || fail "k8s-greenfield" "the in-place update is not on the ConfigMap that changed spelling: $PLAN3"
  proof "found, and updated in place for a representation difference between the two spellings; nothing is created and nothing is destroyed."
fi

step "8. destroy - exactly what was made"
explain \
  "Teardown must remove exactly the four objects this scenario created" \
  "and leave the cluster's own namespaces alone."
cmd "choudoufu apply -destroy -auto-approve"
DESTROY_OUT="$(cd "$SMOKE_WORK" && chdf apply -destroy -auto-approve -input=false -no-color 2>&1)" \
  || fail "k8s-greenfield" "apply -destroy failed: $DESTROY_OUT"
grep -E 'Destroy complete|Apply complete' <<< "$DESTROY_OUT" | head -1 | evidence
grep -qE "Resources: 0 added, 0 changed, 4 destroyed" <<< "$DESTROY_OUT" \
  || fail "k8s-greenfield" "destroy did not remove exactly the 4 created resources: $DESTROY_OUT"
if kc get namespace smoke-k8s >/dev/null 2>&1; then
  fail "k8s-greenfield" "the smoke-k8s namespace still exists after destroy"
fi
kc get namespace kube-system >/dev/null 2>&1 || fail "k8s-greenfield" "kube-system is gone; destroy reached past the estate"
proof "4 destroyed, 0 added, 0 changed. The estate is gone and the cluster's own namespaces stand."

step "9. the inventory after destroy - empty"
explain \
  "The same listing as step 3, against a cluster that no longer holds" \
  "the estate. Nothing carries the label, so nothing is listed; a stale" \
  "local state file could not put anything back, because the listing never" \
  "reads one."
cmd "choudoufu live-ls -estate=smoke-k8s ."
LS_AFTER="$(live_ls)" || fail "k8s-greenfield" "live-ls after destroy failed: $LS_AFTER"
grep -E 'carry its marker|Nothing found' <<< "$LS_AFTER" | evidence
grep -q 'Estate "smoke-k8s": 0 resource(s) carry its marker' <<< "$LS_AFTER" \
  || fail "k8s-greenfield" "live-ls after destroy is not empty: $LS_AFTER"
grep -q 'Nothing found.' <<< "$LS_AFTER" \
  || fail "k8s-greenfield" "live-ls after destroy did not say Nothing found: $LS_AFTER"
proof "an empty inventory, read from the cluster: the estate is gone and the listing says so."

echo "  What you watched: a Kubernetes estate live its whole life on a real"
echo "  cluster without an authoritative state file, its ownership carried as"
echo "  one label any tool can read, and live-ls reading that label back as"
echo "  the estate's inventory. The sweep and the gate are claims 1 and 13 on Kubernetes."
