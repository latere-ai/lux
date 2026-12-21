// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"fmt"
	"os"
	"strconv"
	"time"

	v1 "latere.ai/x/lux/manifest/v1"
)

// What every writer of objects needs of the four kinds and
// manifest/v1.Object does not give.

// PrefixOf is the id prefix of a kind.
func PrefixOf(kind string) string {
	switch kind {
	case v1.KindProvider:
		return v1.PrefixProvider
	case v1.KindBudget:
		return v1.PrefixBudget
	case v1.KindModel:
		return v1.PrefixModel
	default:
		return v1.PrefixKey
	}
}

// LabelsOf is the object's metadata labels, nil for a value that is none
// of the four kinds.
func LabelsOf(obj v1.Object) map[string]string {
	switch x := obj.(type) {
	case *v1.Provider:
		return x.Metadata.Labels
	case *v1.Model:
		return x.Metadata.Labels
	case *v1.Key:
		return x.Metadata.Labels
	case *v1.Budget:
		return x.Metadata.Labels
	}
	return nil
}

// CreatedAtOf is the object's status.createdAt, zero for a value that is
// none of the four kinds.
func CreatedAtOf(obj v1.Object) time.Time {
	switch x := obj.(type) {
	case *v1.Provider:
		return x.Status.CreatedAt
	case *v1.Model:
		return x.Status.CreatedAt
	case *v1.Key:
		return x.Status.CreatedAt
	case *v1.Budget:
		return x.Status.CreatedAt
	}
	return time.Time{}
}

// SetIdentity writes id, owner, and createdAt into the object's status,
// the three members a writer fills before Put beside the kind's own.
func SetIdentity(obj v1.Object, id, owner string, createdAt time.Time) {
	switch x := obj.(type) {
	case *v1.Provider:
		x.Status.ID, x.Status.Owner, x.Status.CreatedAt = id, owner, createdAt
	case *v1.Model:
		x.Status.ID, x.Status.Owner, x.Status.CreatedAt = id, owner, createdAt
	case *v1.Key:
		x.Status.ID, x.Status.Owner, x.Status.CreatedAt = id, owner, createdAt
	case *v1.Budget:
		x.Status.ID, x.Status.Owner, x.Status.CreatedAt = id, owner, createdAt
	}
}

// hashLength is SHA-256 as lower-case hex.
const hashLength = 64

// CheckHash holds a Key hash to 64 lower-case hex characters; another
// shape is a caller's mistake and never a row.
func CheckHash(hash string) error {
	if len(hash) != hashLength {
		return fmt.Errorf("a key hash is %d lower-case hex characters, this one is %d", hashLength, len(hash))
	}
	for i := range len(hash) {
		c := hash[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return fmt.Errorf("a key hash is lower-case hex; byte %d is %q", i, c)
		}
	}
	return nil
}

// DefaultHolder is a lease holder's name when none is given: the host,
// which is what an operator reading a lease row recognizes, and the
// process, so two replicas on one host differ.
func DefaultHolder() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "replica"
	}
	return host + ":" + strconv.Itoa(os.Getpid())
}
