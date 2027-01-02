package git

import (
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
)

func CheckTargetBranch(name string) error {
	if err := plumbing.NewBranchReferenceName(name).Validate(); err != nil || name == plumbing.HEAD.String() {
		return refuse("targetBranch", name, "it is not a branch name")
	}

	// Gerrit takes a name that starts with refs/ as a full reference name, for example the project configuration.
	if strings.HasPrefix(name, "refs/") && !strings.HasPrefix(name, "refs/heads/") {
		return refuse("targetBranch", name, "it is not a branch")
	}

	// In a push to refs/for/, Gerrit reads the text after this character as push options.
	if strings.Contains(name, "%") {
		return refuse("targetBranch", name, "it has the character %")
	}

	return nil
}
