package helper

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const name = "name"

func TestFileExists(t *testing.T) {
	if fileExists("is not") {
		t.Fatal("file is not exists")
	}

	fp, err := os.Create("/tmp/test")
	require.NoError(t, err)

	err = fp.Close()
	require.NoError(t, err)

	if !fileExists("/tmp/test") {
		t.Fatal("file exists")
	}

	err = os.Remove("/tmp/test")
	assert.NoError(t, err)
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
