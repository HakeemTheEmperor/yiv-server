// Package crypto provides authenticated symmetric encryption for the one secret
// YIV keeps at rest: the GitHub OAuth token (decisions/0018). It uses
// AES-256-GCM with a 32-byte key supplied by config (TOKEN_ENC_KEY); each Seal
// draws a fresh random nonce and prepends it to the ciphertext. The key never
// touches SQL or logs. It depends on nothing else in the module (decisions/0009).
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
)

// KeySize is the required key length in bytes (AES-256).
const KeySize = 32

// ErrKeySize is returned when a key is not exactly KeySize bytes.
var ErrKeySize = fmt.Errorf("crypto: key must be %d bytes", KeySize)

// Seal encrypts plaintext with key using AES-256-GCM and returns
// nonce||ciphertext (the nonce is the prefix, so Open can split it back out).
func Seal(key, plaintext []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("crypto: read nonce: %w", err)
	}
	// gcm.Seal appends the ciphertext to its first argument, so passing nonce
	// yields nonce||ciphertext in one allocation.
	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

// Open reverses Seal: it splits the prepended nonce and decrypts +
// authenticates. A wrong key or any tampering fails with an error.
func Open(key, sealed []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(sealed) < ns {
		return nil, errors.New("crypto: ciphertext too short")
	}
	nonce, ciphertext := sealed[:ns], sealed[ns:]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("crypto: open: %w", err)
	}
	return plaintext, nil
}

// newGCM builds an AES-GCM AEAD from a KeySize-byte key.
func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, ErrKeySize
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
