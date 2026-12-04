package declog

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const saltLen = 32

// Hasher turns outside player ids into stable, salted, non-reversible tokens.
type Hasher struct {
	salt []byte
}

// NewHasher loads the salt at saltPath, creating it (32 random bytes, mode
// 0600, parent directory included) if missing. An existing salt is never
// overwritten; one of the wrong length is an error.
func NewHasher(saltPath string) (*Hasher, error) {
	salt, err := os.ReadFile(saltPath)
	if errors.Is(err, os.ErrNotExist) {
		salt, err = createSalt(saltPath)
	}
	if err != nil {
		return nil, err
	}
	if len(salt) != saltLen {
		return nil, fmt.Errorf("declog: salt file %s has %d bytes, want %d", saltPath, len(salt), saltLen)
	}
	return &Hasher{salt: salt}, nil
}

func createSalt(path string) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	salt := make([]byte, saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return os.ReadFile(path) // lost a creation race: use the winner's
	}
	if err != nil {
		return nil, err
	}
	if _, err = f.Write(salt); err != nil {
		_ = f.Close()
		return nil, err
	}
	return salt, f.Close()
}

// ID returns the hex of the first 16 bytes of HMAC-SHA256(salt, playerID).
func (h *Hasher) ID(playerID string) string {
	m := hmac.New(sha256.New, h.salt)
	m.Write([]byte(playerID))
	return hex.EncodeToString(m.Sum(nil)[:16])
}
