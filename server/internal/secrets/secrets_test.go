package secrets

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

func newKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func TestSealAndOpenRoundTrip(t *testing.T) {
	box, err := New(newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := box.Seal("s3cret", "agent-1/TOKEN")
	if err != nil {
		t.Fatal(err)
	}
	if !IsSealed(sealed) || strings.Contains(sealed, "s3cret") {
		t.Fatalf("sealed = %q", sealed)
	}
	again, _ := box.Seal("s3cret", "agent-1/TOKEN")
	if again == sealed {
		t.Fatal("two seals of one value are equal; the nonce is not random")
	}
	got, err := box.Open(sealed, "agent-1/TOKEN")
	if err != nil || got != "s3cret" {
		t.Fatalf("open = %q, %v", got, err)
	}
}

func TestOpenRefusesOtherContextOtherKeyAndDamage(t *testing.T) {
	box, _ := New(newKey(t))
	other, _ := New(newKey(t))
	sealed, _ := box.Seal("s3cret", "agent-1/TOKEN")

	if _, err := box.Open(sealed, "agent-2/TOKEN"); err == nil {
		t.Fatal("a value moved to another agent opens")
	}
	if _, err := other.Open(sealed, "agent-1/TOKEN"); err == nil {
		t.Fatal("another key opens the value")
	}
	payload, ok := strings.CutPrefix(sealed, prefix)
	if !ok {
		t.Fatalf("sealed = %q: missing prefix %q", sealed, prefix)
	}
	raw, err := base64.RawStdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatalf("decode sealed payload: %v", err)
	}

	tagDamaged := append([]byte(nil), raw...)
	tagDamaged[len(tagDamaged)-1] ^= 0xff
	damaged := prefix + base64.RawStdEncoding.EncodeToString(tagDamaged)
	if damaged == sealed {
		t.Fatal("tag tampering produced an identical sealed value")
	}
	if _, err := box.Open(damaged, "agent-1/TOKEN"); err == nil {
		t.Fatal("a tag-damaged value opens")
	}

	bodyDamaged := append([]byte(nil), raw...)
	bodyDamaged[len(bodyDamaged)/2] ^= 0x01
	damagedBody := prefix + base64.RawStdEncoding.EncodeToString(bodyDamaged)
	if damagedBody == sealed {
		t.Fatal("ciphertext tampering produced an identical sealed value")
	}
	if _, err := box.Open(damagedBody, "agent-1/TOKEN"); err == nil {
		t.Fatal("a ciphertext-damaged value opens")
	}
	if _, err := box.Open("plain", "agent-1/TOKEN"); err == nil {
		t.Fatal("a plain value opens")
	}
}

func TestNewRefusesABadKey(t *testing.T) {
	for _, key := range []string{"", "not base64!", base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := New(key); err == nil {
			t.Errorf("New(%q) accepts the key", key)
		}
	}
	raw := strings.TrimRight(newKey(t), "=")
	if _, err := New(raw); err != nil {
		t.Errorf("an unpadded key: %v", err)
	}
}
