// Package secrets encrypts the secrets that cotask keeps in its database,
// such as the values of the environment variables of an agent. It uses
// AES-256-GCM with a key from COTASK_SECRETS_KEY.
//
// A sealed value is text: a version prefix and the base64 of nonce||ciphertext.
// The context of a value (for example the agent and the name of the
// variable) is the additional data of the seal, so a value copied to another
// place does not open.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
)

const (
	keyLen = 32
	prefix = "enc:v1:"
)

// Box seals and opens values with one key.
type Box struct {
	aead cipher.AEAD
}

// New makes a box from a base64 key of 32 bytes. It accepts standard and
// unpadded base64.
func New(key string) (*Box, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, errors.New("secrets: the key is empty")
	}
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		if raw, err = base64.RawStdEncoding.DecodeString(key); err != nil {
			return nil, errors.New("secrets: the key is not valid base64")
		}
	}
	if len(raw) != keyLen {
		return nil, errors.New("secrets: the key must decode to 32 bytes")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// IsSealed tells if a stored value is sealed.
func IsSealed(s string) bool { return strings.HasPrefix(s, prefix) }

// Seal encrypts a value for its context.
func (b *Box) Seal(plain, context string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := b.aead.Seal(nonce, nonce, []byte(plain), []byte(context))
	return prefix + base64.RawStdEncoding.EncodeToString(out), nil
}

// Open decrypts a sealed value of the context.
func (b *Box) Open(sealed, context string) (string, error) {
	if !IsSealed(sealed) {
		return "", errors.New("secrets: the value is not sealed")
	}
	raw, err := base64.RawStdEncoding.DecodeString(sealed[len(prefix):])
	if err != nil || len(raw) < b.aead.NonceSize() {
		return "", errors.New("secrets: the sealed value is damaged")
	}
	n := b.aead.NonceSize()
	plain, err := b.aead.Open(nil, raw[:n], raw[n:], []byte(context))
	if err != nil {
		return "", errors.New("secrets: the value does not open with this key")
	}
	return string(plain), nil
}
