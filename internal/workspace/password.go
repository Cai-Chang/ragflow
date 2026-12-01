package workspace

import (
	"crypto/subtle"
	"encoding/hex"
	"strings"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/scrypt"
)

// VerifyPassword accepts the legacy scrypt format only during migration. A
// successful legacy login is immediately upgraded to bcrypt by the handler.
func VerifyPassword(password, encoded string) (bool, bool) {
	if strings.HasPrefix(encoded, "$2") {
		return bcrypt.CompareHashAndPassword([]byte(encoded), []byte(password)) == nil, false
	}
	parts := strings.Split(encoded, ":")
	if len(parts) != 2 || len(parts[0]) != 32 || len(parts[1]) != 128 {
		return false, false
	}
	salt, err := hex.DecodeString(parts[0])
	if err != nil {
		return false, false
	}
	expected, err := hex.DecodeString(parts[1])
	if err != nil {
		return false, false
	}
	actual, err := scrypt.Key([]byte(password), salt, 16384, 8, 1, 64)
	return err == nil && subtle.ConstantTimeCompare(actual, expected) == 1, true
}
