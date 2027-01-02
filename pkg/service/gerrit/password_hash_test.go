package gerrit

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func decodeBase64(t *testing.T, text string) []byte {
	t.Helper()

	data, err := base64.StdEncoding.DecodeString(text)
	require.NoError(t, err)

	return data
}

func parseGerritHash(t *testing.T, stored string) (salt, hash []byte) {
	t.Helper()

	fields := strings.Split(stored, ":")
	require.Len(t, fields, 4)
	require.Equal(t, []string{"bcrypt0", "4"}, fields[:2])

	return decodeBase64(t, fields[2]), decodeBase64(t, fields[3])
}

// Gerrit 3.14.6 accepts the password "secret" with the hash
// bcrypt:4:Tx3ksWeawlYm0uIh/HXw6w==:FWA2CWWI92yKHXKLMCy91Nfvk9leasFq. Its version "bcrypt" has no NUL byte.
func TestBcryptHash_VectorOfGerrit(t *testing.T) {
	t.Parallel()

	got, err := bcryptHash([]byte("secret"), decodeBase64(t, "Tx3ksWeawlYm0uIh/HXw6w=="))
	require.NoError(t, err)

	assert.Equal(t, decodeBase64(t, "FWA2CWWI92yKHXKLMCy91Nfvk9leasFq"), got)
}

func TestGerritPasswordHash(t *testing.T) {
	t.Parallel()

	standard := base64.NewEncoding("./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789").
		WithPadding(base64.NoPadding)

	for _, adminPassword := range []string{"a", testStoredPassword, "пароль with a space", strings.Repeat("x", 71)} {
		t.Run(adminPassword, func(t *testing.T) {
			t.Parallel()

			salts := map[string]bool{}

			for range 2 {
				stored, err := gerritPasswordHash(adminPassword)
				require.NoError(t, err)

				salt, hash := parseGerritHash(t, stored)
				require.Len(t, salt, 16)
				require.Len(t, hash, 24)

				salts[string(salt)] = true

				assert.NoError(t, bcrypt.CompareHashAndPassword(
					[]byte("$2a$04$"+standard.EncodeToString(salt)+standard.EncodeToString(hash[:23])),
					[]byte(adminPassword)))
			}

			assert.Len(t, salts, 2, "each hash needs its own salt")
		})
	}
}
