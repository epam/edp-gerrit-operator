package helper

import "os"

const (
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
