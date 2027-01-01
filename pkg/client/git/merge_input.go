package git

import (
	"regexp"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
)

// The options of this list keep the merge commit, which has the Change-Id. Their values are neither a file nor a ref.
// The list is a part of the API: it is in the comment of GerritMergeRequestSpec.AdditionalArguments.
var (
	mergeFlags = []string{"-q", "--quiet", "-v", "--verbose", "--no-ff", "--allow-unrelated-histories"}

	mergeStrategies = regexp.MustCompile(`^(ort|recursive|resolve|ours|subtree)$`)

	mergeStrategyOptions = regexp.MustCompile(`^(ours|theirs|subtree|patience|histogram|` +
		`diff-algorithm=(histogram|minimal|myers|patience)|` +
		`ignore-(space-change|all-space|space-at-eol|cr-at-eol)|(no-)?renormalize|` +
		`no-renames|find-renames|(find-renames|rename-threshold)=[0-9]{1,3}%?)$`)

	mergeOptionValues = map[string]*regexp.Regexp{
		"-s":                mergeStrategies,
		"--strategy":        mergeStrategies,
		"-X":                mergeStrategyOptions,
		"--strategy-option": mergeStrategyOptions,
	}
)

func CheckMergeArguments(arguments []string) error {
	for i := 0; i < len(arguments); i++ {
		argument := arguments[i]
		if slices.Contains(mergeFlags, argument) {
			continue
		}

		name, value := splitMergeArgument(argument)
		values, ok := mergeOptionValues[name]

		if ok && name == argument && i+1 < len(arguments) {
			i++
			value = arguments[i]
			argument += " " + value
		}

		if !ok || !values.MatchString(value) {
			return refuse("additionalArguments", argument, "it is not a permitted merge option")
		}
	}

	return nil
}

func splitMergeArgument(argument string) (name, value string) {
	if strings.HasPrefix(argument, "--") {
		name, value, _ = strings.Cut(argument, "=")
		return name, value
	}

	nameLength := min(len(argument), len("-n"))

	return argument[:nameLength], argument[nameLength:]
}

func CheckTargetBranch(name string) error {
	if err := plumbing.NewBranchReferenceName(name).Validate(); err != nil || name == plumbing.HEAD.String() {
		return refuse("targetBranch", name, "it is not a branch name")
	}

	// In a push to refs/for/, Gerrit reads the text after this character as push options.
	if strings.Contains(name, "%") {
		return refuse("targetBranch", name, "it has the character %")
	}

	return nil
}
