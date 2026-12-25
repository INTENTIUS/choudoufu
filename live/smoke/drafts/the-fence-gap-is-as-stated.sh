# the-fence-gap-is-as-stated
# CLAIM 52 (aws) - The fence over derived types is what the docs say (REAL AWS, maintainer-run). ~6 min.
#
# This proof: live/MARKERS.md, "What this grant cannot reach", states what a
# grant conditioned on aws:ResourceTag/tofu-estate reaches for three IAM
# types: aws_iam_role, which takes tags, and aws_iam_role_policy and
# aws_iam_group_policy, which do not. Two estates each apply one of each.
# One assumed role holds that grant for estate A and tries the same write on
# all six objects. Every answer is AWS's, and the matrix must equal the
# table in the page, which this script reads rather than repeats.
#
# Claim D5 of #2119. BREAK=1 installs the same grant with its conditions
# removed, so the measured reach no longer matches the page. The comparison
# must name exactly the four rows that differ.
#
# Why real AWS: the pinned emulator evaluates IAM conditions, but it
# supplies aws:ResourceTag for no iam:* action, so there every one of these
# rows reads refused whatever AWS would answer.
#
# It creates IAM roles, groups and inline policies, which cost nothing, all
# named for the run, and removes them on any exit. A draft has no cell in
# claims.json, so the scenario watchdog bounds it like an emulator run. Give
# it room:
#   SMOKE_REAL_AWS=1 SMOKE_TIMEOUT_SECS=1800 just smoke the-fence-gap-is-as-stated
#
# Not yet run, so claim 52 stays a reserved number.

SMOKE_WORK="$SMOKE_WORKROOT/the-fence-gap-is-as-stated"
mkdir -p "$SMOKE_WORK"; export SMOKE_WORK
TAG="the-fence-gap-is-as-stated"
MARKERS_DOC="$ROOT/live/MARKERS.md"

[ "${SMOKE_REAL_AWS:-0}" = "1" ] \
  || fail "$TAG" "this scenario runs against real AWS: it creates three IAM roles, two IAM groups and their inline policies in the account your credentials name, and removes them. It is maintainer-run and never starts by itself: set SMOKE_REAL_AWS=1 to run it."
command -v jq >/dev/null 2>&1 || fail "$TAG" "jq is not installed; the grants are built with it"
# shellcheck source=../bucket-iam.sh
. "$SMOKE_DIR/bucket-iam.sh"
real_aws_begin "$TAG"

PRINCIPAL="$(role_name chdf-fence-principal)" || fail "$TAG" "no role name for the principal"
estate_of() { printf 'smoke-fence-%s-%s' "$1" "$SUFFIX"; }
role_of()   { printf 'chdf-fence-%s-role-%s' "$1" "$SUFFIX"; }
group_of()  { printf 'chdf-fence-%s-group-%s' "$1" "$SUFFIX"; }
DESCRIPTION="choudoufu fence smoke, safe to delete"
STARTED=""   # the estates that got as far as init

# delete_leftover <role|group> <name>: delete what a failed destroy left, and
# say which way it went. Nothing left is nothing said.
delete_leftover() {
  local kind="$1" name="$2"
  aws iam "get-$kind" "--$kind-name" "$name" >/dev/null 2>&1 || return 0
  aws iam "delete-$kind-policy" "--$kind-name" "$name" --policy-name child >/dev/null 2>&1
  if aws iam "delete-$kind" "--$kind-name" "$name" >/dev/null 2>&1; then
    echo "  deleted $kind $name directly"
  else
    echo "  COULD NOT REMOVE $kind $name - remove it by hand" >&2
  fi
}
# fence_teardown runs from the EXIT trap, on every exit, with errexit and
# nounset off (#1378). An estate the scenario already destroyed has nothing
# left to find.
fence_teardown() {
  set +e
  set +u
  local e
  for e in $STARTED; do
    ( cd "$SMOKE_WORK/$e" && chdf apply -destroy -auto-approve -input=false -no-color ) > "$SMOKE_WORK/$e.teardown.log" 2>&1 \
      || echo "  the destroy of estate $e failed; its objects are deleted directly below. Its output is in $SMOKE_WORK/$e.teardown.log" >&2
  done
  for e in a b; do
    delete_leftover role "$(role_of "$e")"
    delete_leftover group "$(group_of "$e")"
  done
  echo "  teardown of the two estates finished"
}
trap 'set +e; set +u; fence_teardown; real_aws_teardown; cleanup' EXIT

# write_estate <a|b>: one tagged role and one group, each with an inline
# policy. The policy document is a file, so a write this scenario makes puts
# back the bytes that are already there.
write_estate() {
  local d="$SMOKE_WORK/$1"
  mkdir -p "$d"
  printf '%s\n' '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"sts:GetCallerIdentity","Resource":"*"}]}' > "$d/child.json"
  cat > "$d/main.tf" <<TF
terraform {
  live {
    estate = "$(estate_of "$1")"

    record_store "local" {
      path = ".tofu-records"
    }
  }
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "= 6.58.0"
    }
  }
}

provider "aws" {
  region = "$AWS_REGION"
}

resource "aws_iam_role" "app" {
  name        = "$(role_of "$1")"
  description = "$DESCRIPTION"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "ec2.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy" "child" {
  name   = "child"
  role   = aws_iam_role.app.name
  policy = file("\${path.module}/child.json")
}

resource "aws_iam_group" "app" {
  name = "$(group_of "$1")"
}

resource "aws_iam_group_policy" "child" {
  name   = "child"
  group  = aws_iam_group.app.name
  policy = file("\${path.module}/child.json")
}
TF
}

# stated <type> <own|other>: the cell live/MARKERS.md gives for a type, read
# out of the page's own table row.
stated() {
  local col=4
  [ "$2" = "own" ] || col=5
  awk -F'|' -v t="\`$1\`" -v c="$col" '
    { k = $2; gsub(/^ +| +$/, "", k) }
    k == t && ($4 ~ /allowed|refused/) { v = $c; gsub(/^ +| +$/, "", v); print v }
  ' "$MARKERS_DOC"
}

# install_grant <policy json>: make it the principal's only policy and do
# not return until it is proven live. IAM is eventually consistent, so each
# version carries one extra statement: a read of a role name no other
# version named and that does not exist. NoSuchEntity means this version
# decided the request. AccessDenied means an older one did.
GRANT_N=0
install_grant() {
  local probe policy out i streak=0
  GRANT_N=$((GRANT_N+1)); probe="chdf-fence-probe-$GRANT_N-$SUFFIX"
  policy="$(jq --arg r "arn:aws:iam::$ACCOUNT:role/$probe" '.Statement += [{"Sid":"ProofThisPolicyIsLive","Effect":"Allow","Action":"iam:ListRolePolicies","Resource":$r}]' <<< "$1")" || return 1
  aws iam put-role-policy --role-name "$PRINCIPAL" --policy-name estate --policy-document "$policy" || return 1
  for i in $(seq 1 80); do
    out="$(as_role "$PRINCIPAL" aws iam list-role-policies --role-name "$probe" 2>&1)" || true
    if grep -q 'NoSuchEntity' <<< "$out"; then
      streak=$((streak+1))
      if [ "$streak" -ge 6 ]; then
        echo "  ($PRINCIPAL: grant $GRANT_N proven live, 6 reads running, after ~$((i*3))s)"
        return 0
      fi
    else
      streak=0
    fi
    sleep 3
  done
  echo "  grant $GRANT_N on $PRINCIPAL never went live; the last answer was: $(mask <<< "$out")" >&2
  return 1
}

# reach <type> <a|b>: what AWS answers the principal for one write on one
# estate's object: allowed, refused, or the error it was instead. The write
# puts back what is there. Three answers running must agree, so one host
# that has not caught up is not a reading.
reach() {
  local out this last="" same=0 i rc
  local -a write
  case "$1" in
    aws_iam_role)         write=(update-role-description --role-name "$(role_of "$2")" --description "$DESCRIPTION") ;;
    aws_iam_role_policy)  write=(put-role-policy --role-name "$(role_of "$2")" --policy-name child --policy-document "file://$SMOKE_WORK/$2/child.json") ;;
    aws_iam_group_policy) write=(put-group-policy --group-name "$(group_of "$2")" --policy-name child --policy-document "file://$SMOKE_WORK/$2/child.json") ;;
    *) echo "no write for $1"; return 0 ;;
  esac
  for i in 1 2 3 4 5 6 7 8 9; do
    rc=0
    out="$(as_role "$PRINCIPAL" aws iam "${write[@]}" 2>&1)" || rc=$?
    if [ "$rc" = "0" ]; then this="allowed"
    elif denied "$out"; then this="refused"
    else this="error: $(flat <<< "${out:-the principal could not be assumed}" | mask)"
    fi
    if [ "$this" = "$last" ]; then same=$((same+1)); else same=1; last="$this"; fi
    [ "$same" -lt 3 ] || { printf '%s\n' "$last"; return 0; }
    sleep 2
  done
  echo "error: nine answers and no three running agreed, the last was $last"
}

TYPES="aws_iam_role aws_iam_role_policy aws_iam_group_policy"
# measure <file>: one line per type and estate, "type estate stated
# measured". Estate A is the principal's own.
measure() {
  local t e side m
  : > "$1"
  for t in $TYPES; do
    for e in a b; do
      if [ "$e" = "a" ]; then side="own"; else side="other"; fi
      m="$(reach "$t" "$e")"
      case "$m" in
        allowed|refused) ;;
        *) fail "$TAG" "the write on estate $e's $t was neither allowed nor refused, so it measures nothing: $m" ;;
      esac
      printf '%s %s %s %s\n' "$t" "$e" "$(stated "$t" "$side")" "$m" >> "$1"
    done
  done
}
show() { awk '{ printf "%-22s estate %s  stated %-8s measured %s\n", $1, toupper($2), $3, $4 }' "$1"; }
# disagreements is the check under test, the same one in both arms: the
# rows whose measured reach is not the stated one.
disagreements() { awk '$3 != $4 { print $1 "." $2 }' "$1"; }

step "1. what the page states"
explain \
  "live/MARKERS.md has a table of what the estate grant reaches for a" \
  "tagged IAM role and for two untaggable children. The six cells are" \
  "read from the page now, so editing the page changes what this run is" \
  "held to."
for t in $TYPES; do
  for side in own other; do
    v="$(stated "$t" "$side")"
    case "$v" in
      allowed|refused) echo "$t, $side estate: $v" | evidence ;;
      *) fail "$TAG" "live/MARKERS.md states no single allowed or refused for $t on the principal's $side estate (read '$v')" ;;
    esac
  done
done
proof "six stated cells."

step "2. two estates, each a role and a group with an inline policy"
for e in a b; do
  write_estate "$e"
  cmd "cd $e && choudoufu init && choudoufu apply -auto-approve"
  logged "fence-init-$e" "$TAG" "init failed for estate $e" -- in_dir "$SMOKE_WORK/$e" chdf init -input=false -no-color
  STARTED="$STARTED $e"
  AOUT="$(cd "$SMOKE_WORK/$e" && chdf apply -auto-approve -input=false -no-color 2>&1)" \
    || fail "$TAG" "apply failed for estate $e: $AOUT"
  grep -qE 'Apply complete! Resources: 4 added' <<< "$AOUT" \
    || fail "$TAG" "the apply of estate $e did not report 4 added: $AOUT"
  [ "$(aws iam list-role-tags --role-name "$(role_of "$e")" --query "Tags[?Key=='tofu-estate'].Value" --output text)" = "$(estate_of "$e")" ] \
    || fail "$TAG" "estate $e's role does not carry its marker"
done
proof "8 created. Each role carries its estate's marker. A group has no tags, and neither does an inline policy."

# The grant: this scenario's three writes on the run's own four parents. The
# resource list is there so that no grant below, the unconditioned one
# included, can reach outside this run.
PARENTS="$(jq -n --arg p "arn:aws:iam::$ACCOUNT" --arg ra "$(role_of a)" --arg rb "$(role_of b)" --arg ga "$(group_of a)" --arg gb "$(group_of b)" \
  '["\($p):role/\($ra)", "\($p):role/\($rb)", "\($p):group/\($ga)", "\($p):group/\($gb)"]')"
FENCED="$(jq -n --argjson r "$PARENTS" --arg e "$(estate_of a)" '
  ["iam:UpdateRoleDescription", "iam:PutRolePolicy", "iam:PutGroupPolicy"] as $w
  | {Version: "2012-10-17", Statement: [
      {Sid: "ActOnThisEstate", Effect: "Allow", Action: $w, Resource: $r, Condition: {StringEquals: {"aws:ResourceTag/tofu-estate": $e}}},
      {Sid: "CreateIntoThisEstate", Effect: "Allow", Action: $w, Resource: $r, Condition: {StringEquals: {"aws:RequestTag/tofu-estate": $e}}}
    ]}')"
aws iam create-role --role-name "$PRINCIPAL" --assume-role-policy-document \
  "{\"Version\":\"2012-10-17\",\"Statement\":[{\"Effect\":\"Allow\",\"Principal\":{\"AWS\":\"arn:aws:iam::$ACCOUNT:root\"},\"Action\":\"sts:AssumeRole\"}]}" >/dev/null \
  || fail "$TAG" "could not create the principal $PRINCIPAL"
REAL_ROLES+=("$PRINCIPAL")

if [ "${BREAK:-0}" = "1" ]; then
  step "BREAK control - the same grant with no conditions; the comparison must refuse it"
  explain \
    "You asked for proof the measurement can fail. The grant names the" \
    "same writes on the same objects with both conditions removed, so AWS" \
    "allows all six. The page says four of those are refused. The" \
    "comparison must name exactly those four."
  install_grant "$(jq '.Statement |= map(del(.Condition))' <<< "$FENCED")" || fail "$TAG" "BREAK: the unconditioned grant never went live"
  measure "$SMOKE_WORK/break.matrix"
  show "$SMOKE_WORK/break.matrix" | evidence
  if grep -q ' refused$' "$SMOKE_WORK/break.matrix"; then
    fail "$TAG" "BREAK: AWS refused a write the unconditioned grant names, so the arm did not remove the fence"
  fi
  WRONG="$(disagreements "$SMOKE_WORK/break.matrix" | tr '\n' ' ')"
  [ "$WRONG" = "aws_iam_role.b aws_iam_role_policy.b aws_iam_group_policy.a aws_iam_group_policy.b " ] \
    || fail "$TAG" "BREAK: the comparison should name the four cells the page calls refused, and named: ${WRONG:-none}"
  proof "caught. With the conditions gone the measured reach is wider than the page, and the comparison names the four rows: $WRONG"
  exit 0
fi

step "3. the reach of estate A's grant, measured"
explain \
  "The principal's grant is the one the page publishes, scoped to this" \
  "run's objects: a tofu-estate condition on the resource's tag, and one" \
  "on the request's. It tries one write per object. The role rows are the" \
  "control: one allowed and one refused shows the fence is up and biting."
install_grant "$FENCED" || fail "$TAG" "the fenced grant never went live"
measure "$SMOKE_WORK/fence.matrix"
show "$SMOKE_WORK/fence.matrix" | evidence
WRONG="$(disagreements "$SMOKE_WORK/fence.matrix" | tr '\n' ' ')"
[ -z "$WRONG" ] || fail "$TAG" "live/MARKERS.md and AWS disagree on: $WRONG- the page is wrong about these cells and needs correcting"
proof "all six cells measure as stated. The inline role policy is fenced through its role's tag. The inline group policy is out of the condition's reach in both estates."

step "4. the grant that does reach a group's policy is wider than an estate"
explain \
  "The page says a principal that can act on an untaggable resource holds" \
  "a grant wider than its condition. Here the principal is given" \
  "PutGroupPolicy by name, with no condition, beside the same fence. It" \
  "must land in both estates' groups while the other estate's role stays" \
  "out of reach."
install_grant "$(jq --argjson r "$PARENTS" '.Statement += [{Sid: "GroupsByName", Effect: "Allow", Action: "iam:PutGroupPolicy", Resource: ($r | map(select(contains(":group/"))))}]' <<< "$FENCED")" \
  || fail "$TAG" "the widened grant never went live"
GA="$(reach aws_iam_group_policy a)"; GB="$(reach aws_iam_group_policy b)"; RB="$(reach aws_iam_role b)"
printf 'aws_iam_group_policy, estate A: %s\naws_iam_group_policy, estate B: %s\naws_iam_role, estate B: %s\n' "$GA" "$GB" "$RB" | evidence
[ "$GA" = "allowed" ] && [ "$GB" = "allowed" ] \
  || fail "$TAG" "the unconditioned statement did not reach both group policies (A: $GA, B: $GB)"
[ "$RB" = "refused" ] || fail "$TAG" "the fence no longer holds estate B's role (read $RB)"
proof "both estates' group policies written by estate A's principal, and estate B's role still refused."

step "5. destroy - exactly what was made"
for e in a b; do
  cmd "cd $e && choudoufu apply -destroy -auto-approve"
  DOUT="$(cd "$SMOKE_WORK/$e" && chdf apply -destroy -auto-approve -input=false -no-color 2>&1)" \
    || fail "$TAG" "apply -destroy failed for estate $e: $DOUT"
  destroyed_exactly "$TAG" 4 "$DOUT"
done
STARTED=""
proof "4 destroyed in each estate. The principal is removed on exit."

echo "  What you watched: one tag-conditioned grant tried on a tagged role,"
echo "  its inline policy and a group's inline policy in two estates, and"
echo "  every answer from AWS matching the table in live/MARKERS.md."
