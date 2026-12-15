// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package substrate

// Where a family's provider finds its credentials, for live-check's
// hosted-platform section (#2448). That section reports a provider block
// that names no credentials while the environment gives none either: on the
// hosted platform the workspace supplied them, and a run elsewhere has to.
// Which environment variables count, and whether a block with none proves
// anything at all, are facts about the provider, so a family answers them
// here rather than the check naming providers.

// credentialSource is the part of [Substrate] #2448 added. A family that
// does not implement it reads credentials from its own upper-cased type
// name's prefix only, and answers false to [CredentialsOutsideConfig].
type credentialSource interface {
	// CredentialEnvPrefixes are environment variable prefixes the provider
	// reads credentials or their location from, beyond its own upper-cased
	// type name followed by "_".
	CredentialEnvPrefixes() []string

	// CredentialsOutsideConfig is whether the provider's default credential
	// chain reads sources neither its block nor the environment shows (a
	// shared credentials file, a profile, instance metadata), so a block
	// with no credentials in a bare environment is no sign the hosted
	// platform supplied them.
	CredentialsOutsideConfig() bool
}

// CredentialEnvPrefixes is the [credentialSource.CredentialEnvPrefixes]
// answer of providerType's family, or nil for a provider no family claims.
func CredentialEnvPrefixes(providerType string) []string {
	if s, ok := ForProvider(providerType); ok {
		if c, ok := s.(credentialSource); ok {
			return c.CredentialEnvPrefixes()
		}
	}
	return nil
}

// CredentialsOutsideConfig is the [credentialSource.CredentialsOutsideConfig]
// answer of providerType's family, false for a provider no family claims.
func CredentialsOutsideConfig(providerType string) bool {
	if s, ok := ForProvider(providerType); ok {
		if c, ok := s.(credentialSource); ok {
			return c.CredentialsOutsideConfig()
		}
	}
	return false
}

// CredentialBlock is a nested block of a provider block that supplies a
// credential by itself, such as the kubernetes provider's exec block, which
// runs a plugin for a token. The block names a credential when it sets
// Required, the argument without which it supplies nothing.
type CredentialBlock struct {
	Name     string
	Required string
}

// credentialBlockSource is implemented by a family whose provider block
// takes a credential as a nested block as well as by argument.
type credentialBlockSource interface {
	CredentialBlocks() []CredentialBlock
}

// CredentialBlocks is the [credentialBlockSource.CredentialBlocks] answer of
// providerType's family, or nil.
func CredentialBlocks(providerType string) []CredentialBlock {
	if s, ok := ForProvider(providerType); ok {
		if c, ok := s.(credentialBlockSource); ok {
			return c.CredentialBlocks()
		}
	}
	return nil
}

// AWS_ is the type name's own prefix. The SDK's default chain also reads
// ~/.aws/credentials, ~/.aws/config profiles, SSO caches and instance or
// task metadata, none of which a provider block or the environment shows.
func (aws) CredentialEnvPrefixes() []string { return nil }
func (aws) CredentialsOutsideConfig() bool  { return true }

// KUBECONFIG and the provider's KUBE_ variables.
func (kubernetes) CredentialEnvPrefixes() []string { return []string{"KUBE"} }
func (kubernetes) CredentialsOutsideConfig() bool  { return false }

// The exec block runs a credential plugin (`aws eks get-token` on EKS) for
// a token; its command is the one argument the plugin needs.
func (kubernetes) CredentialBlocks() []CredentialBlock {
	return []CredentialBlock{{Name: kubernetesExecBlock, Required: kubernetesExecCommand}}
}

// azurerm and azapi both read the ARM_ variables.
func (azure) CredentialEnvPrefixes() []string { return []string{"ARM_"} }
func (azure) CredentialsOutsideConfig() bool  { return false }

// google and google-beta read GOOGLE_ variables and the gcloud SDK's
// CLOUDSDK_ ones.
func (google) CredentialEnvPrefixes() []string { return []string{"GOOGLE_", "CLOUDSDK_"} }
func (google) CredentialsOutsideConfig() bool  { return false }
