# two-applies-one-depends-on-the-other
# CLAIM 2 (aws) - Nothing is held. ~4 min.
#
# This proof: Two applies of one estate can run at once when one changes a
# resource the other reads. Nothing is overwritten. A plain apply can land
# with the value it read before the other run wrote, and the next plan shows
# the difference. A saved plan is refused if a value it writes has moved
# (GitHub issue #2505).
#
# A draft until its first green run on both arms (drafts/README.md). Two
# applies on independent resources are two-applies-disjoint-records; step 3
# repeats that case so the two can be read side by side.
#
# The estate is two record-backed resources. terraform_data.app reads
# terraform_data.network.input. Four cases:
#
#   step 2  a saved plan for app, then an apply that changes network. The
#           saved plan is refused with exit 3. The check compares only the
#           changes in the plan (internal/live/approval/approval.go,
#           ChangeSet). What a change reads is caught through the value it
#           writes.
#   step 3  two plain applies on independent resources. Both land.
#   step 4  two plain applies. One changes network, and the other makes app
#           read it. Both land. app holds the old value, and nothing in
#           either run says so. The next plan proposes the new one.
#   step 6  the reference is in both checkouts. A change to network then
#           changes app too, so both runs write app. That is one resource
#           and not two. The second write of its record is refused by name.
#
# Not covered here: two saved plans that both read before either writes
# behave as the plain applies in step 4 do. An attribute the provider reads
# back has no record to refuse the second write in step 6, so the last writer
# wins (live/CONCURRENCY.md, "An attribute the cloud holds").
#
#   BREAK=1  rebuilds choudoufu with the after-values comparison removed (go
#            build -overlay) and runs steps 1 and 2. It passes only when the
#            saved plan approved for on-net-1 is caught writing on-net-2 and
#            reporting success.

SMOKE_WORK="$SMOKE_WORKROOT/dependent"
ESTATE="smoke-dependent"
BUCKET="smoke-dependent-records"
RECORD_PATH="tofu-records/$ESTATE/terraform_data/"
mkdir -p "$SMOKE_WORK/a" "$SMOKE_WORK/b" "$SMOKE_WORK/pa" "$SMOKE_WORK/pb"; export SMOKE_WORK

# record_key <address>: the record's object key, as projection.RecordKey
# builds it (unpadded URL-safe base64 of the address, short enough here to
# need no chunking).
record_key() {
  python3 -c 'import base64, sys; print(sys.argv[1] + base64.urlsafe_b64encode(sys.argv[2].encode()).decode().rstrip("="))' "$RECORD_PATH" "$1"
}
NETWORK_KEY="$(record_key terraform_data.network)"
APP_KEY="$(record_key terraform_data.app)"

# The two expressions that make app depend on network. They are HCL, so the
# shell must not expand them.
# shellcheck disable=SC2016
ON_NETWORK='"on-${terraform_data.network.input}"'
# shellcheck disable=SC2016
VIA_NETWORK='"via-${terraform_data.network.input}"'

# write_config <dir> <network input> <app input expression>. Checkouts a and
# b are one estate: same estate name, same bucket, both resources declared.
write_config() {
  cat > "$1/main.tf" <<TFEOF
terraform {
  live {
    estate = "$ESTATE"

    record_store "s3" {
      bucket = "$BUCKET"
    }

    retry {
      max_attempts = 1
    }
  }
}

resource "terraform_data" "network" {
  input = "$2"
}

resource "terraform_data" "app" {
  input = $3
}
TFEOF
}

flat() { tr '\n' ' ' | sed 's/│/ /g' | tr -s ' '; }
input_of() { # <key>: the input the bucket's record holds now
  awsl s3api get-object --bucket "$BUCKET" --key "$1" "$SMOKE_WORK/record.json" >/dev/null || return 1
  python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["object"]["attrs"]["input"])' "$SMOKE_WORK/record.json"
}
# expect_inputs <network> <app> <when>: both records, read from the bucket.
expect_inputs() {
  local n p
  n="$(input_of "$NETWORK_KEY")" || fail "dependent" "could not read the network record ($NETWORK_KEY) $3"
  p="$(input_of "$APP_KEY")" || fail "dependent" "could not read the app record ($APP_KEY) $3"
  echo "in the bucket: network holds $n, app holds $p" | evidence
  [ "$n" = "$1" ] || fail "dependent" "the network record holds $n $3, want $1"
  [ "$p" = "$2" ] || fail "dependent" "the app record holds $p $3, want $2"
}

step "the claim"
explain \
  "Apply a changes network. Apply b changes app, and app reads network." \
  "No lock orders the two runs, so b can plan before a writes. What the" \
  "claim promises is that neither run overwrites the other. It does not" \
  "promise that b saw a's value. A plain apply of b lands with the value" \
  "it read, and the next plan shows what is left to do. A saved plan of" \
  "b, applied after a, is refused."

# The binary under test. BREAK=1 swaps in one whose approval check never
# compares after-values.
RUN_BIN="$TOFU"
if [ "${BREAK:-0}" = "1" ]; then
  step "BREAK control - without the after-values check the saved plan must be caught writing a value nobody approved"
  explain \
    "The break is in the binary: the approval comparison drops the after" \
    "side and keeps the before side. Built with go build -overlay, so the" \
    "source tree is never touched; it needs this checkout and Go."
  [ -z "${CHOUDOUFU_BIN:-}${CHOUDOUFU_VERSION:-}" ] \
    || fail "dependent" "BREAK=1 rebuilds choudoufu from this checkout; it cannot break CHOUDOUFU_BIN or CHOUDOUFU_VERSION. Unset them and run it again with Go installed."
  command -v go >/dev/null 2>&1 || fail "dependent" "BREAK=1 needs Go to build the broken binary"
  SRC="$ROOT/internal/live/approval/values.go"
  mkdir -p "$SMOKE_WORK/break"
  python3 - "$SRC" "$SMOKE_WORK/break/values.go" <<'PYEOF'
import sys
src = open(sys.argv[1]).read()
old = "\tout = append(out, compareSide(\"after\", approved.After, fresh.After, approved.AfterNull, fresh.AfterNull)...)\n"
assert src.count(old) == 1, "the break patch no longer matches CompareValues"
open(sys.argv[2], "w").write(src.replace(old, "\t// BREAK: the after-values are not compared\n"))
PYEOF
  [ -s "$SMOKE_WORK/break/values.go" ] || fail "dependent" "the break patch did not apply to $SRC, so this arm would pass by testing the real binary"
  printf '{"Replace":{"%s":"%s"}}\n' "$SRC" "$SMOKE_WORK/break/values.go" > "$SMOKE_WORK/break/overlay.json"
  cmd "go build -overlay overlay.json ./cmd/choudoufu   # CompareValues without its after side"
  ( cd "$ROOT" && go build -overlay "$SMOKE_WORK/break/overlay.json" -o "$SMOKE_WORK/break/choudoufu" ./cmd/choudoufu ) \
    || fail "dependent" "the broken binary did not build"
  RUN_BIN="$SMOKE_WORK/break/choudoufu"
fi

step "1. one estate, two records, two checkouts of it"
stack_up
export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
export AWS_ENDPOINT_URL="$SMOKE_ENDPOINT"
awsl s3api create-bucket --bucket "$BUCKET" >/dev/null || fail "dependent" "could not create the bucket"
awsl s3api put-bucket-versioning --bucket "$BUCKET" --versioning-configuration Status=Enabled >/dev/null
awsl s3api put-bucket-lifecycle-configuration --bucket "$BUCKET" --lifecycle-configuration '{"Rules":[{"ID":"expire-noncurrent","Status":"Enabled","Filter":{"Prefix":""},"NoncurrentVersionExpiration":{"NoncurrentDays":30}}]}' >/dev/null
awsl s3api put-public-access-block --bucket "$BUCKET" --public-access-block-configuration BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=true,RestrictPublicBuckets=true >/dev/null
write_config "$SMOKE_WORK/a" net-1 '"seed"'
write_config "$SMOKE_WORK/b" net-1 '"seed"'
logged two-applies-one-depends-a-init "dependent" "init failed in a" -- in_dir "$SMOKE_WORK/a" "$RUN_BIN" init -input=false -no-color
logged two-applies-one-depends-b-init "dependent" "init failed in b" -- in_dir "$SMOKE_WORK/b" "$RUN_BIN" init -input=false -no-color
cmd "choudoufu apply -auto-approve   # in checkout a"
OUT="$(cd "$SMOKE_WORK/a" && "$RUN_BIN" apply -auto-approve -input=false -no-color 2>&1)" || fail "dependent" "the seeding apply failed: $OUT"
expect_inputs net-1 seed "after the seeding apply"
proof "two resources, one record each. app does not read network yet."

step "2. a saved plan, and the value it reads moves before it is applied"
explain \
  "Checkout b makes app read network and saves its plan. The plan has one" \
  "change: app, from seed to on-net-1. Then checkout a applies its own" \
  "change to network. network is not a change in b's plan. It is only" \
  "what b's change reads."
cmd "choudoufu plan -out=approved.tfplan   # in b ; choudoufu apply -auto-approve   # in a, network net-1 -> net-2"
write_config "$SMOKE_WORK/b" net-1 "$ON_NETWORK"
PLAN_B="$(cd "$SMOKE_WORK/b" && "$RUN_BIN" plan -input=false -no-color -out=approved.tfplan 2>&1)" || fail "dependent" "checkout b's plan -out failed: $PLAN_B"
grep -qF '"seed" -> "on-net-1"' <<< "$PLAN_B" || fail "dependent" "checkout b's saved plan is not seed -> on-net-1: $PLAN_B"
grep -qF "0 to add, 1 to change, 0 to destroy" <<< "$PLAN_B" || fail "dependent" "checkout b's saved plan is not one change: $PLAN_B"
write_config "$SMOKE_WORK/a" net-2 '"seed"'
APPLY_A="$(cd "$SMOKE_WORK/a" && "$RUN_BIN" apply -auto-approve -input=false -no-color 2>&1)" || fail "dependent" "checkout a's apply failed: $APPLY_A"
grep -qF "Resources: 0 added, 1 changed, 0 destroyed" <<< "$APPLY_A" || fail "dependent" "checkout a's apply was not one change: $APPLY_A"
expect_inputs net-2 seed "after a's apply"

# refusal <output>: from the refusal's own summary line onward. The plan
# above it names the same resources, so a check over the whole output could
# pass on a refusal that named nothing.
refusal() { sed -n '/The approved plan no longer matches the live system/,$p' <<< "$1"; }

if [ "${BREAK:-0}" != "1" ]; then
  explain \
    "First with b's checkout as it was. It still declares net-1, so this" \
    "apply would also put network back. Nobody approved that."
  cmd "choudoufu apply approved.tfplan   # in b, before it has a's commit"
  CODE=0
  BEHIND="$(cd "$SMOKE_WORK/b" && "$RUN_BIN" apply -input=false -no-color approved.tfplan 2>&1)" || CODE=$?
  [ "$CODE" = "3" ] || fail "dependent" "b's apply from a checkout behind a's exited $CODE, want 3: $BEHIND"
  R="$(refusal "$BEHIND")"
  grep -qE 'terraform_data\.network +Update' <<< "$R" || fail "dependent" "the refusal does not name the change to network that nobody approved: $R"
  grep -E 'terraform_data\.network +Update' <<< "$R" | evidence
  expect_inputs net-2 seed "after b's first refused apply"
  proof "refused with exit 3, naming terraform_data.network."
fi

explain \
  "Now b takes a's commit, so both checkouts declare net-2. The change" \
  "set is the one that was approved: app, updated. Only the value it" \
  "writes has moved, because app reads network."
cmd "choudoufu apply approved.tfplan   # in b, with a's commit"
write_config "$SMOKE_WORK/b" net-2 "$ON_NETWORK"
CODE=0
APPLY_B="$(cd "$SMOKE_WORK/b" && "$RUN_BIN" apply -input=false -no-color approved.tfplan 2>&1)" || CODE=$?
if [ "${BREAK:-0}" = "1" ]; then
  NOW="$(input_of "$APP_KEY")" || fail "dependent" "BREAK: could not read the app record"
  if [ "$CODE" = "0" ] && [ "$NOW" = "on-net-2" ]; then
    echo "b's apply exited 0; the plan approved on-net-1 and app now holds $NOW" | evidence
    proof "caught - with the after-values not compared, a plan approved to write on-net-1 wrote on-net-2 and reported success. The value it reads had moved and no one was told."
    exit 0
  fi
  fail "dependent" "BREAK: the binary with no after-values comparison did not write the unapproved value (exit $CODE, app holds $NOW), so the break did not take and this control proves nothing: $APPLY_B"
fi
[ "$CODE" = "3" ] || fail "dependent" "b's apply exited $CODE, want 3 - the value its change reads has moved, so the value it writes was not approved: $APPLY_B"
R="$(refusal "$APPLY_B")"
[ -n "$R" ] || fail "dependent" "b's apply exited 3 without the named refusal: $APPLY_B"
grep -q "disagree about the values it writes" <<< "$(flat <<< "$R")" || fail "dependent" "the refusal does not say the values moved: $R"
grep -qE 'terraform_data\.app +Update' <<< "$R" || fail "dependent" "the refusal does not name terraform_data.app: $R"
grep -qF "after.input" <<< "$R" || fail "dependent" "the refusal does not name the attribute that moved: $R"
if grep -qE 'before\.input|terraform_data\.network' <<< "$R"; then
  fail "dependent" "the refusal names more than app's after side, but only the value app reads moved: $R"
fi
grep -E 'terraform_data\.app +Update|after\.input' <<< "$R" | evidence
expect_inputs net-2 seed "after b's second refused apply"
proof "refused with exit 3, naming after.input on terraform_data.app. app is as it was."

step "3. two plain applies on independent resources"
explain \
  "Each checkout now talks to the bucket through its own proxy. The proxy" \
  "holds record writes until both checkouts have sent one. A record is" \
  "written only after its run has planned, so two held writes are two" \
  "runs that both planned before either wrote."
python3 "$SMOKE_DIR/s3proxy.py" "$FLOCI_PORT" "$SMOKE_WORK/pa" 2>"$SMOKE_WORK/pa/proxy.err" &
PROXY_A=$!
python3 "$SMOKE_DIR/s3proxy.py" "$FLOCI_PORT" "$SMOKE_WORK/pb" 2>"$SMOKE_WORK/pb/proxy.err" &
PROXY_B=$!
trap 'kill $PROXY_A $PROXY_B 2>/dev/null || true; cleanup' EXIT
for _ in $(seq 1 50); do [ -s "$SMOKE_WORK/pa/proxy.port" ] && [ -s "$SMOKE_WORK/pb/proxy.port" ] && break; sleep 0.1; done
{ [ -s "$SMOKE_WORK/pa/proxy.port" ] && [ -s "$SMOKE_WORK/pb/proxy.port" ]; } || fail "dependent" "a proxy never started"
URL_A="http://localhost:$(cat "$SMOKE_WORK/pa/proxy.port")"
URL_B="http://localhost:$(cat "$SMOKE_WORK/pb/proxy.port")"

held() { if [ -s "$SMOKE_WORK/$1/held" ]; then grep -c '' "$SMOKE_WORK/$1/held"; else echo 0; fi; }
release() { seq 1 20 | tr '\n' ' ' > "$SMOKE_WORK/$1/release"; }
# finished <a|b>...: waits until each apply has written its exit code.
finished() {
  local c i
  for c in "$@"; do
    for i in $(seq 1 1200); do [ -s "$SMOKE_WORK/$c.rc" ] && break; sleep 0.05; done
    if ! [ -s "$SMOKE_WORK/$c.rc" ]; then
      kill "$PID_A" "$PID_B" 2>/dev/null || true
      fail "dependent" "apply $c was still running $((i / 20))s after its writes were released: $(tail -3 "$SMOKE_WORK/$c.out" 2>/dev/null)"
    fi
  done
}
# race <together|b-first>: a plain apply in each checkout, both planned
# before either writes a record. b-first lets b finish before a's first
# record write goes through. Sets A_RC and B_RC.
race() {
  local p
  for p in pa pb; do
    : > "$SMOKE_WORK/$p/held"; : > "$SMOKE_WORK/$p/release"; : > "$SMOKE_WORK/$p/proxy.log"
    echo "$RECORD_PATH" > "$SMOKE_WORK/$p/hold"
  done
  : > "$SMOKE_WORK/a.rc"; : > "$SMOKE_WORK/b.rc"
  cmd "(apply in a &) ; (apply in b &)"
  # `&& rc=0 || rc=$?`, never `; echo $?`: smoke.sh runs under set -e
  # (#1590/#1646).
  ( cd "$SMOKE_WORK/a" && { AWS_ENDPOINT_URL="$URL_A" "$RUN_BIN" apply -auto-approve -input=false -no-color > "$SMOKE_WORK/a.out" 2>&1 && rc=0 || rc=$?; echo "$rc" > "$SMOKE_WORK/a.rc"; } ) &
  PID_A=$!
  ( cd "$SMOKE_WORK/b" && { AWS_ENDPOINT_URL="$URL_B" "$RUN_BIN" apply -auto-approve -input=false -no-color > "$SMOKE_WORK/b.out" 2>&1 && rc=0 || rc=$?; echo "$rc" > "$SMOKE_WORK/b.rc"; } ) &
  PID_B=$!
  for _ in $(seq 1 1200); do
    [ "$(held pa)" -ge 1 ] && [ "$(held pb)" -ge 1 ] && break
    sleep 0.05
  done
  if ! { [ "$(held pa)" -ge 1 ] && [ "$(held pb)" -ge 1 ]; }; then
    kill "$PID_A" "$PID_B" 2>/dev/null || true
    fail "dependent" "both applies did not reach a record write within 60s (a held $(held pa), b held $(held pb)), so there was no race to judge: a: $(tail -3 "$SMOKE_WORK/a.out" 2>/dev/null) b: $(tail -3 "$SMOKE_WORK/b.out" 2>/dev/null)"
  fi
  release pb
  [ "$1" = "b-first" ] && finished b
  release pa
  finished a b
  wait "$PID_A" "$PID_B" 2>/dev/null || true
  for p in pa pb; do : > "$SMOKE_WORK/$p/hold"; done
  A_RC="$(cat "$SMOKE_WORK/a.rc")"; B_RC="$(cat "$SMOKE_WORK/b.rc")"
}
# puts <proxy dir> <key>: the PUT lines a proxy logged for one record. The
# proxy logs the request line as sent, query string and all
# ("...?x-id=PutObject").
puts() { grep -E "^PUT [^ ?]*$2([?][^ ]*)? " "$SMOKE_WORK/$1/proxy.log" || true; }
# only_its_own: a wrote network and not app, b wrote app and not network.
only_its_own() {
  [ -n "$(puts pa "$NETWORK_KEY")" ] || fail "dependent" "checkout a sent no write for the network record it changed"
  [ -n "$(puts pb "$APP_KEY")" ] || fail "dependent" "checkout b sent no write for the app record it changed"
  [ -z "$(puts pa "$APP_KEY")" ] || fail "dependent" "checkout a wrote the app record, which it did not change: $(puts pa "$APP_KEY")"
  [ -z "$(puts pb "$NETWORK_KEY")" ] || fail "dependent" "checkout b wrote the network record, which it did not change: $(puts pb "$NETWORK_KEY")"
}

write_config "$SMOKE_WORK/a" net-3 '"seed"'
write_config "$SMOKE_WORK/b" net-2 '"solo"'
race together
[ "$A_RC" = "0" ] || fail "dependent" "apply a (changing network) failed: $(cat "$SMOKE_WORK/a.out")"
[ "$B_RC" = "0" ] || fail "dependent" "apply b (changing app) failed: $(cat "$SMOKE_WORK/b.out")"
only_its_own
expect_inputs net-3 solo "after two independent applies"
proof "both exited 0 and both changes are in the bucket. Neither run needed the other."

step "4. two plain applies, and one reads what the other changes"
explain \
  "The same race with one difference. b's app now reads network. a moves" \
  "network from net-3 to net-4 while b holds a plan made from net-3." \
  "The two runs still write different records, so no write is refused." \
  "Nothing compares what b read with what is there now."
write_config "$SMOKE_WORK/a" net-4 '"solo"'
write_config "$SMOKE_WORK/b" net-3 "$ON_NETWORK"
race together
[ "$A_RC" = "0" ] || fail "dependent" "apply a (changing network) failed: $(cat "$SMOKE_WORK/a.out")"
[ "$B_RC" = "0" ] || fail "dependent" "apply b (making app read network) failed. This step expects it to land with the value it read: $(cat "$SMOKE_WORK/b.out")"
only_its_own
expect_inputs net-4 on-net-3 "after the dependent race"
proof "both exited 0. network holds net-4 and app holds on-net-3, the value b read. b read network and did not write it back."

step "5. the next plan shows the difference"
explain \
  "Both commits are merged, so the configuration says net-4 and app reads" \
  "it. The plan reads what the live system holds and proposes one change."
cmd "choudoufu plan ; choudoufu apply -auto-approve ; choudoufu plan   # in checkout a, both commits merged"
# converge <from> <to>: one plan with exactly app's change, applied, then a
# clean plan.
converge() {
  local out
  out="$(cd "$SMOKE_WORK/a" && "$RUN_BIN" plan -input=false -no-color 2>&1)" || fail "dependent" "the next plan failed: $out"
  grep -qF "\"$1\" -> \"$2\"" <<< "$out" || fail "dependent" "the next plan does not propose app $1 -> $2: $out"
  grep -qF "0 to add, 1 to change, 0 to destroy" <<< "$out" || fail "dependent" "the next plan is not one change: $out"
  grep -F "\"$1\" -> \"$2\"" <<< "$out" | evidence
  out="$(cd "$SMOKE_WORK/a" && "$RUN_BIN" apply -auto-approve -input=false -no-color 2>&1)" || fail "dependent" "the converging apply failed: $out"
  out="$(cd "$SMOKE_WORK/a" && "$RUN_BIN" plan -input=false -no-color 2>&1)" || fail "dependent" "the plan after converging failed: $out"
  grep -qF "No changes." <<< "$out" || fail "dependent" "the estate is not clean after converging: $out"
}
write_config "$SMOKE_WORK/a" net-4 "$ON_NETWORK"
converge on-net-3 on-net-4
expect_inputs net-4 on-net-4 "after converging"
proof "one ordinary plan and apply. The plan after it is empty."

step "6. the reference is in both checkouts, so both runs write app"
explain \
  "Both checkouts now declare that app reads network. a changes network" \
  "to net-5, and its plan changes app too. b edits app itself. The two" \
  "runs share a resource. b finishes first here, and a's write of app" \
  "carries the version a planned from."
write_config "$SMOKE_WORK/a" net-5 "$ON_NETWORK"
write_config "$SMOKE_WORK/b" net-4 "$VIA_NETWORK"
race b-first
[ "$B_RC" = "0" ] || fail "dependent" "apply b, which wrote first, failed: $(cat "$SMOKE_WORK/b.out")"
[ "$A_RC" != "0" ] || fail "dependent" "apply a exited 0 after b changed the app record it planned from: $(cat "$SMOKE_WORK/a.out")"
A_FLAT="$(flat < "$SMOKE_WORK/a.out")"
grep -qF "Record store write conflict" <<< "$A_FLAT" || fail "dependent" "apply a failed without the named write conflict: $(cat "$SMOKE_WORK/a.out")"
grep -qF "Writing the persisted record for terraform_data.app failed" <<< "$A_FLAT" || fail "dependent" "the write conflict does not name terraform_data.app: $(cat "$SMOKE_WORK/a.out")"
grep -oF "Writing the persisted record for terraform_data.app failed: another writer changed it" <<< "$A_FLAT" | evidence
expect_inputs net-5 via-net-4 "after the shared race"
proof "a was refused by name on terraform_data.app and b's write stands. a's change to network had already landed and stays."

cmd "choudoufu plan ; choudoufu apply -auto-approve ; choudoufu plan   # in checkout a, both commits merged"
write_config "$SMOKE_WORK/a" net-5 "$VIA_NETWORK"
converge via-net-4 via-net-5
expect_inputs net-5 via-net-5 "after converging again"
proof "the recovery is the same ordinary plan and apply."

step "7. teardown"
cmd "choudoufu apply -destroy -auto-approve"
D_OUT="$(cd "$SMOKE_WORK/a" && "$RUN_BIN" apply -destroy -auto-approve -input=false -no-color 2>&1)" || fail "dependent" "teardown failed: $D_OUT"
destroyed_exactly dependent 2 "$D_OUT"
proof "gone."

echo "  What you watched: a saved plan was refused twice after the value it"
echo "  reads had moved. Two plain applies on independent resources both"
echo "  landed. Two plain applies where one reads what the other changes both"
echo "  landed too, one of them with the older value, and the next plan put"
echo "  that right. When both runs wrote the dependent resource, the second"
echo "  write was refused by name."
