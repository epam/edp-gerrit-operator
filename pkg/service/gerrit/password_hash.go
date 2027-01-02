package gerrit

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"

	"golang.org/x/crypto/blowfish" //nolint:staticcheck // Gerrit accepts only bcrypt, and bcrypt uses this cipher.
)

const (
	// bcryptCost is the cost that Gerrit uses for its own tokens.
	bcryptCost     = 4
	bcryptSaltSize = 16

	// maxPasswordLength is the limit of bcrypt, 72 bytes, without the NUL byte at the end.
	maxPasswordLength = 71
)

func gerritPasswordHash(adminPassword string) (string, error) {
	salt := make([]byte, bcryptSaltSize)
	_, _ = rand.Read(salt)

	// The version bcrypt0 has one NUL byte at the end of the password.
	hash, err := bcryptHash(append([]byte(adminPassword), 0), salt)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("bcrypt0:%d:%s:%s", bcryptCost,
		base64.StdEncoding.EncodeToString(salt), base64.StdEncoding.EncodeToString(hash)), nil
}

// bcryptHash returns all 24 bytes of the hash. Gerrit compares all of them, and the package bcrypt gives only 23.
func bcryptHash(key, salt []byte) ([]byte, error) {
	cipher, err := blowfish.NewSaltedCipher(key, salt)
	if err != nil {
		return nil, fmt.Errorf("failed to make the cipher: %w", err)
	}

	for range 1 << bcryptCost {
		blowfish.ExpandKey(key, cipher)
		blowfish.ExpandKey(salt, cipher)
	}

	hash := []byte("OrpheanBeholderScryDoubt")

	for block := 0; block < len(hash); block += blowfish.BlockSize {
		for range 64 {
			cipher.Encrypt(hash[block:], hash[block:])
		}
	}

	return hash, nil
}
