package dbkit

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

// ErrNoSecretKey means secrets cannot be stored or read, because no key is configured.
var ErrNoSecretKey = errors.New("SETTINGS_KEY is not set, secrets cannot be stored")

// Secrets encrypts the confidential values kept in the database with AES-256-GCM (ТЗ 4.1.2.4).
type Secrets struct {
	aead cipher.AEAD
}

// NewSecrets derives the key from the passphrase; an empty one gives a Secrets that refuses to work.
func NewSecrets(passphrase string) (*Secrets, error) {
	if passphrase == "" {
		return &Secrets{}, nil
	}
	key := sha256.Sum256([]byte(passphrase))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, fmt.Errorf("build cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("build gcm: %w", err)
	}
	return &Secrets{aead: aead}, nil
}

// Seal encrypts the value; the random nonce precedes the ciphertext.
func (s *Secrets) Seal(value string) ([]byte, error) {
	if s.aead == nil {
		return nil, ErrNoSecretKey
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("make nonce: %w", err)
	}
	return s.aead.Seal(nonce, nonce, []byte(value), nil), nil
}

// Open decrypts a value made by Seal and fails when it was altered or the key differs.
func (s *Secrets) Open(sealed []byte) (string, error) {
	if s.aead == nil {
		return "", ErrNoSecretKey
	}
	size := s.aead.NonceSize()
	if len(sealed) < size {
		return "", errors.New("the stored secret is too short")
	}
	value, err := s.aead.Open(nil, sealed[:size], sealed[size:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt secret: %w", err)
	}
	return string(value), nil
}
