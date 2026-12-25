# k8s-staleness-costs-reads
# CLAIM 3 (kubernetes) - The local state file changes the cost, never the answer. ~3 min.
#
# This proof: a local state file that remembers a dead world, one that
# remembers an object that exists nowhere, and the file deleted each give the
# plan a fresh file gives, byte for byte, on a real cluster; and a fresh file
# does not hide a field edited behind the run's back.
#
# First run 2026-10-04, both arms green on kind (Kubernetes v1.37.0). That run found the
# kubesweep client printing the API server's deprecation warning for v1
# Endpoints as a timestamped klog line in every plan, so two identical plans
# differed by a timestamp; the sweep now drops server warnings.
#
# What is not here, and why. The AWS proof's step 4 measures the one path
# that serves a result from the local state file, plan -refresh=false, and
# counts the reads it saves. On Kubernetes that path is the claim's other
# proof (k8s-unchanged-is-free, claim 9 until it merged into claim 3), which
# counts the hits and the requests saved since the sweep began vouching for
# declared objects (#1860). What this claim promises, that no state of the
# local file changes the answer, does not depend on it.
#
# The AWS proof's record-store half (a phantom terraform_data in an ancient
# local state file) becomes a phantom ConfigMap here: there is no record-only
# Kubernetes type (#1441), and a ConfigMap the local state file remembers and
# the cluster does not hold is the same test of whether the local state file
# has any authority.
#
# BREAK=1 edits the ConfigMap's data with kubectl and requires the plan to
# differ from the plan under the fresh file, so the byte comparisons above it
# are shown able to fail.

SMOKE_WORK="$SMOKE_WORKROOT/k8s-staleness"
mkdir -p "$SMOKE_WORK"; export SMOKE_WORK
cp -R "$ROOT/live/e2e/estate-k8s/." "$SMOKE_WORK/"
sed_i "$SMOKE_WORK/versions.tf" 's/estate = "smoke-k8s"/estate = "smoke-k8s-stale"/'
grep -q 'estate = "smoke-k8s-stale"' "$SMOKE_WORK/versions.tf" \
  || fail "k8s-stale" "the estate rename did not take in versions.tf"
CACHE="$SMOKE_WORK/.terraform/choudoufu-cache.tfstate"
ANCIENT="$SMOKE_WORK/ancient-cache.tfstate"

# plan_filtered is the plan's text minus the sweep's progress lines, which
# carry timings and are not part of the answer.
plan_filtered() { (cd "$SMOKE_WORK" && chdf plan -input=false -no-color 2>&1 | grep -v '^discovering:'); }
# cached_uid prints the metadata.uid a local state file holds for one block.
cached_uid() { # <file> <type> <name>
  python3 - "$1" "$2" "$3" <<'PYEOF'
import json, sys
d = json.load(open(sys.argv[1]))
for r in d.get("resources", []):
    if r.get("type") == sys.argv[2] and r.get("name") == sys.argv[3] and r.get("mode") == "managed":
        for i in r.get("instances", []):
            print(i["attributes"]["metadata"][0]["uid"])
            sys.exit(0)
print("")
PYEOF
}

cluster_up

step "the claim"
explain \
  "Staleness costs reads, never results. Each run writes the local" \
  "state file on the machine that ran: ownership is never read from it," \
  "and live wins any disagreement. This puts the file in every condition" \
  "it can reach on a cluster and requires one identical plan each time."

step "1. stand up, and manufacture an ancient local state file"
explain \
  "The first apply creates the estate plus one extra ConfigMap, phantom," \
  "and writes local state file L1. The whole estate is then destroyed, the" \
  "phantom's block is deleted, and the rest is applied again. Every object" \
  "is new (the API server assigns a fresh metadata.uid), and the phantom" \
  "exists nowhere. L1 is kept aside: it remembers four uids that are dead" \
  "and one object that is gone."
cat > "$SMOKE_WORK/phantom.tf" <<'TFEOF'
resource "kubernetes_config_map" "phantom" {
  metadata {
    name      = "phantom-config"
    namespace = "smoke-k8s"
  }
  data = { remembered = "only by the local state file" }

  depends_on = [kubernetes_namespace.app]
}
TFEOF
cmd "apply ; save the local state file ; apply -destroy ; rm phantom.tf ; apply"
logged k8s-staleness-init "k8s-stale" "init failed" -- in_dir "$SMOKE_WORK" chdf init -input=false -no-color
A1="$(cd "$SMOKE_WORK" && chdf apply -auto-approve -input=false -no-color 2>&1)" || fail "k8s-stale" "the first apply failed: $A1"
grep -qE 'Apply complete! Resources: 5 added' <<< "$A1" || fail "k8s-stale" "the first apply did not add the 5 objects: $A1"
[ -f "$CACHE" ] || fail "k8s-stale" "no local state file after the first apply"
cp "$CACHE" "$ANCIENT"
[ -n "$(cached_uid "$ANCIENT" kubernetes_config_map phantom)" ] \
  || fail "k8s-stale" "the saved local state file does not remember the phantom, so the phantom test below would test nothing"
D1="$(cd "$SMOKE_WORK" && chdf apply -destroy -auto-approve -input=false -no-color 2>&1)" || fail "k8s-stale" "the destroy failed: $D1"
destroyed_exactly "k8s-stale" 5 "$D1"
rm -f "$SMOKE_WORK/phantom.tf"
A2="$(cd "$SMOKE_WORK" && chdf apply -auto-approve -input=false -no-color 2>&1)" || fail "k8s-stale" "the second apply failed: $A2"
grep -qE 'Apply complete! Resources: 4 added' <<< "$A2" || fail "k8s-stale" "the second apply did not add the 4 objects: $A2"
OLD_UID="$(cached_uid "$ANCIENT" kubernetes_config_map app)"
NEW_UID="$(kc get configmap app-config -n smoke-k8s -o jsonpath='{.metadata.uid}')"
echo "the ancient local state file remembers ConfigMap uid $OLD_UID; the cluster holds $NEW_UID" | evidence
[ -n "$OLD_UID" ] && [ -n "$NEW_UID" ] || fail "k8s-stale" "could not read both uids (local state file '$OLD_UID', cluster '$NEW_UID')"
[ "$OLD_UID" != "$NEW_UID" ] || fail "k8s-stale" "the recreated ConfigMap has the uid the local state file remembers, so the staleness is not real"
if kc get configmap phantom-config -n smoke-k8s >/dev/null 2>&1; then
  fail "k8s-stale" "phantom-config still exists after the destroy"
fi
proof "the ancient local state file and the cluster disagree about every object's uid, and the local state file remembers a ConfigMap the cluster does not hold."

step "2. three states of the local file, one answer"
explain \
  "The same plan under the fresh local state file, under the ancient one," \
  "and with the file deleted. The three outputs must be byte-identical, and" \
  "the phantom must appear in none of them: not as a destroy, not as" \
  "anything. A local state file that could bend a plan would be a record of" \
  "ownership, and that record is on the resource."
cmd "plan (fresh) ; plan (ancient) ; plan (deleted)"
P_FRESH="$(plan_filtered)" || fail "k8s-stale" "the plan under the fresh file failed: $P_FRESH"
grep -q "No changes." <<< "$P_FRESH" || fail "k8s-stale" "the converged estate does not plan clean: $P_FRESH"
cp "$ANCIENT" "$CACHE"
P_ANCIENT="$(plan_filtered)" || fail "k8s-stale" "the plan under the ancient file failed: $P_ANCIENT"
rm -f "$CACHE"
P_ABSENT="$(plan_filtered)" || fail "k8s-stale" "the plan with the file deleted failed: $P_ABSENT"
[ "$P_FRESH" = "$P_ANCIENT" ] || fail "k8s-stale" "the ancient local state file changed the plan.
--- fresh ---
$P_FRESH
--- ancient ---
$P_ANCIENT"
[ "$P_FRESH" = "$P_ABSENT" ] || fail "k8s-stale" "deleting the local state file changed the plan.
--- fresh ---
$P_FRESH
--- absent ---
$P_ABSENT"
if grep -q 'phantom' <<< "$P_ANCIENT"; then
  fail "k8s-stale" "the phantom leaked out of the ancient local state file into the plan: $P_ANCIENT"
fi
grep -E 'No changes\.' <<< "$P_ANCIENT" | head -1 | evidence
proof "fresh, ancient and deleted gave one identical plan, and the phantom the ancient local state file remembers is in none of them."

if [ "${BREAK:-0}" = "1" ]; then
  step "BREAK control - move the cluster; the comparison must notice"
  explain \
    "Three identical outputs prove nothing if the comparison cannot fail." \
    "This edits the ConfigMap's data with kubectl and plans again. The" \
    "plan must differ from the fresh one now, or the equality above was" \
    "comparing outputs that could never differ."
  cmd "kubectl patch configmap app-config -n smoke-k8s -p '{\"data\":{\"greeting\":\"drifted\"}}' ; choudoufu plan"
  kc patch configmap app-config -n smoke-k8s --type merge -p '{"data":{"greeting":"drifted"}}' >/dev/null \
    || fail "k8s-stale" "BREAK: could not edit the ConfigMap"
  P_DRIFT="$(plan_filtered || true)"
  grep -E '^Plan:|will be updated' <<< "$P_DRIFT" | head -2 | evidence
  if [ "$P_FRESH" = "$P_DRIFT" ]; then
    fail "k8s-stale" "BREAK: the cluster moved and the plan text did not, so the equality checks above could not fail"
  fi
  grep -q 'kubernetes_config_map.app will be updated in-place' <<< "$P_DRIFT" \
    || fail "k8s-stale" "BREAK: the plan differs, but not by the edit made: $P_DRIFT"
  proof "caught: a real edit moved the plan, so the three-way equality is a comparison that can fail."
  exit 0
fi

step "3. a field edited behind the run's back, under a fresh local state file"
explain \
  "The AWS form of this step is a regression that shipped: a fresh local" \
  "state file served an instance's attributes and an out-of-band edit went" \
  "unseen (#712). A default plan reads every object. So: a no-op apply to" \
  "put a fresh local state file back, an edit to the ConfigMap's data with" \
  "kubectl, and the plan must show it."
cmd "choudoufu apply ; kubectl patch configmap app-config ... ; choudoufu plan"
A3="$(cd "$SMOKE_WORK" && chdf apply -auto-approve -input=false -no-color 2>&1)" || fail "k8s-stale" "the no-op apply failed: $A3"
grep -qE 'Resources: 0 added, 0 changed, 0 destroyed' <<< "$A3" || fail "k8s-stale" "the no-op apply was not a no-op: $A3"
[ -f "$CACHE" ] || fail "k8s-stale" "the apply wrote no local state file, so this step would not be testing a fresh one"
kc patch configmap app-config -n smoke-k8s --type merge -p '{"data":{"greeting":"drifted"}}' >/dev/null \
  || fail "k8s-stale" "could not edit the ConfigMap"
P_DRIFT="$(plan_filtered)" || fail "k8s-stale" "the plan after the edit failed: $P_DRIFT"
grep -E 'greeting|^Plan:' <<< "$P_DRIFT" | head -3 | evidence
grep -qE 'Plan: 0 to add, 1 to change, 0 to destroy' <<< "$P_DRIFT" \
  || fail "k8s-stale" "the edit is not visible past a fresh local state file: $P_DRIFT"
grep -q 'kubernetes_config_map.app will be updated in-place' <<< "$P_DRIFT" \
  || fail "k8s-stale" "the one change proposed is not the ConfigMap's: $P_DRIFT"
A4="$(cd "$SMOKE_WORK" && chdf apply -auto-approve -input=false -no-color 2>&1)" || fail "k8s-stale" "the reconverging apply failed: $A4"
grep -qE 'Resources: 0 added, 1 changed, 0 destroyed' <<< "$A4" \
  || fail "k8s-stale" "reconvergence was not exactly one in-place change: $A4"
GREETING="$(kc get configmap app-config -n smoke-k8s -o jsonpath='{.data.greeting}')"
[ "$GREETING" = "hello" ] || fail "k8s-stale" "after the apply the ConfigMap reads greeting=$GREETING, want hello"
proof "the read is drift detection and a fresh local state file does not excuse skipping it; one apply put the declared value back."

step "4. teardown"
cmd "choudoufu apply -destroy -auto-approve"
DOUT="$(cd "$SMOKE_WORK" && chdf apply -destroy -auto-approve -input=false -no-color 2>&1)" \
  || fail "k8s-stale" "teardown failed: $DOUT"
destroyed_exactly "k8s-stale" 4 "$DOUT"
proof "4 destroyed; the estate is gone."

echo "  What you watched: a local state file holding dead uids and a"
echo "  ConfigMap that exists nowhere, no file at all, and a fresh one give"
echo "  one identical plan on a real cluster, and an edit made behind the"
echo "  run's back show straight through a fresh local state file."
