// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package kubesweep

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// otherKubeconfig is a kubeconfig for a cluster the provider block does not
// name, with a user whose token must never reach a client built for one
// that does.
const otherKubeconfig = `apiVersion: v1
kind: Config
clusters:
- name: other
  cluster:
    server: https://other.example.internal:6443
users:
- name: other
  user:
    token: other-user-token
contexts:
- name: other
  context:
    cluster: other
    user: other
current-context: other
`

func writeKubeconfig(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// clearKubeEnv leaves no kubeconfig variable set, so each test names the
// ones it means.
func clearKubeEnv(t *testing.T) {
	t.Helper()
	t.Setenv("KUBECONFIG", "")
	t.Setenv("KUBE_CONFIG_PATH", "")
	t.Setenv("KUBE_CONFIG_PATHS", "")
	t.Setenv("HOME", t.TempDir())
}

// TestRestConfigFromEachCredentialForm builds the client configuration from
// each of the provider block's credential forms and reads back the field
// each one fills.
func TestRestConfigFromEachCredentialForm(t *testing.T) {
	clearKubeEnv(t)
	const host = "https://cluster.example.internal:6443"
	const ca = "-----BEGIN CERTIFICATE-----\nCA\n-----END CERTIFICATE-----\n"

	t.Run("static token", func(t *testing.T) {
		cfg, err := RestConfig(Attrs{Host: host, ClusterCACertificate: ca, Token: "planted-static-token"})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Host != host || cfg.BearerToken != "planted-static-token" || string(cfg.TLSClientConfig.CAData) != ca {
			t.Errorf("host %q token %q ca %q", cfg.Host, cfg.BearerToken, cfg.TLSClientConfig.CAData)
		}
		if cfg.ExecProvider != nil {
			t.Errorf("a static token built an exec provider: %#v", cfg.ExecProvider)
		}
	})

	t.Run("client certificate", func(t *testing.T) {
		cfg, err := RestConfig(Attrs{Host: host, ClientCertificate: "CERT", ClientKey: "KEY"})
		if err != nil {
			t.Fatal(err)
		}
		if string(cfg.TLSClientConfig.CertData) != "CERT" || string(cfg.TLSClientConfig.KeyData) != "KEY" || cfg.BearerToken != "" {
			t.Errorf("cert %q key %q token %q", cfg.TLSClientConfig.CertData, cfg.TLSClientConfig.KeyData, cfg.BearerToken)
		}
	})

	t.Run("config_path and config_context", func(t *testing.T) {
		path := writeKubeconfig(t, "config", otherKubeconfig)
		cfg, err := RestConfig(Attrs{ConfigPath: path, ConfigContext: "other"})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Host != "https://other.example.internal:6443" || cfg.BearerToken != "other-user-token" {
			t.Errorf("host %q token %q, want the named kubeconfig's", cfg.Host, cfg.BearerToken)
		}
	})

	t.Run("exec", func(t *testing.T) {
		cfg, err := RestConfig(Attrs{
			Host:                 host,
			ClusterCACertificate: ca,
			Exec: &ExecCredential{
				APIVersion: "client.authentication.k8s.io/v1beta1",
				Command:    "aws",
				Args:       []string{"eks", "get-token", "--cluster-name", "example", "--region", "us-east-2"},
				Env:        map[string]string{"AWS_PROFILE": "ops", "A_FIRST": "1"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		e := cfg.ExecProvider
		if e == nil {
			t.Fatal("no exec provider")
		}
		if e.APIVersion != "client.authentication.k8s.io/v1beta1" || e.Command != "aws" {
			t.Errorf("api version %q command %q", e.APIVersion, e.Command)
		}
		if want := []string{"eks", "get-token", "--cluster-name", "example", "--region", "us-east-2"}; !reflect.DeepEqual(e.Args, want) {
			t.Errorf("args %q, want %q", e.Args, want)
		}
		if want := []clientcmdapi.ExecEnvVar{{Name: "AWS_PROFILE", Value: "ops"}, {Name: "A_FIRST", Value: "1"}}; !reflect.DeepEqual(e.Env, want) {
			t.Errorf("env %v, want %v", e.Env, want)
		}
		if e.InteractiveMode != clientcmdapi.IfAvailableExecInteractiveMode {
			t.Errorf("interactive mode %q", e.InteractiveMode)
		}
		if cfg.Host != host || cfg.BearerToken != "" {
			t.Errorf("host %q token %q", cfg.Host, cfg.BearerToken)
		}
	})
}

// TestRestConfigReadsKUBECONFIGOnlyForABlockThatNamesNoCluster is the
// recovery that failed on a machine with an empty kubeconfig: a provider
// block giving host, cluster_ca_certificate and an exec block connects from
// those, and KUBECONFIG - empty, or naming some other cluster - plays no
// part. A block that names nothing still falls back to KUBECONFIG.
func TestRestConfigReadsKUBECONFIGOnlyForABlockThatNamesNoCluster(t *testing.T) {
	clearKubeEnv(t)
	const host = "https://cluster.example.internal:6443"
	exec := &ExecCredential{APIVersion: "client.authentication.k8s.io/v1beta1", Command: "aws", Args: []string{"eks", "get-token"}}

	t.Setenv("KUBECONFIG", writeKubeconfig(t, "empty", ""))
	cfg, err := RestConfig(Attrs{Host: host, ClusterCACertificate: "CA", Exec: exec})
	if err != nil {
		t.Fatalf("an empty KUBECONFIG refused a block that names its own cluster: %v", err)
	}
	if cfg.Host != host || cfg.ExecProvider == nil {
		t.Errorf("host %q exec %v", cfg.Host, cfg.ExecProvider)
	}
	if _, err := RestConfig(Attrs{}); err == nil {
		t.Errorf("a block naming nothing did not read the (empty) KUBECONFIG")
	}

	t.Setenv("KUBECONFIG", writeKubeconfig(t, "other", otherKubeconfig))
	cfg, err = RestConfig(Attrs{Host: host, Token: "block-token"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != host || cfg.BearerToken != "block-token" {
		t.Errorf("host %q token %q: the block's own cluster and credential", cfg.Host, cfg.BearerToken)
	}
	cfg, err = RestConfig(Attrs{Host: host, Exec: exec})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BearerToken == "other-user-token" {
		t.Errorf("a block with its own exec block took the token of KUBECONFIG's user")
	}
	cfg, err = RestConfig(Attrs{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "https://other.example.internal:6443" {
		t.Errorf("a block naming nothing reached %q, want KUBECONFIG's cluster", cfg.Host)
	}
}

// TestRestConfigLoadsAKubeconfigWithNoClusterWhenTheBlockNamesOne: a
// config_path whose file holds no cluster loads when the block supplies the
// server, as it does for the provider, which hands its explicit arguments
// to clientcmd as overrides.
func TestRestConfigLoadsAKubeconfigWithNoClusterWhenTheBlockNamesOne(t *testing.T) {
	clearKubeEnv(t)
	path := writeKubeconfig(t, "empty", "")
	cfg, err := RestConfig(Attrs{ConfigPath: path, Host: "https://cluster.example.internal:6443", Token: "t"})
	if err != nil {
		t.Fatalf("RestConfig: %v", err)
	}
	if cfg.Host != "https://cluster.example.internal:6443" || cfg.BearerToken != "t" {
		t.Errorf("host %q token %q", cfg.Host, cfg.BearerToken)
	}
}
