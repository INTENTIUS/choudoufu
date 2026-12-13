// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"strings"
	"testing"
)

// The folder -pairs-from runs in: a for_each, a count, a module and a block
// whose for_each reads another block's attributes.
var pairsFromFolder = map[string]string{
	"main.tf": `
variable "env" {
  default = "stage"
}

locals {
  channels = toset(["email", "sms"])
}

resource "aws_sqs_queue" "outbox" {
  for_each = local.channels
  name     = "qfl-${var.env}-notify-${each.key}"
}

resource "aws_instance" "web" {
  count = 2
}

module "net" {
  source = "./net"
}

resource "aws_sqs_queue_policy" "outbox" {
  for_each  = { for k, q in aws_sqs_queue.outbox : k => q.url }
  queue_url = each.value
  policy    = "{}"
}
`,
	"net/main.tf": `
resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}
`,
}

func selectFrom(t *testing.T, logs ...string) PairsSelection {
	t.Helper()
	cfg := loadIDsConfig(t, pairsFromFolder)
	var readings []PairsReading
	for i, l := range logs {
		r, err := ReadPairsFile([]string{"a.log", "b.log", "c.log"}[i], []byte(l))
		if err != nil {
			t.Fatal(err)
		}
		readings = append(readings, r)
	}
	return SelectDeclared(context.Background(), cfg, readings)
}

func pairAddrs(ps []Pair) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Address+"="+p.ID)
	}
	return strings.Join(out, " ")
}

// A CI log of several folders: only the addresses this folder declares are
// taken, module paths, for_each keys and count indexes included. The rest
// are counted, by line and by address, and never taken.
func TestSelectDeclared_multiFolderLog(t *testing.T) {
	sel := selectFrom(t, `== network
module.net.aws_vpc.main: Creation complete after 2s [id=vpc-0net]
aws_vpc.main: Creation complete after 2s [id=vpc-0other]
module.net.aws_vpc.main: Refreshing state... [id=vpc-0net]
aws_instance.web[1]: Creation complete after 9s [id=i-0one]
aws_instance.web[2]: Creation complete after 9s [id=i-0two]
== notifications
aws_sqs_queue.outbox["email"]: Creation complete after 26s [id=https://sqs/qfl-stage-notify-email]
aws_sqs_queue.outbox["push"]: Creation complete after 26s [id=https://sqs/qfl-stage-notify-push]
== identity
aws_iam_role.app: Creation complete after 1s [id=app]
aws_iam_role.app: Refreshing state... [id=app]
module.other.aws_vpc.main: Creation complete after 1s [id=vpc-0mod]
`)
	if got, want := pairAddrs(sel.Pairs), `module.net.aws_vpc.main=vpc-0net aws_instance.web[1]=i-0one aws_sqs_queue.outbox["email"]=https://sqs/qfl-stage-notify-email`; got != want {
		t.Errorf("pairs = %s\nwant    %s", got, want)
	}
	// aws_vpc.main, web[2] (count is 2), outbox["push"] (no such key),
	// aws_iam_role.app twice, module.other's vpc.
	if sel.UndeclaredLines != 6 || sel.UndeclaredAddresses != 5 {
		t.Errorf("undeclared = %d lines, %d addresses; want 6 and 5", sel.UndeclaredLines, sel.UndeclaredAddresses)
	}
	if len(sel.Ambiguous) != 0 || len(sel.Undetermined) != 0 {
		t.Errorf("ambiguous %+v, undetermined %+v; want none", sel.Ambiguous, sel.Undetermined)
	}
}

// Two deployments of this folder in one log name each address with two
// ids: none of them is taken, and each address is reported once. The same
// id named again (a refresh, then a modify) is one id. An address the folder
// does not declare is counted as undeclared, even when its ids clash.
func TestSelectDeclared_twoDeploymentsClash(t *testing.T) {
	sel := selectFrom(t, `== notifications (stage)
aws_sqs_queue.outbox["email"]: Creation complete after 26s [id=https://sqs/qfl-stage-notify-email]
aws_sqs_queue.outbox["sms"]: Creation complete after 26s [id=https://sqs/qfl-stage-notify-sms]
aws_cloudwatch_log_group.sender["sms"]: Creation complete after 1s [id=/qfl-stage/notify/sms]
module.net.aws_vpc.main: Refreshing state... [id=vpc-0net]
module.net.aws_vpc.main: Modifications complete after 1s [id=vpc-0net]
== notifications (prod)
aws_sqs_queue.outbox["email"]: Creation complete after 25s [id=https://sqs/qfl-prod-notify-email]
aws_sqs_queue.outbox["sms"]: Creation complete after 25s [id=https://sqs/qfl-prod-notify-sms]
aws_cloudwatch_log_group.sender["sms"]: Creation complete after 0s [id=/qfl-prod/notify/sms]
`)
	if got, want := pairAddrs(sel.Pairs), "module.net.aws_vpc.main=vpc-0net"; got != want {
		t.Errorf("pairs = %s, want %s", got, want)
	}
	if len(sel.Pairs) == 1 && sel.Pairs[0].From != "log:a.log:6" {
		t.Errorf("the repeated id's pair is from %s, want the last line naming it", sel.Pairs[0].From)
	}
	if len(sel.Ambiguous) != 2 {
		t.Fatalf("ambiguous = %+v, want outbox email and sms", sel.Ambiguous)
	}
	for i, addr := range []string{`aws_sqs_queue.outbox["email"]`, `aws_sqs_queue.outbox["sms"]`} {
		a := sel.Ambiguous[i]
		if a.Address != addr || len(a.IDs) != 2 || !strings.Contains(a.IDs[0], "stage") || !strings.Contains(a.IDs[1], "prod") || a.From != "log:a.log" {
			t.Errorf("ambiguous[%d] = %+v, want %s with its stage and prod ids", i, a, addr)
		}
	}
	if sel.UndeclaredLines != 2 || sel.UndeclaredAddresses != 1 {
		t.Errorf("undeclared = %d lines, %d addresses; want the log group's 2 and 1", sel.UndeclaredLines, sel.UndeclaredAddresses)
	}
}

// A log with nothing for this folder takes nothing, and counts every line.
func TestSelectDeclared_nothingForThisFolder(t *testing.T) {
	sel := selectFrom(t, `aws_iam_role.app: Creation complete after 1s [id=app]
aws_s3_bucket.logs: Refreshing state... [id=acme-logs]
data.aws_caller_identity.current: Read complete after 0s [id=000000000000]
`)
	if len(sel.Pairs) != 0 || sel.UndeclaredLines != 2 || sel.UndeclaredAddresses != 2 {
		t.Errorf("selection = %+v, want no pair and 2 undeclared lines", sel)
	}
	var buf strings.Builder
	if err := WritePairs(&buf, sel.Pairs); err != nil {
		t.Fatal(err)
	}
	if _, err := ParsePairs("printed", strings.NewReader(buf.String())); err != nil {
		t.Errorf("an empty selection prints a file that does not parse: %s\n%s", err, buf.String())
	}
}

// An address on a block whose for_each cannot be expanded from
// configuration is not known to be declared: it is not taken, and it is
// named with the reason.
func TestSelectDeclared_undeterminedIsNotTaken(t *testing.T) {
	sel := selectFrom(t, `aws_sqs_queue_policy.outbox["email"]: Creation complete after 1s [id=https://sqs/qfl-stage-notify-email]
`)
	if len(sel.Pairs) != 0 || sel.UndeterminedLines != 1 || len(sel.Undetermined) != 1 || sel.Undetermined[0].Address != `aws_sqs_queue_policy.outbox["email"]` || !strings.Contains(sel.Undetermined[0].Reason, "for_each") {
		t.Errorf("selection = %+v, want the policy undetermined and not taken", sel)
	}
}

// Two log files, each of one deployment, are read one by one: each is
// unambiguous alone, and their disagreement is printed as both lines, which
// the pairs file parser refuses until a person removes one.
func TestSelectDeclared_twoFilesDisagree(t *testing.T) {
	sel := selectFrom(t,
		`aws_instance.web[0]: Creation complete after 9s [id=i-0stage]`+"\n",
		`aws_instance.web[0]: Creation complete after 9s [id=i-0prod]`+"\n",
	)
	if got, want := pairAddrs(sel.Pairs), "aws_instance.web[0]=i-0stage aws_instance.web[0]=i-0prod"; got != want {
		t.Errorf("pairs = %s, want %s", got, want)
	}
}

// A log names a generated value with an id that is not its value: a
// random_password logs id "none". Its lines are never a pair, from a log or
// from show -json, and are counted.
func TestSelectDeclared_generatedValuesAreNeverTaken(t *testing.T) {
	sel := selectFrom(t, `random_password.webhook_signing: Creation complete after 0s [id=none]
random_password.webhook_signing: Refreshing state... [id=none]
module.net.aws_vpc.main: Creation complete after 2s [id=vpc-0net]
`)
	if got, want := pairAddrs(sel.Pairs), "module.net.aws_vpc.main=vpc-0net"; got != want {
		t.Errorf("pairs = %s, want %s", got, want)
	}
	if sel.GeneratedLines != 2 || sel.UndeclaredLines != 0 {
		t.Errorf("generated %d, undeclared %d; want 2 and 0", sel.GeneratedLines, sel.UndeclaredLines)
	}

	cfg := loadIDsConfig(t, pairsFromFolder)
	r, err := ReadPairsFile("show.json", []byte(`{"values":{"root_module":{"resources":[
{"address":"random_password.webhook_signing","mode":"managed","values":{"id":"none"}},
{"address":"aws_instance.web[0]","mode":"managed","values":{"id":"i-0abc"}}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	sel = SelectDeclared(context.Background(), cfg, []PairsReading{r})
	if got, want := pairAddrs(sel.Pairs), "aws_instance.web[0]=i-0abc"; got != want || sel.GeneratedLines != 1 {
		t.Errorf("show -json: pairs = %s (want %s), generated %d (want 1)", got, want, sel.GeneratedLines)
	}
}
