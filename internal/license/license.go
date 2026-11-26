// Package license is the M02 licensing skeleton: a LicenseVerifier used by
// the kernel fail-fast check. Ed25519Verifier verifies an offline license
// signature; DevVerifier is for local development only.
package license

import (
	"crypto/ed25519"
	"errors"
)

type Verifier interface {
	Verify() error
}

type DevVerifier struct{}

func (DevVerifier) Verify() error { return nil }

type Ed25519Verifier struct {
	PublicKey ed25519.PublicKey
	License   []byte // license payload bytes
	Signature []byte
}

func (v Ed25519Verifier) Verify() error {
	if len(v.PublicKey) != ed25519.PublicKeySize {
		return errors.New("license: bad public key")
	}
	if !ed25519.Verify(v.PublicKey, v.License, v.Signature) {
		return errors.New("license: signature invalid or expired license payload")
	}
	return nil
}
