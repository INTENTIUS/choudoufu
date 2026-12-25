# a-parent-proves-no-child
# CLAIM 49 (aws) - A parent's marker never proves its child exists. ~4 min.
#
# This proof: a route table and an IAM role carry the estate's markers, and
# each has a child that takes no tags: an aws_route and an
# aws_iam_role_policy. Both children are deleted out of band with the AWS
# CLI. The next plan must propose exactly the two creates while both
# parents stand and stay marked, and the apply must put both children back.
# A child is read for itself on every plan.
#
# Claim D2 of #2119. BREAK=1 runs the identical deletes and plans them with
# a choudoufu rebuilt to make the mistake: when a child's read comes back
# absent and a parent of it was read live this run, the child is taken as
# present, with the attributes the local state file last held. That plan reads
# `No changes.`, and the check step 3 uses must refuse it. The binary is
# built with go build -overlay, so the source tree is never touched; the
# control needs this checkout and Go.
#
# Not yet run, so claim 49 stays a reserved number.

SMOKE_WORK="$SMOKE_WORKROOT/a-parent-proves-no-child"
mkdir -p "$SMOKE_WORK"; export SMOKE_WORK
TAG="a-parent-proves-no-child"
ESTATE="smoke-aws-parent"
CIDR="10.93.0.0/16"
DEST="0.0.0.0/0"
ROLE="smoke-parent-app"
POLICY="smoke-parent-inline"
CACHE="$SMOKE_WORK/.terraform/choudoufu-cache.tfstate"

BROKEN_BIN=""
if [ "${BREAK:-0}" = "1" ]; then
  [ -z "${CHOUDOUFU_BIN:-}${CHOUDOUFU_VERSION:-}" ] \
    || fail "$TAG" "BREAK=1 rebuilds choudoufu from this checkout; it cannot break CHOUDOUFU_BIN or CHOUDOUFU_VERSION. Unset them and run it again with Go installed."
  command -v go >/dev/null 2>&1 || fail "$TAG" "BREAK=1 needs Go to build the broken binary"
  SRC="$ROOT/internal/live/projection/build.go"
  mkdir -p "$SMOKE_WORK/break"
  python3 - "$SRC" "$SMOKE_WORK/break/build.go" <<'PYEOF'
import sys
src = open(sys.argv[1]).read()
old = "\tswitch status {\n\tcase statusAbsent:\n\t\t// GitHub issue #596, before the omission below is allowed to stand:\n"
assert src.count(old) == 1, "the break patch no longer matches builder.materialize's absent case"
new = '''	// BREAK: a parent read live this run is taken as proof of its child.
	if status == statusAbsent && !w.undeclared && b.opts.StateCache != nil {
		if is := b.opts.StateCache.ResourceInstance(addr); is != nil && is.HasCurrent() {
			for _, dep := range is.Current.Dependencies {
				parent := dep.Resource.Instance(addrs.NoKey).Absolute(addr.Module)
				if _, live := b.live[parent.String()]; !live {
					continue
				}
				if cached, err := is.Current.Decode(schema.Block.ImpliedType()); err == nil {
					obj, status = cached, statusMaterialized
				}
				break
			}
		}
	}

'''
open(sys.argv[2], "w").write(src.replace(old, new + old))
PYEOF
  [ -s "$SMOKE_WORK/break/build.go" ] || fail "$TAG" "the break patch did not apply to $SRC, so this arm would test the real binary"
  printf '{"Replace":{"%s":"%s"}}\n' "$SRC" "$SMOKE_WORK/break/build.go" > "$SMOKE_WORK/break/overlay.json"
  ( cd "$ROOT" && env -u PWD go build -overlay "$SMOKE_WORK/break/overlay.json" -o "$SMOKE_WORK/break/choudoufu" ./cmd/choudoufu ) \
    || fail "$TAG" "the broken binary did not build"
  BROKEN_BIN="$SMOKE_WORK/break/choudoufu"
fi

stack_up
export AWS_ENDPOINT_URL="$SMOKE_ENDPOINT"
export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1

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
  destination_cidr_block = "$DEST"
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
role_marker() { awsl iam list-role-tags --role-name "$ROLE" --query "Tags[?Key=='$1'].Value" --output text; }
role_policy_count() { awsl iam list-role-policies --role-name "$ROLE" --query "length(PolicyNames[?@=='$POLICY'])" --output text; }
# parents_marked fails the run unless both parents are the ones the apply
# made and both still carry this estate's markers.
parents_marked() { # <when>
  [ "$(marked_route_table)" = "$RTB" ] || fail "$TAG" "$1: the route table $RTB no longer carries this estate's markers"
  [ "$(role_marker tofu-estate)" = "$ESTATE" ] && [ "$(role_marker tofu-address)" = "aws_iam_role.app" ] \
    || fail "$TAG" "$1: the role $ROLE no longer carries this estate's markers"
}
# recreates_both is the check under test, the same one in both arms: the
# plan is the two children's creates and nothing else.
recreates_both() { # <plan output>
  ! grep -q "No changes." <<< "$1" \
    && grep -qE 'aws_route\.out will be created' <<< "$1" \
    && grep -qE 'aws_iam_role_policy\.app will be created' <<< "$1" \
    && grep -qE 'Plan: 2 to add, 0 to change, 0 to destroy' <<< "$1"
}

step "1. two marked parents, each with a child that takes no tags"
explain \
  "The route table and the role carry this estate's markers. The route" \
  "and the inline policy have no tags argument, so neither can say whose" \
  "it is. Each is found by the identity its parent and its configuration" \
  "compose."
cmd "choudoufu init && choudoufu apply -auto-approve"
logged aws-parent-init "$TAG" "init failed" -- in_dir "$SMOKE_WORK" chdf init -input=false -no-color
APPLY_OUT="$(cd "$SMOKE_WORK" && chdf apply -auto-approve -input=false -no-color 2>&1)" \
  || fail "$TAG" "apply failed: $APPLY_OUT"
{ grep -E 'Apply complete!' <<< "$APPLY_OUT" || true; } | evidence
grep -qE 'Apply complete! Resources: 6 added' <<< "$APPLY_OUT" \
  || fail "$TAG" "apply did not report 6 added: $APPLY_OUT"
RTB="$(marked_route_table)"
[ -n "$RTB" ] || fail "$TAG" "no route table carries tofu-estate=$ESTATE and tofu-address=aws_route_table.main"
parents_marked "after the apply"
[ "$(routes_to "$RTB" "$DEST")" = "1" ] || fail "$TAG" "the route table has no route to $DEST after the apply"
[ "$(role_policy_count)" = "1" ] || fail "$TAG" "the role does not hold the inline policy $POLICY after the apply"
proof "6 created. $RTB and the role $ROLE are marked, the route and the inline policy are present, all read back with the AWS CLI."

step "2. delete both children out of band"
explain \
  "Someone deletes the route and the inline policy with the AWS CLI." \
  "Neither parent is touched, and both keep their markers. The records" \
  "and the local state file still name both children."
cmd "aws ec2 delete-route --route-table-id $RTB --destination-cidr-block $DEST"
awsl ec2 delete-route --route-table-id "$RTB" --destination-cidr-block "$DEST" >/dev/null \
  || fail "$TAG" "could not delete the route"
cmd "aws iam delete-role-policy --role-name $ROLE --policy-name $POLICY"
awsl iam delete-role-policy --role-name "$ROLE" --policy-name "$POLICY" >/dev/null \
  || fail "$TAG" "could not delete the inline policy"
[ "$(routes_to "$RTB" "$DEST")" = "0" ] || fail "$TAG" "the route to $DEST is still there after its delete"
[ "$(role_policy_count)" = "0" ] || fail "$TAG" "the inline policy is still there after its delete"
parents_marked "after the deletes"
echo "routes to $DEST on $RTB: 0; inline policies named $POLICY on $ROLE: 0; both parents marked for $ESTATE" | evidence
proof "both children gone, both parents present and still marked."

if [ "${BREAK:-0}" = "1" ]; then
  step "BREAK control - plan with a binary that infers a child from its parent"
  explain \
    "You asked for proof this check can fail. The binary planning now was" \
    "rebuilt from this checkout with one change: a child whose read comes" \
    "back absent is taken as present when its parent was read live. It" \
    "must read No changes over two missing children, and the check that" \
    "step 3 applies must refuse that plan."
  [ -f "$CACHE" ] || fail "$TAG" "BREAK: no local state file at $CACHE, so the broken binary has nothing to infer a child's attributes from"
  cmd "choudoufu-that-infers plan"
  BOUT="$( TOFU="$BROKEN_BIN"; plan )" || fail "$TAG" "BREAK: the broken binary's plan failed: $BOUT"
  printf '%s\n' "$BOUT" > "$SMOKE_WORKROOT/logs/$TAG-break.plan"
  { grep -E '^Plan:|^No changes|will be (created|destroyed)|must be replaced' <<< "$BOUT" || true; } | evidence
  grep -q "No changes." <<< "$BOUT" \
    || fail "$TAG" "BREAK: the broken binary did not read No changes, so it is not the mistake this control stands for (full plan in $SMOKE_WORKROOT/logs/$TAG-break.plan)"
  if recreates_both "$BOUT"; then
    fail "$TAG" "BREAK: the check accepted a plan that proposes nothing with both children deleted"
  fi
  proof "caught. A plan that infers the children from their parents reads No changes with both deleted, and the check refuses it."
  exit 0
fi

step "3. the next plan reads each child for itself"
explain \
  "A plan that took a marked parent as proof of its children would read" \
  "No changes here. Each child is read at its own identity, both are" \
  "missing, so the plan must propose creating both and nothing else."
cmd "choudoufu plan"
POUT="$(plan)" || fail "$TAG" "plan failed: $POUT"
printf '%s\n' "$POUT" > "$SMOKE_WORKROOT/logs/$TAG.plan"
{ grep -E '^Plan:|^No changes|will be (created|destroyed)|must be replaced' <<< "$POUT" || true; } | evidence
recreates_both "$POUT" \
  || fail "$TAG" "the plan is not exactly the two deleted children's creates (full plan in $SMOKE_WORKROOT/logs/$TAG.plan)"
parents_marked "after the plan"
proof "two creates, one per deleted child, and no change to either marked parent."

step "4. apply - the children come back, the parents stay marked"
cmd "choudoufu apply -auto-approve"
APPLY2="$(cd "$SMOKE_WORK" && chdf apply -auto-approve -input=false -no-color 2>&1)" \
  || fail "$TAG" "apply failed: $APPLY2"
{ grep -E 'Apply complete!' <<< "$APPLY2" || true; } | evidence
grep -qE 'Resources: 2 added, 0 changed, 0 destroyed' <<< "$APPLY2" \
  || fail "$TAG" "apply did not add exactly the two children: $APPLY2"
[ "$(routes_to "$RTB" "$DEST")" = "1" ] || fail "$TAG" "the route is not back"
[ "$(role_policy_count)" = "1" ] || fail "$TAG" "the inline policy is not back"
parents_marked "after the second apply"
REPLAN="$(plan)" || fail "$TAG" "the replan failed: $REPLAN"
grep -q "No changes." <<< "$REPLAN" || fail "$TAG" "the replan after the recreate is not empty: $REPLAN"
proof "both children recreated under the same two parents, and the replan empty."

step "5. destroy - exactly what was made"
cmd "choudoufu apply -destroy -auto-approve"
DESTROY_OUT="$(cd "$SMOKE_WORK" && chdf apply -destroy -auto-approve -input=false -no-color 2>&1)" \
  || fail "$TAG" "apply -destroy failed: $DESTROY_OUT"
destroyed_exactly "$TAG" 6 "$DESTROY_OUT"
proof "6 destroyed."

echo "  What you watched: a route and an inline policy deleted under parents"
echo "  that stayed marked, and the next plan proposing both back. A marker"
echo "  answers for the object that carries it and nothing below it."
