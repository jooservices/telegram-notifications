package registry

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("entropy failure") }

func testKey() [32]byte {
	var key [32]byte
	copy(key[:], "0123456789abcdef0123456789abcdef")
	return key
}

func TestAESBoxSealsWithoutPlaintextAndRejectsTampering(t *testing.T) {
	box := NewAESBox(testKey())
	first, err := box.Seal("secret-token")
	if err != nil {
		t.Fatal(err)
	}
	second, err := box.Seal("secret-token")
	if err != nil || bytes.Equal(first, second) || bytes.Contains(first, []byte("secret-token")) {
		t.Fatalf("unsafe sealing: %v", err)
	}
	plain, err := box.Open(first)
	if err != nil || plain != "secret-token" {
		t.Fatalf("round trip failed: %v", err)
	}
	if _, err := box.Open([]byte("short")); err == nil {
		t.Fatal("truncated token accepted")
	}
	first[len(first)-1] ^= 1
	if _, err := box.Open(first); err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("unsafe tamper response: %v", err)
	}
	box.nonceSource = failingReader{}
	if _, err := box.Seal("secret-token"); err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("entropy failure was unsafe: %v", err)
	}
}
