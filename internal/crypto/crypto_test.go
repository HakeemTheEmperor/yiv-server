package crypto

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"testing"
)

func mustKey(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, KeySize)
	if _, err := io.ReadFull(rand.Reader, k); err != nil {
		t.Fatalf("rand key: %v", err)
	}
	return k
}

func TestSealOpenRoundTrip(t *testing.T) {
	key := mustKey(t)
	plain := []byte("gho_a-github-oauth-token-value")

	sealed, err := Seal(key, plain)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if bytes.Contains(sealed, plain) {
		t.Fatal("sealed output contains the plaintext")
	}

	got, err := Open(key, sealed)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round-trip mismatch: got %q want %q", got, plain)
	}
}

func TestSealUsesFreshNonce(t *testing.T) {
	key := mustKey(t)
	a, _ := Seal(key, []byte("same"))
	b, _ := Seal(key, []byte("same"))
	if bytes.Equal(a, b) {
		t.Fatal("two seals of the same plaintext are identical — nonce not fresh")
	}
}

func TestOpenWrongKeyFails(t *testing.T) {
	sealed, err := Seal(mustKey(t), []byte("secret"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if _, err := Open(mustKey(t), sealed); err == nil {
		t.Fatal("Open with a different key should fail")
	}
}

func TestOpenTamperedFails(t *testing.T) {
	key := mustKey(t)
	sealed, _ := Seal(key, []byte("secret"))
	sealed[len(sealed)-1] ^= 0xff // flip a ciphertext bit
	if _, err := Open(key, sealed); err == nil {
		t.Fatal("Open of tampered ciphertext should fail")
	}
}

func TestOpenTooShortFails(t *testing.T) {
	if _, err := Open(mustKey(t), []byte{1, 2, 3}); err == nil {
		t.Fatal("Open of too-short input should fail")
	}
}

func TestWrongKeySize(t *testing.T) {
	if _, err := Seal(make([]byte, 16), []byte("x")); !errors.Is(err, ErrKeySize) {
		t.Fatalf("Seal with a 16-byte key: got %v want ErrKeySize", err)
	}
	if _, err := Open(make([]byte, 31), []byte("xxxxxxxxxxxx")); !errors.Is(err, ErrKeySize) {
		t.Fatalf("Open with a 31-byte key: got %v want ErrKeySize", err)
	}
}
