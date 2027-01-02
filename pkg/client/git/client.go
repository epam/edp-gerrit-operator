package git

import (
	"crypto/sha1"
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
	"github.com/go-logr/logr"
	"github.com/google/uuid"
	"github.com/pkg/errors"
	ctrl "sigs.k8s.io/controller-runtime"
)

var (
	ErrRefused         = errors.New("is refused")
	ErrNothingToCommit = errors.New("nothing to commit")
)

// maxDirNameLength is the limit of the usual Linux file systems, in bytes.
const maxDirNameLength = 255

type Client struct {
	username, password string
	workingDir         string
	gerritBaseURL      string
	log                logr.Logger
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
		log:           ctrl.Log.WithName("client_git"),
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

	_, err = git.PlainClone(
		projectPath, false, &git.CloneOptions{
			Auth: &http.BasicAuth{
				Username: c.username,
				Password: c.password,
			},
			URL: c.projectURL(projectName),
		})

	if err != nil {
		return "", errors.Wrap(err, "unable to clone repository")
	}

	return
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

	_, err = c.runOnRemote(projectName, git.DefaultRemoteName, "fetch", "+"+ref+":"+fetched.String())
	if err != nil {
		return "", errors.Wrapf(err, "unable to fetch %s", ref)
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
	return c.runOnRemote(projectName, remote, "push", refSpecs...)
}

// runOnRemote runs a Git command on the remote with the credential of the client.
// The error has no credential.
func (c *Client) runOnRemote(projectName, remote, command string, refSpecs ...string) (string, error) {
	projectPath := c.projectPath(projectName)

	r, err := git.PlainOpen(projectPath)
	if err != nil {
		return "", errors.Wrap(err, "")
	}

	unsecureRemoteName := fmt.Sprintf("unsecure_%s", remote)

	_, err = c.createRemoteWithCredential(r, remote, unsecureRemoteName)
	if err != nil {
		return "", errors.Wrap(err, "unable to create new remote")
	}

	defer func() {
		if err := r.DeleteRemote(unsecureRemoteName); err != nil {
			c.log.Error(err, "unable to delete the temporary remote", "project", projectName)
		}
	}()

	// Git has no time limit for a server that does not answer. This one ends the command after 60 seconds with no data.
	args := []string{"-c", "http.lowSpeedLimit=1", "-c", "http.lowSpeedTime=60", command, unsecureRemoteName}
	args = append(args, refSpecs...)

	cmd := exec.Command("git", args...)
	cmd.Dir = projectPath

	bts, err := cmd.CombinedOutput()
	if err != nil {
		return "", errors.Wrap(err, c.withoutCredential(string(bts)))
	}

	return string(bts), nil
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

func (c *Client) createRemoteWithCredential(repo *git.Repository, baseRemoteName, newRemoteName string) (*git.Remote, error) {
	origin, err := repo.Remote(baseRemoteName)
	if err != nil {
		return nil, errors.Wrap(err, "unable to get origin remote")
	}

	if len(origin.Config().URLs) == 0 {
		return nil, errors.New("remote does not have valid urls")
	}

	originURL, err := url.Parse(origin.Config().URLs[0])
	if err != nil {
		return nil, errors.Wrap(err, "unable to parse origin url")
	}

	originURL.User = url.UserPassword(c.username, c.password)

	newRemote, err := repo.CreateRemote(&config.RemoteConfig{
		Name: newRemoteName, URLs: []string{originURL.String()},
	})
	if err != nil {
		return nil, errors.Wrap(err, "unable to create remote")
	}

	return newRemote, nil
}

func (*Client) GenerateChangeID() (string, error) {
	changeID, err := uuid.NewRandom()
	if err != nil {
		return "", fmt.Errorf("failed to generate uuid, %w", err)
	}

	h := sha1.New()
	if _, err := h.Write([]byte(changeID.String())); err != nil {
		return "", fmt.Errorf("failed to write to hash: %w", err)
	}

	return fmt.Sprintf("I%x", h.Sum(nil)), nil
}
