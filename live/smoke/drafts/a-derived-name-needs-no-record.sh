# a-derived-name-needs-no-record
# CLAIM 48 (aws) - A derived identity needs no record and no local state file. ~3 min.
#
# This proof: two AWS types with no tags argument are found again by the
# identity their configuration and a marked parent compute, and by nothing
# else. An aws_route is its route table's id and its destination; the id is
# minted by EC2 and recovered from the route table's own marker. An
# aws_iam_role_policy is its role's name and its own. Both are applied, the
# record store and the local state file are deleted, and the next plan reads
# `No changes.` from the emulator and the configuration alone.
#
# Claim D1 of #2119. BREAK=1 changes the route's destination in the
# configuration after the store and the local file are gone, so the derivation
# no longer matches the live object. The plan must propose creating the
# derived route and leave the live one alone. The route is the block that
# moves because nothing sweeps for an undeclared aws_route. A renamed
# aws_iam_role_policy would be found under its role and destroyed (#692).
#
# Not yet run, so claim 48 stays a reserved number.

SMOKE_WORK="$SMOKE_WORKROOT/a-derived-name-needs-no-record"
mkdir -p "$SMOKE_WORK"; export SMOKE_WORK
TAG="a-derived-name-needs-no-record"
ESTATE="smoke-aws-derived"
CIDR="10.92.0.0/16"
DEST="0.0.0.0/0"
RENAMED_DEST="198.51.100.0/24"
ROLE="smoke-derived-app"
POLICY="smoke-derived-inline"
RECORDS="$SMOKE_WORK/.tofu-records"
CACHE="$SMOKE_WORK/.terraform/choudoufu-cache.tfstate"

stack_up
export AWS_ENDPOINT_URL="$SMOKE_ENDPOINT"
export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1

write_main() { # <route destination>
  cat > "$SMOKE_WORK/main.tf" <<TF
terraform {
  live {
    estate = "$ESTATE"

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
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  s3_use_path_style           = true
}

resource "aws_vpc" "main" {
  cidr_block = "$CIDR"
}

resource "aws_internet_gateway" "main" {
  vpc_id = aws_vpc.main.id
}

resource "aws_route_table" "main" {
  vpc_id = aws_vpc.main.id
}

resource "aws_route" "out" {
  route_table_id         = aws_route_table.main.id
  destination_cidr_block = "$1"
  gateway_id             = aws_internet_gateway.main.id
}

resource "aws_iam_role" "app" {
  name = "$ROLE"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "ec2.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy" "app" {
  name = "$POLICY"
  role = aws_iam_role.app.name
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = "s3:ListAllMyBuckets"
      Resource = "*"
    }]
  })
}
TF
}
write_main "$DEST"
plan() { ( cd "$SMOKE_WORK" && chdf plan -input=false -no-color 2>&1 ); }

# marked_route_table prints the id of the one route table carrying both of
# this estate's markers, read off EC2.
marked_route_table() {
  local out
  out="$(awsl ec2 describe-route-tables --filters "Name=tag:tofu-estate,Values=$ESTATE" "Name=tag:tofu-address,Values=aws_route_table.main" --query 'RouteTables[].RouteTableId' --output text 2>/dev/null)" || out=""
  printf '%s' "${out%%[[:space:]]*}"
}
routes_to() { # <route table id> <destination>
  awsl ec2 describe-route-tables --route-table-ids "$1" --query "length(RouteTables[0].Routes[?DestinationCidrBlock=='$2'])" --output text
}
role_estate() { awsl iam list-role-tags --role-name "$ROLE" --query "Tags[?Key=='tofu-estate'].Value" --output text; }
role_policies() { awsl iam list-role-policies --role-name "$ROLE" --query 'PolicyNames' --output text; }

step "1. two marked parents, each with a child that takes no tags"
explain \
  "The route table and the role carry this estate's markers. The route" \
  "and the inline policy have no tags argument, so nothing is written on" \
  "either. A route is its route table's id and its destination, and that" \
  "id is EC2's own. An inline policy is its role's name and its own."
cmd "choudoufu init && choudoufu apply -auto-approve"
logged aws-derived-init "$TAG" "init failed" -- in_dir "$SMOKE_WORK" chdf init -input=false -no-color
APPLY_OUT="$(cd "$SMOKE_WORK" && chdf apply -auto-approve -input=false -no-color 2>&1)" \
  || fail "$TAG" "apply failed: $APPLY_OUT"
{ grep -E 'Apply complete!' <<< "$APPLY_OUT" || true; } | evidence
grep -qE 'Apply complete! Resources: 6 added' <<< "$APPLY_OUT" \
  || fail "$TAG" "apply did not report 6 added: $APPLY_OUT"
RTB="$(marked_route_table)"
[ -n "$RTB" ] || fail "$TAG" "no route table carries tofu-estate=$ESTATE and tofu-address=aws_route_table.main"
[ "$(role_estate)" = "$ESTATE" ] || fail "$TAG" "the role does not carry tofu-estate=$ESTATE"
[ "$(routes_to "$RTB" "$DEST")" = "1" ] || fail "$TAG" "the route table has no route to $DEST after the apply"
[ "$(role_policies)" = "$POLICY" ] || fail "$TAG" "the role does not hold the inline policy $POLICY after the apply"
proof "6 created. $RTB and the role $ROLE are marked, the route and the inline policy are present, all read back with the AWS CLI."

step "2. delete the record store and the local state file"
explain \
  "The records under .tofu-records and the local state file under .terraform/ are" \
  "what this tool wrote beside the configuration. With both gone, no" \
  "local file names the route table's id or either child."
cmd "rm -r .tofu-records .terraform/choudoufu-cache.tfstate"
[ -d "$RECORDS" ] \
  || fail "$TAG" "no .tofu-records directory after the apply; the records were written somewhere this scenario is not deleting"
[ -f "$CACHE" ] \
  || fail "$TAG" "no local state file at $CACHE after the apply; it was written somewhere this scenario is not deleting"
rm -rf "$RECORDS" "$CACHE"
LEFT="$(grep -rlF --exclude-dir=providers -e "$RTB" "$SMOKE_WORK" 2>/dev/null || true)"
[ -z "$LEFT" ] || fail "$TAG" "these local files still name the route table's id: $LEFT"
STATES="$(find "$SMOKE_WORK" -name '*.tfstate*' -type f)"
[ -z "$STATES" ] || fail "$TAG" "a state file is still there: $STATES"
[ ! -e "$RECORDS" ] || fail "$TAG" "the record store is still there"
proof "an empty record store, no local state file, and no other local file that names $RTB."

if [ "${BREAK:-0}" = "1" ]; then
  step "BREAK control - change the route's destination; the plan must propose creating it"
  explain \
    "You asked for proof the empty plan is the derivation's. The block now" \
    "routes $RENAMED_DEST and the live route is still $DEST. The" \
    "derived identity matches nothing, so the plan must propose a create" \
    "and leave the live route alone. An empty plan here would mean the" \
    "binding came from somewhere other than the derived identity."
  write_main "$RENAMED_DEST"
  cmd "sed -i 's|$DEST|$RENAMED_DEST|' main.tf && choudoufu plan"
  BOUT="$(plan)" || fail "$TAG" "BREAK: the plan failed: $BOUT"
  printf '%s\n' "$BOUT" > "$SMOKE_WORKROOT/logs/$TAG-break.plan"
  { grep -E '^Plan:|^No changes|will be (created|destroyed)|must be replaced' <<< "$BOUT" || true; } | evidence
  if grep -q "No changes." <<< "$BOUT"; then
    fail "$TAG" "BREAK: the plan is still empty with the route's destination changed - the binding did not come from the derived identity"
  fi
  grep -qE 'aws_route\.out will be created' <<< "$BOUT" \
    || fail "$TAG" "BREAK: the plan does not create aws_route.out: $BOUT"
  grep -qE 'Plan: 1 to add, 0 to change, 0 to destroy' <<< "$BOUT" \
    || fail "$TAG" "BREAK: the plan is not exactly one create (full plan in $SMOKE_WORKROOT/logs/$TAG-break.plan)"
  [ "$(routes_to "$RTB" "$DEST")" = "1" ] || fail "$TAG" "BREAK: the live route to $DEST is gone after a plan"
  proof "caught. A derivation that differs from the live route plans a create, so the unbroken run's empty plan is the derived identity binding and nothing else."
  exit 0
fi

step "3. the replan, from the emulator and the configuration alone"
explain \
  "The plan finds the route table by its marker, composes the route's" \
  "identity from that id and the configured destination, composes the" \
  "policy's from two names, and reads both. If either derivation is" \
  "wrong, its block plans as a create."
cmd "choudoufu plan"
PLAN_OUT="$(plan)" || fail "$TAG" "plan failed: $PLAN_OUT"
{ grep -E '^No changes\.|^Plan:|will be (created|destroyed)|must be replaced' <<< "$PLAN_OUT" || true; } | evidence
grep -q "No changes." <<< "$PLAN_OUT" \
  || fail "$TAG" "the plan with an empty record store and no local state file is not empty: $PLAN_OUT"
proof "No changes., with an empty record store, no local state file, and no tag on either child."

step "4. destroy - exactly what was made"
cmd "choudoufu apply -destroy -auto-approve"
DESTROY_OUT="$(cd "$SMOKE_WORK" && chdf apply -destroy -auto-approve -input=false -no-color 2>&1)" \
  || fail "$TAG" "apply -destroy failed: $DESTROY_OUT"
destroyed_exactly "$TAG" 6 "$DESTROY_OUT"
[ -z "$(marked_route_table)" ] || fail "$TAG" "the route table still exists after the destroy"
if awsl iam get-role --role-name "$ROLE" >/dev/null 2>&1; then
  fail "$TAG" "the role still exists after the destroy"
fi
proof "6 destroyed, the route table and the role gone when read back with the AWS CLI."

echo "  What you watched: a route and an inline policy, neither of which"
echo "  can hold a tag, found again with the record store and the local state file"
echo "  both gone. The parents were found by their markers, and each child"
echo "  by the identity its configuration composes from its parent."
