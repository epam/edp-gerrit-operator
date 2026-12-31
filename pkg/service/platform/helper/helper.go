package helper

import (
	"fmt"
	"os"
	"path/filepath"
)

const (
	DefaultConfigFilesAbsolutePath = "/usr/local/"

	LocalConfigsRelativePath = "configs"

	DefaultScriptsDirectory = "scripts"

	LocalScriptsRelativePath = DefaultConfigFilesAbsolutePath + LocalConfigsRelativePath + "/" + DefaultScriptsDirectory

	RouteHTTPSScheme = "https"

	RouteHTTPScheme = "http"

	inClusterNamespacePath = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"
)

func fileExists(filename string) bool {
	info, err := os.Stat(filename)
	if os.IsNotExist(err) {
		return false
	}

	return !info.IsDir()
}

func GetExecutableFilePath() (string, error) {
	executableFilePath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("failed to get path for the executable that started process: %w", err)
	}

	return filepath.Dir(executableFilePath), nil
}

func RunningInCluster() bool {
	_, err := os.Stat(inClusterNamespacePath)
	return !os.IsNotExist(err)
}

// GenerateLabels returns initialized map using name parameter.
func GenerateLabels(name string) map[string]string {
	return map[string]string{
		"app": name,
	}
}
