package lark

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
)

// Decrypt reverses the AES-CBC envelope Feishu/Lark applies to event payloads
// when an Encrypt Key is configured. The key is sha256(encryptKey); the IV is
// the first 16 bytes of the base64-decoded blob.
func Decrypt(encryptKey, encrypted string) ([]byte, error) {
	buf, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil {
		return nil, err
	}
	if len(buf) < aes.BlockSize {
		return nil, errors.New("lark: ciphertext too short")
	}
	keySum := sha256.Sum256([]byte(encryptKey))
	block, err := aes.NewCipher(keySum[:])
	if err != nil {
		return nil, err
	}
	iv := buf[:aes.BlockSize]
	data := buf[aes.BlockSize:]
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, errors.New("lark: ciphertext not block-aligned")
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	return pkcs7Unpad(out)
}

func pkcs7Unpad(b []byte) ([]byte, error) {
	n := len(b)
	if n == 0 {
		return nil, errors.New("lark: empty plaintext")
	}
	pad := int(b[n-1])
	if pad == 0 || pad > n || pad > aes.BlockSize {
		return nil, errors.New("lark: bad padding")
	}
	return b[:n-pad], nil
}

// Signature computes the Feishu event-callback signature for header
// verification: sha256(timestamp + nonce + encryptKey + body).
func Signature(timestamp, nonce, encryptKey, body string) string {
	h := sha256.New()
	h.Write([]byte(timestamp + nonce + encryptKey + body))
	return hex.EncodeToString(h.Sum(nil))
}
