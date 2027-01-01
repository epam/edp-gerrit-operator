package helper

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const name = "name"

func TestFileExists(t *testing.T) {
	if fileExists("is not") {
		t.Fatal("file is not exists")
	}

	filePath := filepath.Join(t.TempDir(), "test")
	require.NoError(t, os.WriteFile(filePath, nil, 0o600))

	if !fileExists(filePath) {
		t.Fatal("file exists")
	}
}

func TestGetExecutableFilePath(t *testing.T) {
	if _, err := GetExecutableFilePath(); err != nil {
		t.Fatal(err)
	}
}

func TestGenerateLabels(t *testing.T) {
	labels := GenerateLabels(name)
	assert.Equal(t, map[string]string{"app": name}, labels)
}
