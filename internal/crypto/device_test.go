package devicecrypto

import (
	"bytes"
	"crypto/ed25519"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestDevicePairingEnvelopeRoundTrip(t *testing.T) {
	keyring.MockInit()
	first, err := LoadOrCreate("https://pairing.test")
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadOrCreate("https://other.test")
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("folder keys remain client-side")
	aad := []byte("pairing-id")
	envelope, err := Seal(second.EncryptionPublicKey(), plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Open(second.EncryptionPrivate, envelope, aad)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("Open() = %q, %v", got, err)
	}
	if _, err := Open(first.EncryptionPrivate, envelope, aad); err == nil {
		t.Fatal("wrong device decrypted the bundle")
	}
	signature := Sign(first.SigningPrivate, envelope)
	if !Verify(first.SigningPublicKey(), envelope, signature) {
		t.Fatal("signature did not verify")
	}
	signature[0] ^= 1
	if Verify(first.SigningPublicKey(), envelope, signature) {
		t.Fatal("modified signature verified")
	}
	if len(first.SigningPrivate) != ed25519.PrivateKeySize {
		t.Fatal("unexpected signing key size")
	}
}
