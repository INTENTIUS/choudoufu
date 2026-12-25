// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package lint

import (
	"fmt"
	"sort"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/strict"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/pkg/staterecord"
)

// checkLiveStrict validates the optional strict block nested in a live block,
// GitHub issue #365's profile toggles.
//
// Three things live here. marker_repair is checked below and secrets by
// [checkStrictSecrets], both of which need nothing but the block itself; the
// `markers "record"` selection is checked by [checkStrictMarkers], which
// runs once over the whole configuration because half of what it has to say
// needs the module tree and the provider schemas.
//
// # marker_repair, and what makes a setting implemented
//
// A value outside internal/live/strict's vocabulary is a typo. A value
// inside it whose mechanism this build does not have is the more interesting
// case, and it is refused rather than accepted for the reason
// [strict.Implemented] spells out: accepting a setting that says "leave the
// tags alone" while the ordinary plan carried on writing markers would tell
// an operator their estate was safe from this tool when it was not. A
// refusal is loud and reversible (HANDOFF.md, "The safety rule"); a setting
// that does nothing is silent and misleading.
//
// "never" is the one whose answer moved in slice 2, and it moved because it
// acquired a mechanism rather than because the bar was lowered. In this
// codebase nothing repairs a marker directly - see [strict.Implemented] -
// so "never" can only ever mean one thing: honour lifecycle { ignore_changes }
// over the marker tags the way stock honours it, instead of refusing it. That
// is safe exactly where the instance has another identity source, which is
// what a `markers "record"` selection gives it. So "never" is implemented
// WITH such a selection and unimplemented without one
// ([strict.ImplementedWithSelection]), and the boundary is not a thing an
// operator has to read a document to find: [checkIgnoreChanges] keeps firing
// on every resource the selection does not cover, so an estate-wide "never"
// meets the limit at the first resource it does not reach, loudly.
//
// The default is untouched by all of this. An omitted argument - and an
// absent strict block, which is every configuration written before it
// existed - resolves to [strict.DefaultMarkerRepair], today's behavior, and
// is not checked at all. So is `marker_repair = "repair"` written out by
// hand, which must mean exactly the same thing as omitting it; #101 is the
// standing lesson there, where writing a documented default by hand was a
// lint error while omitting it was clean.
//
// This rule follows checkLivePolicy's module handling rather than inventing
// its own: a live block does decode in a child module, nothing outside the
// root's block is acted on, and the conservative direction is to fire on
// whatever is found. The silent half is tracked with the other child-module
// silent-ignores on issue #104.
func checkLiveStrict(mod *configs.Module, path addrs.Module, issues *[]Issue) {
	if mod.Live == nil || mod.Live.Strict == nil {
		return
	}
	st := mod.Live.Strict

	checkStrictSecrets(st, path, issues)
	checkStrictSecretsSSM(mod, st, path, issues)
	checkStrictNoSourceCreate(st, path, issues)
	checkStrictProviderChange(st, path, issues)

	if !st.MarkerRepairSet {
		// An omitted argument resolves to strict.DefaultMarkerRepair, which
		// is today's behavior by construction. Nothing to check.
		return
	}

	// Whether the block carries a selection at all, which is what decides
	// which of the two implemented-sets applies. "Non-empty" rather than
	// "present": a markers block naming no type and no address narrows
	// nothing, so it can no more give "never" a mechanism than an absent one
	// could. [checkStrictMarkers] refuses that block on its own account.
	selected := !selectionIn(mod).Empty()

	repair := strict.MarkerRepair(st.MarkerRepair)
	switch {
	case strict.ImplementedWithSelection(repair) && selected:
		// A setting whose mechanism reaches the resources this block
		// selects. See this function's doc comment.
	case strict.Implemented(repair):
		// The default, written out. Same run as omitting it.
	case strict.Valid(repair):
		*issues = append(*issues, Issue{
			Rule:      RuleStrictMarkerRepair,
			Construct: fmt.Sprintf("strict.marker_repair = %q", st.MarkerRepair),
			Module:    path,
			Detail:    unimplementedRepairDetail(strict.MarkerRepair(st.MarkerRepair)),
			Subject:   st.MarkerRepairRange,
		})
	default:
		*issues = append(*issues, Issue{
			Rule:      RuleStrictMarkerRepair,
			Construct: fmt.Sprintf("strict.marker_repair = %q", st.MarkerRepair),
			Module:    path,
			Detail: fmt.Sprintf(
				"%q is not a marker_repair setting. Valid settings: %s, of which this build implements %s. "+
					"Omitting the argument means %q, which is what every configuration written before the strict "+
					"block existed gets.",
				st.MarkerRepair, strict.Names(), strict.ImplementedNames(), strict.DefaultMarkerRepair,
			),
			Subject: st.MarkerRepairRange,
		})
	}
}

// checkStrictSecrets validates the strict block's secrets argument: GitHub
// issue #365's first principle, "no secrets stored by the tool", turned into
// a setting whose default is stock OpenTofu's own behavior.
//
// There is one shape to refuse here and it is a typo, plus the pin. Unlike
// marker_repair, every setting this fork's schema defines is implemented:
// [strict.Store] is what every layer does when the argument is omitted,
// [strict.Refuse] is what every layer did before the argument existed, and
// [strict.SSM] has its write path since GitHub issue #2393. What "ssm" needs
// from the rest of the live block is [checkStrictSecretsSSM]'s question.
//
// The default written out by hand is clean, for GitHub issue #101's standing
// reason: `secrets = "store"` must mean exactly what omitting it means, or
// an operator who documents their intent in their own configuration is
// punished for it. That is not a special case below - both valid spellings
// take the same silent branch - and TestCheck's "strict secrets, the default
// written out explicitly" case is what holds it there, beside the same case
// for marker_repair.
//
// # Why a typo is a refusal rather than a warning
//
// The two settings are opposites, and every spelling that is neither is a
// question this package cannot answer: `secrets = "none"` could plausibly be
// read as either. Resolving it to the default would run the operator's
// estate under the setting they were trying to change; resolving it to
// [strict.Refuse] would refuse types they never asked to refuse. Saying so
// is the only answer that is not a guess.
func checkStrictSecrets(st *configs.LiveStrict, path addrs.Module, issues *[]Issue) {
	if !st.SecretsSet {
		// An omitted argument resolves to strict.SecretsDefault() in
		// identity.SecretsFor, which every layer reads - strict.DefaultSecrets,
		// or strict.PinnedSecrets() if the environment has pinned the strict
		// profile. Either way it is silent: nothing here relaxes anything, so
		// nothing to check.
		return
	}
	if strict.SecretsValid(strict.Secrets(st.Secrets)) {
		if detail := strict.PinRefusal("secrets", st.Secrets); detail != "" {
			*issues = append(*issues, Issue{
				Rule:      RuleStrictSecrets,
				Construct: fmt.Sprintf("strict.secrets = %q", st.Secrets),
				Module:    path,
				Detail:    detail,
				Subject:   st.SecretsRange,
			})
			return
		}
		if !strict.SecretsImplemented(strict.Secrets(st.Secrets)) {
			*issues = append(*issues, Issue{
				Rule:      RuleStrictSecrets,
				Construct: fmt.Sprintf("strict.secrets = %q", st.Secrets),
				Module:    path,
				Detail:    unimplementedSecretsDetail(strict.Secrets(st.Secrets)),
				Subject:   st.SecretsRange,
			})
		}
		return
	}
	*issues = append(*issues, Issue{
		Rule:      RuleStrictSecrets,
		Construct: fmt.Sprintf("strict.secrets = %q", st.Secrets),
		Module:    path,
		Detail: fmt.Sprintf(
			"%q is not a secrets setting. Valid settings: %s. %q, which is what omitting the argument means, "+
				"keeps the secret material a configuration generates or sets the way stock OpenTofu keeps it - "+
				"in the estate's record store rather than in a state file, with its sensitivity travelling "+
				"beside it. %q is two refusals: a secret-generating logical type is refused outright, and a "+
				"sensitive settable argument is left out of its record. It does not reach the local state file, or a "+
				"terraform_data or null_resource the configuration hands a secret. Neither setting can make a write-only "+
				"attribute recordable - the plugin protocol forbids a provider ever returning one, so no "+
				"stored value could be checked against the object it describes.",
			st.Secrets, strict.SecretsNames(), strict.DefaultSecrets, strict.Refuse,
		),
		Subject: st.SecretsRange,
	})
}

// unimplementedSecretsDetail is the sentence for a secrets setting this
// fork's schema defines and this build cannot act on. It is
// [unimplementedRepairDetail]'s twin. No setting reaches it today: "ssm"
// did until its write path landed (GitHub issue #2393), and the branch stays
// so the next setting added to the vocabulary before its mechanism is
// refused rather than silently accepted.
func unimplementedSecretsDetail(v strict.Secrets) string {
	return fmt.Sprintf(
		"%q is a secrets setting this fork's schema defines and this build does not implement. Accepting it "+
			"would report the estate's secrets as handled one way while this build went on handling them "+
			"another, so it is refused instead. Settings this build implements: %s.",
		v, strict.SecretsImplementedNames(),
	)
}

// checkStrictSecretsSSM validates the arrangement `strict { secrets = "ssm" }`
// stands on: GitHub issue #1515, splitting #1244's section 3.
//
// [checkStrictSecrets] has already said whether the spelling is in the
// vocabulary. This function assumes it is and asks the next question, which
// that one cannot: "ssm" is the only secrets setting that needs anything
// else in the live block to be true, and everything it needs is somewhere
// else - a nested block, and the record_store the reference is committed
// with. Five shapes are refused and each is somebody's whole arrangement
// being wrong, so all five are refusals rather than warnings. The fifth,
// an AWS managed key by its alias, is also refused at first contact, but
// that is after the apply (see its own comment below).
//
// # Why the record store is checked here rather than at the store
//
// Because a run that reached the store has already written parameters. The
// whole of ruling 1 is that S3's If-Match decides the race: a secret value
// goes to a new SSM name with Overwrite false, and the record's
// compare-and-swap is what commits the reference to it. A local directory
// and a Kubernetes Secret have no If-Match, so under either of them the
// reference is written by something that cannot fail on a concurrent write,
// and the loser's record ends up naming a parameter the winner deleted. The
// estate would look configured and would lose a secret to the first race.
// Refusing at the configuration, before the first parameter exists, is the
// same "refuse before the first write, never a half-written store" shape
// GitHub issue #1309's capacity refusal has.
//
// # Why an ssm block under any other setting is refused too
//
// It is the reverse mistake and it fails silently, which is worse. An
// operator who writes the block, names their customer managed key, and
// leaves secrets at its default has a configuration that reads as though the
// key were protecting something. Nothing would be encrypted under it: every
// value would go into the record in clear, exactly as before, and the only
// evidence would be the absence of parameters nobody was watching for.
func checkStrictSecretsSSM(mod *configs.Module, st *configs.LiveStrict, path addrs.Module, issues *[]Issue) {
	inSSM := st.SecretsSet && strict.Secrets(st.Secrets) == strict.SSM

	// A block for a setting that is not on. Skipped when the argument is
	// set to something outside the vocabulary altogether, because
	// [checkStrictSecrets] is already refusing that line and telling an
	// author their block is in the wrong place on top of it would describe
	// an arrangement they may well have meant.
	if st.SSM != nil && !inSSM {
		if !st.SecretsSet || strict.SecretsValid(strict.Secrets(st.Secrets)) {
			*issues = append(*issues, Issue{
				Rule:      RuleStrictSecretsSSM,
				Construct: "strict.ssm",
				Module:    path,
				Detail: fmt.Sprintf(
					"This strict block declares an ssm block, which says where secret values go, but its secrets "+
						"setting is %s - so no secret value goes there. The block is refused rather than ignored "+
						"because ignoring it is invisible: every value would be written into the estate's records "+
						"in clear, exactly as it is today, while this configuration names a KMS key that reads as "+
						"though it were protecting them. Set secrets = %q to turn the arrangement on, or remove "+
						"this block.",
					settingAsWritten(st), strict.SSM,
				),
				Subject: st.SSM.DeclRange,
			})
		}
	}

	if !inSSM {
		return
	}

	// The setting with no block. There is nothing to default here: a
	// customer managed key is the whole point of the arrangement (#1515),
	// and SSM's own default key, alias/aws/ssm, is readable by every
	// principal in the account holding ssm:GetParameter.
	if st.SSM == nil {
		*issues = append(*issues, Issue{
			Rule:      RuleStrictSecretsSSM,
			Construct: fmt.Sprintf("strict.secrets = %q", st.Secrets),
			Module:    path,
			Detail: fmt.Sprintf(
				"secrets = %q sends the values at a record's sensitive paths, and the provider's private data, to "+
					"AWS Systems Manager Parameter Store as SecureString parameters - and nothing here says which "+
					"key encrypts them. Add a nested block naming a customer managed KMS key:\n\n"+
					"    strict {\n      secrets = %q\n      ssm { kms_key_id = \"arn:aws:kms:...\" }\n    }\n\n"+
					"There is no default to fall back on. SSM's own alias/aws/ssm key is readable by every "+
					"principal in the account that holds ssm:GetParameter, which is no narrower than the read on "+
					"the bucket these values are being moved out of, so defaulting to it would move the secrets "+
					"and protect nothing.",
				strict.SSM, strict.SSM,
			),
			Subject: st.SecretsRange,
		})
	} else if !st.SSM.KMSKeyIDSet || st.SSM.KMSKeyID == "" {
		*issues = append(*issues, Issue{
			Rule:      RuleStrictSecretsSSM,
			Construct: "strict.ssm",
			Module:    path,
			Detail: fmt.Sprintf(
				"This ssm block names no kms_key_id, and secrets = %q has no key to encrypt a parameter under "+
					"without one. It is required rather than defaulted: leaving it out would fall back on SSM's "+
					"own alias/aws/ssm key, which every principal in the account holding ssm:GetParameter can "+
					"decrypt - the same breadth of read this setting exists to narrow. Name a customer managed "+
					"key by ID, ARN or alias.",
				strict.SSM,
			),
			Subject: st.SSM.DeclRange,
		})
	} else if staterecord.AWSManagedKeyAlias(st.SSM.KMSKeyID) {
		// The spelling settles it, so it is refused here, at plan time.
		// The first-contact contract refuses it too, but that runs at the
		// first parameter write, which is the record write after the
		// apply: by then every resource the plan created exists, with no
		// record to say so (GitHub issue #2393, claim 40's ssm steps).
		*issues = append(*issues, Issue{
			Rule:      RuleStrictSecretsSSM,
			Construct: "strict.ssm.kms_key_id",
			Module:    path,
			Detail: fmt.Sprintf(
				"kms_key_id %q is an AWS managed key by its alias. An AWS managed key such as alias/aws/ssm can "+
					"be used by every principal in the account that holds ssm:GetParameter, which is no narrower "+
					"than the read on the bucket the secret values are being moved out of. secrets = %q requires "+
					"a customer managed key, whose key policy is a second gate on the values, and the ssm block's "+
					"allow_insecure does not cover this. Name a symmetric customer managed key by ID, ARN or alias.",
				st.SSM.KMSKeyID, strict.SSM,
			),
			Subject: st.SSM.KMSKeyIDRange,
		})
	}

	// The store that commits the reference. See this function's doc comment
	// for why a store without compare-and-swap is refused rather than
	// supported.
	rs := mod.Live.RecordStore
	switch {
	case rs == nil || rs.Implied:
		*issues = append(*issues, Issue{
			Rule:      RuleStrictSecretsSSM,
			Construct: fmt.Sprintf("strict.secrets = %q", st.Secrets),
			Module:    path,
			Detail: fmt.Sprintf(
				"secrets = %q leaves a reference in each record and puts the value in Parameter Store, and the "+
					"record's own compare-and-swap is the only thing that decides which of two concurrent writers "+
					"wins. This live block declares no record_store, so its records go to the implied local "+
					"directory, which has no compare-and-swap to decide anything: the loser of a race would keep a "+
					"record naming a parameter the winner had already deleted, and that secret would be gone. "+
					"Declare record_store \"s3\", which is the one store this setting pairs with.",
				strict.SSM,
			),
			Subject: st.SecretsRange,
		})
	case rs.Type != "s3":
		*issues = append(*issues, Issue{
			Rule:      RuleStrictSecretsSSM,
			Construct: fmt.Sprintf("strict.secrets = %q", st.Secrets),
			Module:    path,
			Detail: fmt.Sprintf(
				"secrets = %q pairs with record_store \"s3\" and with nothing else, and this live block declares "+
					"record_store %q. The reference a record carries in place of a secret value is committed by "+
					"that record's own conditional write, which is what decides a race between two writers; the "+
					"%s store has no such write, so the loser of a race would keep a record naming a parameter the "+
					"winner had already deleted. Either move this estate's records to a bucket, or set "+
					"secrets = %q, which keeps no secret material anywhere this run can write.",
				strict.SSM, rs.Type, rs.Type, strict.Refuse,
			),
			Subject: st.SecretsRange,
		})
	}
}

// settingAsWritten names the secrets setting in force for a diagnostic
// about some OTHER line - quoted when the author wrote it, and named as the
// default when they did not, because "secrets is "store"" reads as an
// accusation to an author who never wrote the word.
func settingAsWritten(st *configs.LiveStrict) string {
	if st.SecretsSet {
		return fmt.Sprintf("%q", st.Secrets)
	}
	return fmt.Sprintf("omitted, which means %q", strict.SecretsDefault())
}

// checkStrictNoSourceCreate validates the strict block's no_source_create
// argument (GitHub issue #365, ruling 4): the same shape [checkStrictSecrets]
// checks, since both settings the vocabulary defines are implemented and
// there is nothing here beyond a typo to catch.
func checkStrictNoSourceCreate(st *configs.LiveStrict, path addrs.Module, issues *[]Issue) {
	if !st.NoSourceCreateSet {
		// An omitted argument resolves to strict.NoSourceCreateDefault().
		// Nothing to check - and pinning changes nothing here anyway, since
		// strict.DefaultNoSourceCreate was already the safety-first setting.
		return
	}
	if strict.NoSourceCreateValid(strict.NoSourceCreate(st.NoSourceCreate)) {
		if detail := strict.PinRefusal("no_source_create", st.NoSourceCreate); detail != "" {
			*issues = append(*issues, Issue{
				Rule:      RuleStrictNoSourceCreate,
				Construct: fmt.Sprintf("strict.no_source_create = %q", st.NoSourceCreate),
				Module:    path,
				Detail:    detail,
				Subject:   st.NoSourceCreateRange,
			})
		}
		return
	}
	*issues = append(*issues, Issue{
		Rule:      RuleStrictNoSourceCreate,
		Construct: fmt.Sprintf("strict.no_source_create = %q", st.NoSourceCreate),
		Module:    path,
		Detail: fmt.Sprintf(
			"%q is not a no_source_create setting. Valid settings: %s. %q, which is what omitting the argument "+
				"means, refuses an instance with no record, no live marker and no derivable identity - the safe "+
				"default, since nothing can tell such an instance apart from a real object this run simply cannot "+
				"see yet. %q selects stock OpenTofu's own behavior instead: plan a create.",
			st.NoSourceCreate, strict.NoSourceCreateNames(), strict.DefaultNoSourceCreate, strict.NoSourceCreateOn,
		),
		Subject: st.NoSourceCreateRange,
	})
}

// checkStrictProviderChange validates the strict block's provider_change
// argument (GitHub issue #906): the same shape [checkStrictNoSourceCreate]
// checks, since both settings the vocabulary defines are implemented and
// there is nothing here beyond a typo to catch.
func checkStrictProviderChange(st *configs.LiveStrict, path addrs.Module, issues *[]Issue) {
	if !st.ProviderChangeSet {
		// An omitted argument resolves to strict.ProviderChangeDefault().
		// Nothing to check - and pinning changes nothing here anyway, since
		// strict.DefaultProviderChange was already the safety-first setting.
		return
	}
	if strict.ProviderChangeValid(strict.ProviderChange(st.ProviderChange)) {
		if detail := strict.PinRefusal("provider_change", st.ProviderChange); detail != "" {
			*issues = append(*issues, Issue{
				Rule:      RuleStrictProviderChange,
				Construct: fmt.Sprintf("strict.provider_change = %q", st.ProviderChange),
				Module:    path,
				Detail:    detail,
				Subject:   st.ProviderChangeRange,
			})
		}
		return
	}
	*issues = append(*issues, Issue{
		Rule:      RuleStrictProviderChange,
		Construct: fmt.Sprintf("strict.provider_change = %q", st.ProviderChange),
		Module:    path,
		Detail: fmt.Sprintf(
			"%q is not a provider_change setting. Valid settings: %s. %q, which is what omitting the argument "+
				"means, refuses a resource block that has moved to a different provider configuration while a "+
				"live object in the one it left still carries this estate's marker for its address - the safe "+
				"default, since planning the create anyway would leave two live resources answering to one "+
				"address. %q selects stock OpenTofu's own behavior instead: plan the create and leave the old "+
				"configuration's object where it is.",
			st.ProviderChange, strict.ProviderChangeNames(), strict.DefaultProviderChange, strict.ProviderChangeRecreate,
		),
		Subject: st.ProviderChangeRange,
	})
}

// unimplementedRepairDetail is the sentence for a setting the schema defines
// and this build cannot act on here. The two settings reach it for different
// reasons and an operator can act on only one of them, so they get different
// next steps rather than one message covering both.
func unimplementedRepairDetail(v strict.MarkerRepair) string {
	if strict.ImplementedWithSelection(v) {
		return fmt.Sprintf(
			"%q means leaving an ownership marker alone when it disagrees with the marker this configuration "+
				"declares, and this build can only do that for a resource that has somewhere ELSE to hold its "+
				"identity: a `markers \"record\"` selection in the same strict block. Without one, every plan would "+
				"carry on writing markers while this setting said otherwise, so it is refused rather than accepted "+
				"silently. Add `markers \"record\" { types = [...] }` or `{ addresses = [...] }` naming the "+
				"resources whose tags something else owns, or remove this argument (which means %q).",
			v, strict.DefaultMarkerRepair,
		)
	}
	return fmt.Sprintf(
		"%q is a marker_repair setting this fork's schema defines and this build does not implement yet "+
			"(GitHub issue #365). It would mean leaving an ownership marker on a live object alone when it "+
			"disagrees with the marker this configuration declares, and nothing in this build does that: "+
			"markers are repaired by the plan's ordinary tags update, which is not yet suppressible per key. "+
			"Accepting the setting would report an estate as protected from this tool while every plan carried "+
			"on rewriting its markers, so it is refused instead. Settings this build implements: %s.",
		v, strict.ImplementedNames(),
	)
}

// checkStrictMarkers validates the `markers "record"` selection: GitHub
// issue #365's third toggle, HANDOFF.md's "per-type or per-address
// markers = record, for tag budgets and tag policies, trading IAM
// governability for a record-held identity".
//
// It runs once over the whole configuration rather than per module, because
// three of its five checks need something a single module node does not
// have: the address list is resolved against every module in the tree, the
// record_store gate is the root's, and the recordable-identity question
// needs the provider schemas. A live block in a child module is refused
// outright by [checkChildLiveConfig], so reading only the root's is not a
// silent ignore here the way it is for [checkLivePolicy].
//
// # What each refusal is protecting
//
// The selection withholds an ownership marker. Every way it can be wrong
// therefore ends in the same place - a live object with no marker and no
// usable record, which no later run can find and every later plan proposes
// creating again - so all five are refusals rather than warnings:
//
//   - An empty block. It narrows nothing, so reading it as a selection means
//     guessing whether the author meant everything or nothing. Same rule, and
//     the same reasoning, as an empty policy scope block (see [scopeIsSet]).
//   - No record_store. The record store is where the identity would go. A
//     selection with nowhere to put one is not a selection.
//   - An address that is not a usable resource address. See
//     [strict.ParseSelection] for the three shapes it refuses beyond the
//     -target grammar's own, of which the instance key is the one worth
//     knowing about: the selection's unit is the resource BLOCK.
//   - An address naming no resource in this configuration. A typo here is
//     silent in the worst way: the resource the author meant to leave
//     unmarked keeps its marker, everything works, and the tag budget they
//     were buying back is still spent.
//   - A selected type whose identity a record cannot hold, or that the
//     provider will not import back. This is the one that is really about
//     the safety rule, and [identity.SelectedLocatedRefusal] names which
//     condition failed, because the two have opposite next steps.
//
// The last one is checked only where the schemas are available to check it,
// the same asymmetry [checkIgnoreChanges] and admitted() already have: a
// caller with no schemas gets a stricter answer downstream, not a different
// one, because internal/live/identity and internal/live/stamp both decline
// to honour a selection they cannot verify and leave the marker where it is.
func checkStrictMarkers(cfg *configs.Config, schemas map[string]providers.Schema, issues *[]Issue) {
	if cfg == nil || cfg.Module == nil || cfg.Module.Live == nil || cfg.Module.Live.Strict == nil {
		return
	}
	m := cfg.Module.Live.Strict.MarkersRecord
	if m == nil {
		return
	}
	path := cfg.Path

	sel, problems := strict.ParseSelection(m.Types, m.Addresses)

	for _, p := range problems {
		*issues = append(*issues, Issue{
			Rule:      RuleStrictMarkers,
			Construct: fmt.Sprintf("strict.markers %q addresses = [%q]", m.Kind, p.Raw),
			Module:    path,
			Detail:    p.Detail,
			Subject:   m.AddressesRange,
		})
	}

	// Emptiness is measured on the lists as WRITTEN, not on the parsed
	// selection. An addresses list whose every entry was just refused above
	// parses to an empty selection, and saying "you named nothing" on top of
	// "this entry is not usable" would be two refusals for one mistake, the
	// second of them describing a block that plainly does name something.
	if len(m.Types) == 0 && len(m.Addresses) == 0 {
		*issues = append(*issues, Issue{
			Rule:      RuleStrictMarkers,
			Construct: fmt.Sprintf("strict.markers %q", m.Kind),
			Module:    path,
			Detail: fmt.Sprintf(
				"markers %q names no type and no address, so it narrows nothing. An empty selection block is "+
					"indistinguishable from no block at all, and reading it as \"every resource\" would withhold an "+
					"ownership marker from resources nobody named. Give it a \"types\" list, an \"addresses\" list, "+
					"or both - or remove the block, which means every taggable resource keeps its marker.",
				m.Kind,
			),
			Subject: m.DeclRange,
		})
		return
	}

	// The store this selection's identities would go to has to be one the
	// author DECLARED, not the implied local one issue #364 fills in for
	// every live block (internal/configs.impliedRecordStore).
	//
	// The implied store is a real store and would hold these identities
	// perfectly well, so this is not a mechanical limit; it is the same
	// deliberateness this selection block already demands of itself. Every
	// other thing the implied store admits - the RECORD_ADMITTED logical
	// types, a markerless-but-locatable type's located identity, a
	// provisioner's taint bit - has NO marker available to it in the first
	// place, so the record is the only rung there is and implying the store
	// costs the author nothing. `markers "record"` is the opposite case: the
	// type is taggable, the marker IS available, and the author is choosing
	// to give up the IAM-governable, cloud-listable, tag-rebuildable copy of
	// the identity for a file whose loss is unrecoverable. HANDOFF.md files
	// that under "the principles this fork exists for are toggles, and
	// turning them on is the setup step" - so naming where the identity goes
	// stays part of turning it on.
	if cfg.Module.Live.RecordStore == nil || cfg.Module.Live.RecordStore.Implied {
		*issues = append(*issues, Issue{
			Rule:      RuleStrictMarkers,
			Construct: fmt.Sprintf("strict.markers %q", m.Kind),
			Module:    path,
			Detail: fmt.Sprintf(
				"markers %q holds a resource's identity in the estate's record store instead of in an ownership "+
					"marker tag, and this live block declares no record_store, so nothing names where that identity "+
					"goes. Every live block has an implied local record store, which is enough for the constructs "+
					"that have no marker to fall back on - but this selection is giving UP a marker that was "+
					"available, and a resource whose only copy of its identity is a lost local file cannot be found "+
					"by any later run: every plan after that would propose creating another one. Declare the store "+
					"this selection writes to - record_store \"local\" {} is the solo default, record_store "+
					"\"ssm\" {} the team one - or remove this selection.",
				m.Kind,
			),
			Subject: m.DeclRange,
		})
		return
	}

	// An address that resolves to no resource block. Checked against the
	// whole static module tree, because an address may be module-qualified.
	declared := declaredResources(cfg)
	for _, want := range sel.Resources() {
		if declared[want] {
			continue
		}
		*issues = append(*issues, Issue{
			Rule:      RuleStrictMarkers,
			Construct: fmt.Sprintf("strict.markers %q addresses = [%q]", m.Kind, want),
			Module:    path,
			Detail: fmt.Sprintf(
				"%s is not a resource this configuration declares, so this entry selects nothing. That is worth "+
					"refusing rather than ignoring: the resource the entry was meant to name keeps its ownership "+
					"marker, every run works, and the tag it was written to save is still written. Correct the "+
					"address, or remove it.",
				want,
			),
			Subject: m.AddressesRange,
		})
	}

	// The safety condition, over every type the selection actually reaches:
	// the types named outright, plus the types of the addresses named.
	//
	// [identity.SelectedLocatedRefusal]'s three conditions do not all need a
	// schema, and the split matters for what this rule can say to a caller
	// running before a provider has started. The importability veto is a
	// generated roster and is read here whatever the run holds. The other
	// two are schema reads, and with no schema that function answers "the
	// selection is not applied" - which is true, and is not a fact about
	// the CONFIGURATION, so it is not raised as one. Not applying a
	// selection leaves every marker exactly where it was, which is the safe
	// direction and the same one internal/live/identity and
	// internal/live/stamp take from the same absence.
	for _, typeName := range selectedTypes(cfg, sel, m.Types) {
		if _, haveSchema := schemas[typeName]; !haveSchema && !identity.NotImportable(typeName) {
			continue
		}
		refusal := identity.SelectedLocatedRefusal(typeName, schemas)
		if refusal == "" {
			continue
		}
		subject := m.TypesRange
		if !m.TypesSet {
			subject = m.AddressesRange
		}
		*issues = append(*issues, Issue{
			Rule:      RuleStrictMarkersUnrecordable,
			Construct: fmt.Sprintf("strict.markers %q covers %s", m.Kind, typeName),
			Type:      typeName,
			Module:    path,
			Detail:    refusal,
			Subject:   subject,
		})
	}
}

// selectionIn is the root module's selection, parsed, with the unusable
// address entries dropped - which is exactly what internal/live/identity,
// internal/live/stamp and internal/live/projection see. [checkStrictMarkers]
// refuses each dropped entry by name, so the two readings agree on every
// configuration that lints clean.
func selectionIn(mod *configs.Module) *strict.Selection {
	if mod == nil || mod.Live == nil || mod.Live.Strict == nil || mod.Live.Strict.MarkersRecord == nil {
		return nil
	}
	m := mod.Live.Strict.MarkersRecord
	sel, _ := strict.ParseSelection(m.Types, m.Addresses)
	return sel
}

// declaredResources is every managed resource block in the static module
// tree, keyed by its [addrs.ConfigResource] string - the same spelling
// [strict.Selection] normalizes an address entry to.
func declaredResources(cfg *configs.Config) map[string]bool {
	out := map[string]bool{}
	var walk func(*configs.Config)
	walk = func(node *configs.Config) {
		if node == nil || node.Module == nil {
			return
		}
		for _, rc := range node.Module.ManagedResources {
			addr := addrs.ConfigResource{Module: node.Path, Resource: rc.Addr()}
			out[addr.String()] = true
		}
		names := make([]string, 0, len(node.Children))
		for name := range node.Children {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			walk(node.Children[name])
		}
	}
	walk(cfg)
	return out
}

// selectedTypes is every resource type the selection reaches: the ones its
// types list names outright, plus the type of every resource its addresses
// list names and this configuration declares. Sorted, so the refusals a
// configuration produces are in a stable order.
//
// A named type that nothing declares is included deliberately. It selects no
// instance today, so it can mis-mark nothing today - but it is a standing
// instruction, and telling an author now that the type they listed cannot be
// held in a record is better than telling them the first time they add one.
func selectedTypes(cfg *configs.Config, sel *strict.Selection, named []string) []string {
	seen := map[string]bool{}
	for _, t := range named {
		if t != "" {
			seen[t] = true
		}
	}

	var walk func(*configs.Config)
	walk = func(node *configs.Config) {
		if node == nil || node.Module == nil {
			return
		}
		for _, rc := range node.Module.ManagedResources {
			addr := addrs.ConfigResource{Module: node.Path, Resource: rc.Addr()}
			if sel.Selects(addr) {
				seen[rc.Type] = true
			}
		}
		for _, child := range node.Children {
			walk(child)
		}
	}
	walk(cfg)

	out := make([]string, 0, len(seen))
	for t := range seen {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}
