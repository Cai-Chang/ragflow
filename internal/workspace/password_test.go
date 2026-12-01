package workspace

import (
	"encoding/hex"
	"golang.org/x/crypto/scrypt"
	"testing"
)

func TestLegacyPasswordUpgradeChecks(t *testing.T) {
	salt := make([]byte, 16)
	key, err := scrypt.Key([]byte("migration-password"), salt, 16384, 8, 1, 64)
	if err != nil {
		t.Fatal(err)
	}
	encoded := hex.EncodeToString(salt) + ":" + hex.EncodeToString(key)
	if ok, upgrade := VerifyPassword("migration-password", encoded); !ok || !upgrade {
		t.Fatal("legacy login failed")
	}
	if ok, _ := VerifyPassword("incorrect", encoded); ok {
		t.Fatal("wrong password accepted")
	}
	if ok, _ := VerifyPassword("", ":"); ok {
		t.Fatal("malformed password accepted")
	}
}
