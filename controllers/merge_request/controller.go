package mergerequest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-logr/logr"
	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/controllers/helper"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	"github.com/epam/edp-gerrit-operator/v2/pkg/client/git"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/gerrit"
	"github.com/epam/edp-gerrit-operator/v2/pkg/service/platform"
)

const (
	gerritKind            = "Gerrit"
	finalizerName         = "merge_request.gerrit.finalizer.name"
	StatusNew             = "NEW"
	StatusAbandoned       = "ABANDONED"
	StatusMerged          = "MERGED"
	MergeArgNoFastForward = "--no-ff"
	MergeArgCommitMessage = "-m"
)

type Reconcile struct {
	k8sClient       client.Client
	log             logr.Logger
	getGitClient    func(gerritInstance *gerritApi.Gerrit) (GitClient, error)
	getGerritClient func(ctx context.Context, instance *gerritApi.GerritMergeRequest) (GerritClient, error)
	gitWorkDir      string
}

type GitClient interface {
	Clone(projectName string) (projectPath string, err error)
	RemoveClone(projectName string) error
	Merge(projectName, sourceBranch, targetBranch string, options ...string) error
	Push(projectName string, remote string, refSpecs ...string) (pushOutput string, retErr error)
	GenerateChangeID() (string, error)
	SetProjectUser(projectName string, user *git.User) error
	CheckoutBranch(projectName, branch string) error
	Commit(projectName, message string, files []string, user *git.User) error
	CheckFilePath(projectName, filePath string, remove bool) (string, error)
	SetFileContents(projectName, filePath, contents string) error
	RemoveFile(projectName, filePath string) (bool, error)
}

type GerritClient interface {
	ChangeAbandon(changeID string) error
	ChangeGet(changeID string) (*gerritClient.Change, error)
}

type MRConfigMapFile struct {
	Path     string  `json:"path"`
	Contents *string `json:"contents"`
}

func NewReconcile(k8sClient client.Client, log logr.Logger,
	opts ...OptionFunc,
) helper.Controller {
	r := &Reconcile{
		k8sClient: k8sClient,
		log:       log,
	}

	for i := range opts {
		opts[i](r)
	}

	return r
}

type OptionFunc func(r *Reconcile)

func PrepareWorkDirectoryOption(gitWorkDirectory string) (OptionFunc, error) {
	if err := os.RemoveAll(gitWorkDirectory); err != nil {
		return nil, errors.Wrap(err, "unable to clean git work dir")
	}

	return func(r *Reconcile) {
		r.gitWorkDir = gitWorkDirectory
	}, nil
}

func PrepareGerritServiceOption(k8sClient client.Client, platformType string, scheme *runtime.Scheme) (OptionFunc, error) {
	ps, err := platform.NewService(platformType, scheme)
	if err != nil {
		return nil, errors.Wrap(err, "unable to create platform service")
	}

	return withGerritService(gerrit.NewComponentService(ps, k8sClient, scheme)), nil
}

func withGerritService(service gerrit.Interface) OptionFunc {
	return func(r *Reconcile) {
		r.getGitClient = func(gerritInstance *gerritApi.Gerrit) (GitClient, error) {
			gitClient, err := service.GetGitClient(gerritInstance, r.gitWorkDir)
			if err != nil {
				return nil, fmt.Errorf("failed to create git client: %w", err)
			}

			return gitClient, nil
		}
		r.getGerritClient = func(ctx context.Context, instance *gerritApi.GerritMergeRequest) (GerritClient, error) {
			gerritClientInst, err := helper.GetGerritClient(ctx, r.k8sClient, instance, instance.OwnerName(), service)
			if err != nil {
				return nil, fmt.Errorf("failed to create gerrit client: %w", err)
			}

			return gerritClientInst, nil
		}
	}
}

// setGerritOwner makes the Gerrit resource of the request its owner. The clients of the change use the owner.
// ownerName has priority over the owner of an earlier try, which can be the wrong one.
func (r *Reconcile) setGerritOwner(ctx context.Context, instance *gerritApi.GerritMergeRequest) (*gerritApi.Gerrit, error) {
	name := helper.FindCROwnerName(instance.OwnerName())
	owner := helper.GetGerritOwner(instance.OwnerReferences)

	if name == nil && owner != nil {
		name = &owner.Name
	}

	gerritInstance, err := helper.GetGerritInstance(ctx, r.k8sClient, name, instance.Namespace)
	if err != nil {
		return nil, err
	}

	if owner != nil && owner.Name == gerritInstance.Name {
		return gerritInstance, nil
	}

	gerritReference := metaV1.NewControllerRef(gerritInstance, gerritApi.GroupVersion.WithKind(gerritKind))

	instance.OwnerReferences = slices.DeleteFunc(instance.OwnerReferences, func(reference metaV1.OwnerReference) bool {
		return reference.Kind == gerritKind
	})

	// The API server accepts only one controller.
	if metaV1.GetControllerOfNoCopy(instance) != nil {
		gerritReference.Controller = nil
	}

	instance.OwnerReferences = append(instance.OwnerReferences, *gerritReference)

	if err := r.k8sClient.Update(ctx, instance); err != nil {
		return nil, errors.Wrap(err, "unable to update instance owner refs")
	}

	return gerritInstance, nil
}

func (r *Reconcile) SetupWithManager(mgr ctrl.Manager) error {
	pred := predicate.Funcs{
		UpdateFunc: isSpecUpdated,
	}

	err := ctrl.NewControllerManagedBy(mgr).
		For(&gerritApi.GerritMergeRequest{}, builder.WithPredicates(pred)).
		Complete(r)
	if err != nil {
		return fmt.Errorf("failed to setup GerritMergeRequest controller: %w", err)
	}

	return nil
}

func isSpecUpdated(e event.UpdateEvent) bool {
	oo, ok := e.ObjectOld.(*gerritApi.GerritMergeRequest)
	if !ok {
		return false
	}

	no, ok := e.ObjectNew.(*gerritApi.GerritMergeRequest)
	if !ok {
		return false
	}

	return !reflect.DeepEqual(oo.Spec, no.Spec) ||
		(oo.GetDeletionTimestamp().IsZero() && !no.GetDeletionTimestamp().IsZero())
}

// +kubebuilder:rbac:groups=v2.edp.epam.com,namespace=placeholder,resources=gerritmergerequests,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=v2.edp.epam.com,namespace=placeholder,resources=gerritmergerequests/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=v2.edp.epam.com,namespace=placeholder,resources=gerritmergerequests/finalizers,verbs=update
// +kubebuilder:rbac:groups="",namespace=placeholder,resources=configmaps,verbs=get;list;watch

func (r *Reconcile) Reconcile(ctx context.Context, request reconcile.Request) (result reconcile.Result, resError error) {
	reqLogger := r.log.WithValues("Request.Namespace", request.Namespace, "Request.Name", request.Name)
	reqLogger.V(2).Info("Reconciling GerritMergeRequest has been started")

	var instance gerritApi.GerritMergeRequest
	if err := r.k8sClient.Get(ctx, request.NamespacedName, &instance); err != nil {
		if k8sErrors.IsNotFound(err) {
			reqLogger.Info("instance not found")
			return
		}

		return reconcile.Result{}, errors.Wrap(err, "unable to get GerritMergeRequest instance")
	}

	if !instance.DeletionTimestamp.IsZero() && !helper.ContainsString(instance.Finalizers, finalizerName) {
		return reconcile.Result{}, nil
	}

	status, err := r.tryReconcile(ctx, &instance)
	if err == nil && !instance.DeletionTimestamp.IsZero() {
		reqLogger.Info("GerritMergeRequest is deleted")
		return reconcile.Result{}, nil
	}

	if err != nil {
		status = instance.Status.DeepCopy()
		status.Value = err.Error()
		result.RequeueAfter = time.Second * helper.DefaultRequeueTime

		// The controller does not watch the ConfigMap and the project. A change of the spec starts a reconcile at once.
		if errors.Is(err, git.ErrRefused) || errors.Is(err, git.ErrNothingToCommit) {
			result.RequeueAfter = helper.MaxTimeOut
		}

		reqLogger.Error(err, "an error has occurred while handling GerritMergeRequest", "name",
			request.Name)
	} else if status.Value == StatusNew {
		result.RequeueAfter = time.Second * helper.DefaultRequeueTime
	}

	if err := r.storeStatus(ctx, &instance, status); err != nil {
		resError = err
	}

	reqLogger.Info("Reconciling done")

	return
}

// storeStatus must not lose the change ID: the next reconcile then pushes a second change. An update is refused when the
// resource changed during the push, a patch is not.
func (r *Reconcile) storeStatus(
	ctx context.Context, instance *gerritApi.GerritMergeRequest, status *gerritApi.GerritMergeRequestStatus,
) error {
	ctx = context.WithoutCancel(ctx)

	// The status of the instance can be outdated. With an empty base, the patch has each field that is set.
	base := instance.DeepCopy()
	base.Status = gerritApi.GerritMergeRequestStatus{}
	instance.Status = *status

	isTemporary := func(err error) bool { return !k8sErrors.IsNotFound(err) }
	err := retry.OnError(retry.DefaultBackoff, isTemporary, func() error {
		return r.k8sClient.Status().Patch(ctx, instance, client.MergeFrom(base))
	})

	return errors.Wrap(client.IgnoreNotFound(err), "unable to store the status")
}

// tryReconcile returns the status and does not set it in the instance: each update of the instance reads the status of
// the cluster back into it.
func (r *Reconcile) tryReconcile(
	ctx context.Context, instance *gerritApi.GerritMergeRequest,
) (*gerritApi.GerritMergeRequestStatus, error) {
	isDeleted := !instance.DeletionTimestamp.IsZero()

	if !isDeleted && instance.Status.ChangeID == "" {
		// The cache can be older than the last reconcile. The API server refuses an update of an outdated resource.
		if err := r.k8sClient.Status().Update(ctx, instance); err != nil {
			return nil, errors.Wrap(err, "unable to check that no change exists")
		}

		status, err := r.createChange(ctx, instance)

		return status, errors.Wrap(err, "unable to create change")
	}

	if isDeleted {
		abandonChange := func() error { return r.abandonChange(ctx, instance) }

		return nil, helper.TryToDelete(ctx, r.k8sClient, instance, finalizerName, abandonChange)
	}

	gClient, err := r.getGerritClient(ctx, instance)

	// After each other error the request needs the finalizer: its delete abandons the change.
	if !helper.IsErrGerritInDeletion(err) {
		if finalizerErr := r.addFinalizer(ctx, instance); finalizerErr != nil {
			return nil, finalizerErr
		}
	}

	if err != nil {
		return nil, errors.Wrap(err, "unable to get change status: unable to get gerrit client")
	}

	change, err := gClient.ChangeGet(instance.Status.ChangeID)
	if err != nil {
		return nil, errors.Wrap(err, "unable to get change status: unable to get change id")
	}

	status := instance.Status.DeepCopy()
	status.Value = change.Status

	return status, nil
}

func (r *Reconcile) createChange(ctx context.Context,
	instance *gerritApi.GerritMergeRequest,
) (*gerritApi.GerritMergeRequestStatus, error) {
	// A refused request has the owner too: Kubernetes deletes it with the Gerrit resource.
	gerritInstance, err := r.setGerritOwner(ctx, instance)
	if err != nil {
		return nil, errors.Wrap(err, "unable to set the gerrit owner")
	}

	if err := helper.CheckGerritNotInDeletion(gerritInstance); err != nil {
		return nil, err
	}

	if err := checkGitArguments(instance); err != nil {
		return nil, err
	}

	// init git client
	gitClient, err := r.getGitClient(gerritInstance)
	if err != nil {
		return nil, errors.Wrap(err, "unable to init git client")
	}

	if err := r.addFinalizer(ctx, instance); err != nil {
		return nil, err
	}

	// clone project
	if _, err := gitClient.Clone(instance.Spec.ProjectName); err != nil {
		return nil, errors.Wrap(err, "unable to clone repo")
	}

	// clear cloned project
	defer func() {
		if remErr := gitClient.RemoveClone(instance.Spec.ProjectName); remErr != nil {
			r.log.Error(remErr, "unable to remove the clone", "name", instance.Name, "project", instance.Spec.ProjectName)
		}
	}()

	// generate change id for commit or merge
	changeID, err := gitClient.GenerateChangeID()
	if err != nil {
		return nil, errors.Wrap(err, "unable to generate change id")
	}

	// perform merge or commit files from config map
	if instance.Spec.SourceBranch != "" {
		err = mergeBranches(instance, gitClient, changeID)
		if err != nil {
			return nil, errors.Wrap(err, "unable to perform merge")
		}
	} else {
		err = r.commitFiles(ctx, instance, gitClient, changeID)
		if err != nil {
			return nil, errors.Wrap(err, "unable to commit files")
		}
	}

	// push changes for review
	refSpec := fmt.Sprintf("HEAD:refs/for/%s", instance.TargetBranch())

	pushMessage, err := gitClient.Push(instance.Spec.ProjectName, "origin", refSpec)
	if err != nil {
		return nil, errors.Wrap(err, "unable to push repo")
	}

	return &gerritApi.GerritMergeRequestStatus{
		ChangeID:  changeID,
		ChangeURL: extractMrURL(pushMessage),
		Value:     StatusNew,
	}, nil
}

func (r *Reconcile) addFinalizer(ctx context.Context, instance *gerritApi.GerritMergeRequest) error {
	if !controllerutil.AddFinalizer(instance, finalizerName) {
		return nil
	}

	return errors.Wrap(r.k8sClient.Update(ctx, instance), "unable to add the finalizer")
}

func checkGitArguments(instance *gerritApi.GerritMergeRequest) error {
	if instance.Spec.SourceBranch == "" && instance.Spec.ChangesConfigMap == "" {
		return fmt.Errorf("request %w: sourceBranch and changesConfigMap are empty", git.ErrRefused)
	}

	if err := git.CheckProjectName(instance.Spec.ProjectName); err != nil {
		return err
	}

	if err := git.CheckTargetBranch(instance.TargetBranch()); err != nil {
		return err
	}

	if instance.Spec.SourceBranch == "" {
		return nil
	}

	return git.CheckMergeArguments(instance.Spec.AdditionalArguments)
}

func (r *Reconcile) commitFiles(ctx context.Context, instance *gerritApi.GerritMergeRequest, gitClient GitClient, changeID string) error {
	var cMap corev1.ConfigMap
	if err := r.k8sClient.Get(ctx, types.NamespacedName{
		Namespace: instance.Namespace,
		Name:      instance.Spec.ChangesConfigMap,
	}, &cMap); err != nil {
		return errors.Wrap(err, "unable to get files config map")
	}

	if err := gitClient.CheckoutBranch(instance.Spec.ProjectName, instance.TargetBranch()); err != nil {
		return errors.Wrap(err, "unable to checkout branch")
	}

	// All paths are checked against the project as cloned, before the first write.
	files := make([]MRConfigMapFile, 0, len(cMap.Data))

	for key, mrContents := range cMap.Data {
		mrFile, err := decodeFile(mrContents)
		if err != nil {
			return fmt.Errorf("config map entry %w: %q: %w", git.ErrRefused, key, err)
		}

		checkedPath, err := gitClient.CheckFilePath(instance.Spec.ProjectName, mrFile.Path, mrFile.Contents == nil)
		if err != nil {
			return errors.Wrap(err, "unable to check file path")
		}

		mrFile.Path = checkedPath
		files = append(files, mrFile)
	}

	addFiles := make([]string, 0, len(files))

	for _, mrFile := range files {
		fileChanged := true

		if mrFile.Contents != nil {
			if err := gitClient.SetFileContents(instance.Spec.ProjectName, mrFile.Path, *mrFile.Contents); err != nil {
				return errors.Wrap(err, "unable to set file contents")
			}
		} else {
			var err error

			fileChanged, err = gitClient.RemoveFile(instance.Spec.ProjectName, mrFile.Path)
			if err != nil {
				return errors.Wrap(err, "unable to remove file")
			}
		}

		if fileChanged {
			addFiles = append(addFiles, mrFile.Path)
		}
	}

	gitUser := &git.User{Name: instance.Spec.AuthorName, Email: instance.Spec.AuthorEmail}
	message := commitMessage(instance.CommitMessage(), changeID)

	if err := gitClient.Commit(instance.Spec.ProjectName, message, addFiles, gitUser); err != nil {
		if errors.Is(err, git.ErrNothingToCommit) {
			return errors.Wrapf(err, "config map %q changes nothing in the project", cMap.Name)
		}

		return errors.Wrap(err, "unable to commit changes")
	}

	return nil
}

func decodeFile(contents string) (MRConfigMapFile, error) {
	var mrFile MRConfigMapFile

	// The decoder reads only the first JSON value.
	if !json.Valid([]byte(contents)) {
		return mrFile, errors.New("it is not one JSON value")
	}

	decoder := json.NewDecoder(strings.NewReader(contents))
	decoder.DisallowUnknownFields()

	err := decoder.Decode(&mrFile)

	return mrFile, err
}

func mergeBranches(instance *gerritApi.GerritMergeRequest, gitClient GitClient, changeID string) error {
	projectName := instance.Spec.ProjectName
	gitUser := &git.User{Name: instance.Spec.AuthorName, Email: instance.Spec.AuthorEmail}

	if err := gitClient.SetProjectUser(projectName, gitUser); err != nil {
		return errors.Wrap(err, "unable to set project author")
	}

	mergeArguments := []string{
		MergeArgNoFastForward,
		MergeArgCommitMessage,
		commitMessage(instance.CommitMessage(), changeID),
	}
	if len(instance.Spec.AdditionalArguments) > 0 {
		mergeArguments = append(mergeArguments, instance.Spec.AdditionalArguments...)
	}

	sourceBranch := fmt.Sprintf("origin/%s", instance.Spec.SourceBranch)
	if err := gitClient.Merge(projectName, sourceBranch, instance.TargetBranch(), mergeArguments...); err != nil {
		if errors.Is(err, git.ErrNothingToCommit) {
			return errors.Wrapf(err, "source branch %q has nothing to merge into target branch %q",
				instance.Spec.SourceBranch, instance.TargetBranch())
		}

		return errors.Wrap(err, "unable to merge branches")
	}

	return nil
}

func commitMessage(commitMessage, changeID string) string {
	return fmt.Sprintf("%s\n\nChange-Id: %s", commitMessage, changeID)
}

func extractMrURL(pushMessage string) string {
	return regexp.MustCompile(
		`https?://(www\.)?[-a-zA-Z0-9@:%._+~#=]{1,256}\.[a-zA-Z0-9()]{1,6}\b([-a-zA-Z0-9()@:%_+.~#?&/=]*)`).
		FindString(pushMessage)
}

func (r *Reconcile) abandonChange(ctx context.Context, instance *gerritApi.GerritMergeRequest) error {
	if instance.Status.ChangeID == "" {
		return nil
	}

	gClient, err := r.getGerritClient(ctx, instance)
	if helper.IsErrGerritGone(err) {
		r.log.Info("Gerrit resource is gone or in deletion, the change is not abandoned", "name", instance.Name, "changeID", instance.Status.ChangeID)
		return nil
	}

	if err != nil {
		return errors.Wrap(err, "unable to get gerrit client")
	}

	change, err := gClient.ChangeGet(instance.Status.ChangeID)
	if gerritClient.IsErrDoesNotExist(err) {
		r.log.Info("Change not found in Gerrit, it is not abandoned", "name", instance.Name, "changeID", instance.Status.ChangeID)
		return nil
	}

	if err != nil {
		return errors.Wrap(err, "unable to get change id")
	}

	if change.Status != StatusNew {
		return nil
	}

	if err := gClient.ChangeAbandon(instance.Status.ChangeID); err != nil && !gerritClient.IsErrDoesNotExist(err) {
		return errors.Wrap(err, "unable to abandon change")
	}

	return nil
}
