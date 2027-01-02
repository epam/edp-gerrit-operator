package git

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/pkg/errors"
)

var (
	ErrRefused         = errors.New("is refused")
	ErrNothingToCommit = errors.New("nothing to commit")
)

// maxDirNameLength is the limit of the usual Linux file systems, in bytes.
const maxDirNameLength = 255

// changeIDSize is the number of bytes in a Gerrit Change-Id: "I" and 40 hexadecimal characters.
const changeIDSize = 20

const defaultTimeLimit = 5 * time.Minute

type Client struct {
	username, password string
	workingDir         string
	gerritBaseURL      string
	timeLimit          time.Duration
}

type User struct {
	Name  string
	Email string
}

func New(gerritBaseURL, workingDir, username, password string) *Client {
	return &Client{
		workingDir:    workingDir,
		username:      username,
		password:      password,
		gerritBaseURL: strings.TrimRight(gerritBaseURL, "/"),
		timeLimit:     defaultTimeLimit,
	}
}

func (c *Client) GerritBaseURL() string {
	return c.gerritBaseURL
}

func (c *Client) projectPath(projectName string) string {
	return path.Join(c.workingDir, cloneDirName(projectName))
}

// Gerrit can have the projects "team" and "team/app". One clone must not be in the directory of the other clone.
func cloneDirName(projectName string) string {
	name := url.PathEscape(projectName)
	if len(name) > maxDirNameLength {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(projectName)))
	}

	return name
}

func CheckProjectName(projectName string) error {
	if !filepath.IsLocal(projectName) || path.Clean(projectName) == "." {
		return refuse("projectName", projectName, "it is not a path below the root of the projects")
	}

	address, err := url.Parse("/" + projectName)
	if err != nil || address.Path != "/"+projectName {
		return refuse("projectName", projectName, "it has a character that changes the address of the project")
	}

	return nil
}

// CheckFilePath returns filePath in the form that SetFileContents, RemoveFile and Commit accept: relative to the
// project directory, without a leading slash.
// The error wraps ErrRefused if the path is not the path of a project file.
// remove accepts a symbolic link and an empty directory, which is a submodule in a clone.
func (c *Client) CheckFilePath(projectName, filePath string, remove bool) (string, error) {
	name, err := cleanFilePath(filePath)
	if err != nil {
		return "", err
	}

	r, err := git.PlainOpen(c.projectPath(projectName))
	if err != nil {
		return "", errors.Wrap(err, "unable to open repository")
	}

	w, err := r.Worktree()
	if err != nil {
		return "", errors.Wrap(err, "unable to get repo worktree")
	}

	idx, err := r.Storer.Index()
	if err != nil {
		return "", errors.Wrap(err, "unable to read repository index")
	}

	for _, entry := range idx.Entries {
		if entry.Mode == filemode.Submodule && strings.HasPrefix(name, entry.Name+"/") {
			return "", refuseFilePath(filePath, "it is in a submodule")
		}
	}

	// This file system gives an error for each path that Commit cannot add, also for a path through a symbolic link.
	info, err := w.Filesystem.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return name, nil
	}

	if err != nil {
		return "", refuseFilePath(filePath, err.Error())
	}

	if !remove && !info.Mode().IsRegular() {
		return "", refuseFilePath(filePath, "it is not a regular file")
	}

	if info.IsDir() {
		entries, err := w.Filesystem.ReadDir(name)
		if err != nil {
			return "", errors.Wrapf(err, "unable to read directory: %s", name)
		}

		if len(entries) > 0 {
			return "", refuseFilePath(filePath, "it is a directory with files")
		}
	}

	return name, nil
}

// SetFileContents creates the absent parent directories of the file.
func (c *Client) SetFileContents(projectName, filePath, contents string) error {
	root, name, err := c.openProjectFile(projectName, filePath)
	if err != nil {
		return err
	}

	defer func() { _ = root.Close() }()

	if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
		return errors.Wrapf(err, "unable to create directory of file: %s", name)
	}

	if err := root.WriteFile(name, []byte(contents), 0o666); err != nil {
		return errors.Wrapf(err, "unable to write file: %s", name)
	}

	return nil
}

// RemoveFile returns false if the file does not exist.
func (c *Client) RemoveFile(projectName, filePath string) (bool, error) {
	root, name, err := c.openProjectFile(projectName, filePath)
	if err != nil {
		return false, err
	}

	defer func() { _ = root.Close() }()

	if err := root.Remove(name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}

		return false, errors.Wrapf(err, "unable to remove file: %s", name)
	}

	return true, nil
}

// openProjectFile returns the project directory and the path of the file in it.
// Access through the returned root cannot leave the project directory.
func (c *Client) openProjectFile(projectName, filePath string) (*os.Root, string, error) {
	name, err := cleanFilePath(filePath)
	if err != nil {
		return nil, "", err
	}

	root, err := os.OpenRoot(c.projectPath(projectName))
	if err != nil {
		return nil, "", errors.Wrap(err, "unable to open project directory")
	}

	return root, name, nil
}

func cleanFilePath(filePath string) (string, error) {
	name := path.Clean(strings.TrimLeft(filePath, "/"))
	if name == "." || !filepath.IsLocal(name) {
		return "", refuseFilePath(filePath, "it is not a file in the project directory")
	}

	for segment := range strings.SplitSeq(name, "/") {
		if strings.EqualFold(segment, git.GitDirName) {
			return "", refuseFilePath(filePath, "it is in a Git directory")
		}
	}

	return name, nil
}

func refuseFilePath(filePath, reason string) error {
	return refuse("file path", filePath, reason)
}

func refuse(input, value, reason string) error {
	return fmt.Errorf("%s %w: %q: %s", input, ErrRefused, value, reason)
}

// Clone replaces an earlier clone of the project.
func (c *Client) Clone(projectName string) (projectPath string, err error) {
	projectPath, err = c.newClonePath(projectName)
	if err != nil {
		return "", err
	}

	ctx, cancel := c.withTimeLimit()
	defer cancel()

	_, err = git.PlainCloneContext(ctx, projectPath, false, &git.CloneOptions{
		Auth: c.auth(),
		URL:  c.projectURL(projectName),
	})
	if err != nil {
		return "", c.remoteError("unable to clone repository", err, "")
	}

	return projectPath, nil
}

// CloneRef replaces an earlier clone of the project with a clone that has only ref, and makes ref the detached HEAD.
// Clone fails for a project that has no branch.
func (c *Client) CloneRef(projectName, ref string) (string, error) {
	projectPath, err := c.newClonePath(projectName)
	if err != nil {
		return "", err
	}

	r, err := git.PlainInit(projectPath, false)
	if err != nil {
		return "", errors.Wrap(err, "unable to create repository")
	}

	_, err = r.CreateRemote(&config.RemoteConfig{Name: git.DefaultRemoteName, URLs: []string{c.projectURL(projectName)}})
	if err != nil {
		return "", errors.Wrap(err, "unable to create remote")
	}

	fetched := plumbing.NewRemoteReferenceName(git.DefaultRemoteName, strings.TrimPrefix(ref, "refs/"))

	ctx, cancel := c.withTimeLimit()
	defer cancel()

	err = r.FetchContext(ctx, &git.FetchOptions{
		Auth:     c.auth(),
		RefSpecs: []config.RefSpec{config.RefSpec("+" + ref + ":" + fetched.String())},
		Tags:     git.NoTags,
	})
	if err != nil {
		return "", c.remoteError("unable to fetch "+ref, err, "")
	}

	commit, err := r.Reference(fetched, true)
	if err != nil {
		return "", errors.Wrapf(err, "unable to read %s", ref)
	}

	w, err := r.Worktree()
	if err != nil {
		return "", errors.Wrap(err, "unable to get repo worktree")
	}

	if err := w.Checkout(&git.CheckoutOptions{Hash: commit.Hash()}); err != nil {
		return "", errors.Wrapf(err, "unable to checkout %s", ref)
	}

	return projectPath, nil
}

// newClonePath removes an earlier clone of the project and returns the path for a new one.
func (c *Client) newClonePath(projectName string) (string, error) {
	if err := CheckProjectName(projectName); err != nil {
		return "", err
	}

	if err := c.RemoveClone(projectName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}

	return c.projectPath(projectName), nil
}

func (c *Client) projectURL(projectName string) string {
	return fmt.Sprintf("%s/%s", c.gerritBaseURL, projectName)
}

func (c *Client) RemoveClone(projectName string) error {
	root, err := os.OpenRoot(c.workingDir)
	if err != nil {
		return errors.Wrap(err, "unable to open working directory")
	}

	defer func() { _ = root.Close() }()

	if err := root.RemoveAll(cloneDirName(projectName)); err != nil {
		return errors.Wrapf(err, "unable to remove clone of project: %s", projectName)
	}

	return nil
}

// Merge returns ErrNothingToCommit if targetBranch has all commits of sourceBranch.
func (c *Client) Merge(projectName, sourceBranch, targetBranch string, options ...string) error {
	projectDir := c.projectPath(projectName)

	// With "--", Git does not take the branch name for a file name.
	cmd := exec.Command("git", "checkout", targetBranch, "--")
	cmd.Dir = projectDir

	bts, err := cmd.CombinedOutput()
	if err != nil {
		return errors.Wrap(err, string(bts))
	}

	cmd = exec.Command("git", "merge-base", "--is-ancestor", sourceBranch, "HEAD")
	cmd.Dir = projectDir

	// Each error, also an unknown branch, is left to the merge.
	if cmd.Run() == nil {
		return ErrNothingToCommit
	}

	mergeOpts := []string{"merge", sourceBranch}
	mergeOpts = append(mergeOpts, options...)

	cmd = exec.Command("git", mergeOpts...)
	cmd.Dir = projectDir

	bts, err = cmd.CombinedOutput()
	if err != nil {
		return errors.Wrap(err, string(bts))
	}

	return nil
}

func (c *Client) Commit(projectName, message string, files []string, user *User) error {
	projectPath := c.projectPath(projectName)

	r, err := git.PlainOpen(projectPath)
	if err != nil {
		return errors.Wrap(err, "unable to open repository")
	}

	w, err := r.Worktree()
	if err != nil {
		return errors.Wrap(err, "unable to get repo worktree")
	}

	for _, f := range files {
		if _, err := w.Add(f); err != nil {
			return errors.Wrapf(err, "unable to add file: %s", f)
		}
	}

	_, err = w.Commit(message, &git.CommitOptions{
		Author: &object.Signature{Name: user.Name, Email: user.Email, When: time.Now()},
	})
	if errors.Is(err, git.ErrEmptyCommit) {
		return ErrNothingToCommit
	}

	if err != nil {
		return errors.Wrap(err, "unable to perform git commit")
	}

	return nil
}

func (c *Client) SetProjectUser(projectName string, user *User) error {
	r, err := git.PlainOpen(c.projectPath(projectName))
	if err != nil {
		return errors.Wrap(err, "unable to open repository")
	}

	repoConf, err := r.Config()
	if err != nil {
		return errors.Wrap(err, "unable to get repo config")
	}

	repoConf.User = struct {
		Name  string
		Email string
	}{Name: user.Name, Email: user.Email}

	if err := r.SetConfig(repoConf); err != nil {
		return errors.Wrap(err, "unable to set project user")
	}

	return nil
}

// CheckoutBranch refuses each branch other than the default branch: Clone creates no other local branch.
func (c *Client) CheckoutBranch(projectName, branch string) error {
	projectPath := c.projectPath(projectName)

	r, err := git.PlainOpen(projectPath)
	if err != nil {
		return errors.Wrap(err, "unable to open repository")
	}

	w, err := r.Worktree()
	if err != nil {
		return errors.Wrap(err, "unable to get repo worktree")
	}

	err = w.Checkout(&git.CheckoutOptions{Branch: plumbing.NewBranchReferenceName(branch)})
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return refuse("targetBranch", branch, "it is not the default branch of the project")
	}

	if err != nil {
		return errors.Wrapf(err, "unable to checkout to branch: %s", branch)
	}

	return nil
}

func (c *Client) Push(projectName, remote string, refSpecs ...string) (string, error) {
	r, err := git.PlainOpen(c.projectPath(projectName))
	if err != nil {
		return "", errors.Wrap(err, "unable to open repository")
	}

	commitSpecs := make([]config.RefSpec, 0, len(refSpecs))

	for _, refSpec := range refSpecs {
		source, target, _ := strings.Cut(refSpec, ":")

		// go-git does not push a source that is a symbolic reference, such as HEAD on a branch.
		commit, err := r.ResolveRevision(plumbing.Revision(source))
		if err != nil {
			return "", errors.Wrapf(err, "unable to find the commit of %s", source)
		}

		commitSpecs = append(commitSpecs, config.RefSpec(commit.String()+":"+target))
	}

	ctx, cancel := c.withTimeLimit()
	defer cancel()

	var progress strings.Builder

	err = r.PushContext(ctx, &git.PushOptions{
		RemoteName: remote,
		Auth:       c.auth(),
		RefSpecs:   commitSpecs,
		Progress:   &progress,
	})
	if err != nil {
		return "", c.remoteError("unable to push "+strings.Join(refSpecs, " "), err, progress.String())
	}

	return progress.String(), nil
}

func (c *Client) withTimeLimit() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), c.timeLimit)
}

func (c *Client) auth() *http.BasicAuth {
	return &http.BasicAuth{Username: c.username, Password: c.password}
}

func (c *Client) remoteError(action string, err error, messages string) error {
	var lines []string

	for line := range strings.Lines(c.withoutCredential(err.Error() + "\n" + messages)) {
		line = strings.TrimSpace(line)
		// Gerrit overwrites its progress line with a carriage return.
		line = line[strings.LastIndex(line, "\r")+1:]

		if line != "" {
			lines = append(lines, line)
		}
	}

	return errors.Errorf("%s: %s", action, strings.Join(lines, "\n"))
}

func (c *Client) withoutCredential(text string) string {
	if c.password == "" {
		return text
	}

	const hidden = "***"

	credential := url.UserPassword(c.username, c.password).String()
	_, escapedPassword, _ := strings.Cut(credential, ":")

	return strings.NewReplacer(credential+"@", "", escapedPassword, hidden, c.password, hidden).Replace(text)
}

func (*Client) GenerateChangeID() (string, error) {
	id := make([]byte, changeIDSize)
	_, _ = rand.Read(id)

	return fmt.Sprintf("I%x", id), nil
}
