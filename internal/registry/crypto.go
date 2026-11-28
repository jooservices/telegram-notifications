package registry

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
)

// AESBox seals Telegram tokens before they reach the database adapter.
type AESBox struct {
	aead        cipher.AEAD
	nonceSource io.Reader
}

func NewAESBox(key [32]byte) *AESBox {
	block, _ := aes.NewCipher(key[:]) // A 32-byte key is always valid for AES.
	aead, _ := cipher.NewGCM(block)   // AES always supports GCM's required block size.
	return &AESBox{aead: aead, nonceSource: rand.Reader}
}

func (b *AESBox) Seal(token string) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(b.nonceSource, nonce); err != nil {
		return nil, errors.New("cannot seal credential")
	}
	return b.aead.Seal(nonce, nonce, []byte(token), nil), nil
}

func (b *AESBox) Open(sealed []byte) (string, error) {
	if len(sealed) < b.aead.NonceSize() {
		return "", errors.New("stored credential is invalid")
	}
	plain, err := b.aead.Open(nil, sealed[:b.aead.NonceSize()], sealed[b.aead.NonceSize():], nil)
	if err != nil {
		return "", errors.New("stored credential is invalid")
	}
	return string(plain), nil
}
