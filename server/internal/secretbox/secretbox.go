// Package secretbox provides authenticated symmetric encryption for secrets at
// rest (e.g. Lark/Feishu app secrets) using NaCl secretbox. Ciphertexts carry
// their random 24-byte nonce as a prefix, so a single []byte round-trips.
package secretbox

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"strings"

	"golang.org/x/crypto/nacl/secretbox"
)

const (
	keyLen   = 32
	nonceLen = 24
)

// ParseKey decodes a base64-encoded 32-byte key (as carried in config). It
// accepts both standard and raw (unpadded) base64.
func ParseKey(s string) (*[keyLen]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("secretbox: empty key")
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(s)
		if err != nil {
			return nil, errors.New("secretbox: key is not valid base64")
		}
	}
	if len(raw) != keyLen {
		return nil, errors.New("secretbox: key must decode to 32 bytes")
	}
	var key [keyLen]byte
	copy(key[:], raw)
	return &key, nil
}

// Seal encrypts plaintext, returning nonce||box.
func Seal(key *[keyLen]byte, plaintext []byte) ([]byte, error) {
	var nonce [nonceLen]byte
	if _, err := io.ReadFull(rand.Reader, nonce[:]); err != nil {
		return nil, err
	}
	return secretbox.Seal(nonce[:], plaintext, &nonce, key), nil
}

// Open reverses Seal, expecting nonce||box.
func Open(key *[keyLen]byte, ciphertext []byte) ([]byte, error) {
	if len(ciphertext) < nonceLen {
		return nil, errors.New("secretbox: ciphertext too short")
	}
	var nonce [nonceLen]byte
	copy(nonce[:], ciphertext[:nonceLen])
	out, ok := secretbox.Open(nil, ciphertext[nonceLen:], &nonce, key)
	if !ok {
		return nil, errors.New("secretbox: decryption failed")
	}
	return out, nil
}
