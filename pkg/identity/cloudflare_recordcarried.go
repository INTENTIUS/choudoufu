// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package identity

// CloudflareRecordCarriedReason is why every type in
// [CloudflareRecordCarriedTypes] reaches the record rung, worded as
// [MarkerlessReason] is for AWS.
const CloudflareRecordCarriedReason = "the type has no tags map a marker could ride on, and its id is minted by Cloudflare " +
	"inside an account or a zone, so no marker can name it and the estate's record is what finds it again"

// RecordCarriedImportID is the import string of a record-carried type,
// composed from the applied object's own attributes.
type RecordCarriedImportID struct {
	// Separator joins the segments.
	Separator string
	// Parts are the segments in order. Each names the attribute that
	// supplies it; a segment with several names is whichever one of them
	// the object carries, and the import refuses when it carries none or
	// more than one.
	Parts [][]string
	// Literals is, by attribute, a constant segment written before that
	// attribute's value when the attribute supplies an any-of segment:
	// Cloudflare's "accounts/<account_id>" or "zones/<zone_id>" scope.
	Literals map[string]string
}

// CloudflareRecordCarriedTypes is the approved Cloudflare identity row
// table: the types of the Cloudflare cold-start estate, each admitted as
// record-carried BY DECLARATION with the import string the
// cloudflare/cloudflare v5 provider accepts. No Cloudflare schema serves a
// resource identity, and none of these types has a tags map, so the record
// is the only rung that can hold their ownership; [IsMarkerless] answers
// true for a member, and [LocatedType] admits it when a record_store is
// declared.
//
// Each grammar was checked against the import ids the estate's own run
// paired from the lister's cloudIds, and each attribute against the
// provider schema: a top-level string, never sensitive. Moving a type in
// or out, or changing a grammar, is a ruling.
var CloudflareRecordCarriedTypes = map[string]RecordCarriedImportID{
	"cloudflare_d1_database":                     cfAccountScoped("id"),
	"cloudflare_dns_record":                      cfZoneScoped("id"),
	"cloudflare_list":                            cfAccountScoped("id"),
	"cloudflare_queue":                           cfAccountScoped("queue_id"),
	"cloudflare_queue_consumer":                  cfAccountScoped("queue_id", "consumer_id"),
	"cloudflare_r2_bucket":                       cfAccountScoped("name", "jurisdiction"),
	"cloudflare_r2_custom_domain":                cfAccountScoped("bucket_name", "domain"),
	"cloudflare_ruleset":                         cfEitherScoped("id"),
	"cloudflare_workers_cron_trigger":            cfAccountScoped("script_name"),
	"cloudflare_workers_custom_domain":           cfAccountScoped("id"),
	"cloudflare_workers_kv":                      cfAccountScoped("namespace_id", "key_name"),
	"cloudflare_workers_kv_namespace":            cfAccountScoped("id"),
	"cloudflare_workers_route":                   cfZoneScoped("id"),
	"cloudflare_workers_script":                  cfAccountScoped("script_name"),
	"cloudflare_workers_script_subdomain":        cfAccountScoped("script_name"),
	"cloudflare_zero_trust_access_application":   cfEitherScoped("id"),
	"cloudflare_zero_trust_access_group":         cfEitherScoped("id"),
	"cloudflare_zero_trust_access_service_token": cfEitherScoped("id"),
	"cloudflare_zero_trust_tunnel_cloudflared":   cfAccountScoped("id"),
}

// cfAccountScoped is "<account_id>/<rest>...".
func cfAccountScoped(rest ...string) RecordCarriedImportID {
	return cfScoped([]string{"account_id"}, nil, rest)
}

// cfZoneScoped is "<zone_id>/<rest>...".
func cfZoneScoped(rest ...string) RecordCarriedImportID {
	return cfScoped([]string{"zone_id"}, nil, rest)
}

// cfEitherScoped is "accounts/<account_id>/<rest>..." or
// "zones/<zone_id>/<rest>...", by which of the two the object carries.
func cfEitherScoped(rest ...string) RecordCarriedImportID {
	return cfScoped([]string{"account_id", "zone_id"}, map[string]string{"account_id": "accounts", "zone_id": "zones"}, rest)
}

func cfScoped(scope []string, literals map[string]string, rest []string) RecordCarriedImportID {
	parts := [][]string{scope}
	for _, r := range rest {
		parts = append(parts, []string{r})
	}
	return RecordCarriedImportID{Separator: "/", Parts: parts, Literals: literals}
}
