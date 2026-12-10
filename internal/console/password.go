package console

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// DefaultIterations follows the OWASP guidance for PBKDF2-HMAC-SHA256.
const DefaultIterations = 600000

var encoding = base64.RawStdEncoding

// deriveKey is a variable so a test can simulate the key derivation refusing its input, which the standard library does only in FIPS-only mode.
var deriveKey = func(password string, salt []byte, iterations, length int) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, iterations, length)
}

// hashPassword returns "pbkdf2-sha256$iterations$salt$key"; the iteration count travels with the hash so it can be raised later.
func hashPassword(random io.Reader, password string, iterations int) (string, error) {
	if iterations < 1 {
		return "", errors.New("password hashing needs at least one iteration")
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(random, salt); err != nil {
		return "", err
	}
	key, err := deriveKey(password, salt, iterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations, encoding.EncodeToString(salt), encoding.EncodeToString(key)), nil
}

// verifyPassword compares in constant time and treats any malformed hash as a mismatch.
func verifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 1 {
		return false
	}
	salt, err := encoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := encoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	got, err := deriveKey(password, salt, iterations, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}
