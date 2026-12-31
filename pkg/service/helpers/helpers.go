package helpers

import (
	"fmt"
	"log"

	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit/spec"
)

// LogErrorAndReturn prints error message to the log and returns err parameter.
func LogErrorAndReturn(err error) error {
	log.Printf("[ERROR] %v", err)
	return err
}

// LogError prints error message to the log.
func LogError(err error) {
	log.Printf("[ERROR] %v", err)
}

func GenerateAnnotationKey(entitySuffix string) string {
	return fmt.Sprintf("%v/%v", spec.EdpAnnotationsPrefix, entitySuffix)
}
