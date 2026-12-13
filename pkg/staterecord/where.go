// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package staterecord

import "fmt"

// Located is a [Store] that can say where its records are, for a message a
// person reads: the kind of store and its location, and never a credential.
type Located interface {
	Where() string
}

// WhereOf is where s keeps its records, looking through the stores
// wrapped around it (a run cache, a counter), or false when none says.
func WhereOf(s Store) (string, bool) {
	for s != nil {
		if l, ok := s.(Located); ok {
			return l.Where(), true
		}
		u, ok := s.(interface{ Unwrap() Store })
		if !ok {
			return "", false
		}
		s = u.Unwrap()
	}
	return "", false
}

// Where is the directory.
func (s *LocalStore) Where() string { return fmt.Sprintf("local directory %s", s.dir) }

// Where is the bucket.
func (s *S3Store) Where() string { return fmt.Sprintf("s3 bucket %q", s.bucket) }

// Where is the namespace.
func (s *KubernetesStore) Where() string {
	return fmt.Sprintf("kubernetes namespace %q", s.namespace)
}

// Where is the container and its storage account.
func (s *AzureBlobStore) Where() string {
	return fmt.Sprintf("azurerm container %q in storage account %q", s.containerName, s.account)
}

// Where is the bucket.
func (s *GCSStore) Where() string { return fmt.Sprintf("gcs bucket %q", s.bucket) }
