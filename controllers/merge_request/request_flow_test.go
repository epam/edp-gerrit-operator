package mergerequest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	coreV1 "k8s.io/api/core/v1"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	commonmock "github.com/epam/edp-common/pkg/mock"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/controllers/helper"
	gmock "github.com/epam/edp-gerrit-operator/v2/mock/gerrit"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
	gerritClientMocks "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit/mocks"
)

const (
	testNamespace = "ns"
	testGerrit    = "gerrit"
	testChangeID  = "I123"

	defaultRequeue = time.Second * helper.DefaultRequeueTime
)

var errServer = errors.New("status: 503")

type requestFixture struct {
	rec          *Reconcile
	k8sClient    client.WithWatch
	service      *gmock.Interface
	gerritClient *gerritClientMocks.ClientInterface
	logger       *commonmock.Logger
	key          client.ObjectKey
}

func newRequestFixture(
	t *testing.T, mergeRequest *gerritApi.GerritMergeRequest, funcs interceptor.Funcs, objects ...client.Object,
) *requestFixture {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, gerritApi.AddToScheme(scheme))
	require.NoError(t, coreV1.AddToScheme(scheme))

	mergeRequest.Name, mergeRequest.Namespace = "mr", testNamespace
	mergeRequest.Spec.AuthorName, mergeRequest.Spec.AuthorEmail = "John Doe", "john@example.com"

	f := &requestFixture{
		k8sClient: fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(mergeRequest).
			WithObjects(append(objects, mergeRequest)...).Build(),
		service:      gmock.NewInterface(t),
		gerritClient: gerritClientMocks.NewClientInterface(t),
		logger:       &commonmock.Logger{},
		key:          client.ObjectKeyFromObject(mergeRequest),
	}

	rec, ok := NewReconcile(interceptor.NewClient(f.k8sClient, funcs), logr.New(f.logger), withGerritService(f.service)).(*Reconcile)
	require.True(t, ok)

	f.rec = rec

	return f
}

func (f *requestFixture) useGitClient(gitClient GitClient) {
	f.rec.getGitClient = func(*gerritApi.Gerrit) (GitClient, error) {
		return gitClient, nil
	}
}

func (f *requestFixture) reconcile(t *testing.T) reconcile.Result {
	t.Helper()

	result, err := f.rec.Reconcile(context.Background(), reconcile.Request{NamespacedName: f.key})
	require.NoError(t, err)

	return result
}

func (f *requestFixture) stored(t *testing.T) *gerritApi.GerritMergeRequest {
	t.Helper()

	var stored gerritApi.GerritMergeRequest
	require.NoError(t, f.k8sClient.Get(context.Background(), f.key, &stored))

	return &stored
}

func newGerrit(name string) *gerritApi.Gerrit {
	return &gerritApi.Gerrit{ObjectMeta: metaV1.ObjectMeta{Name: name, Namespace: testNamespace}}
}

func gerritOwner(name string) metaV1.OwnerReference {
	return metaV1.OwnerReference{APIVersion: gerritApi.GroupVersion.String(), Kind: gerritKind, Name: name}
}

func gerritInDeletion() *gerritApi.Gerrit {
	instance := newGerrit(testGerrit)
	instance.Finalizers = []string{metaV1.FinalizerDeleteDependents}
	instance.DeletionTimestamp = &metaV1.Time{Time: time.Now()}

	return instance
}

func newMergeRequest() *gerritApi.GerritMergeRequest {
	return &gerritApi.GerritMergeRequest{Spec: gerritApi.GerritMergeRequestSpec{ProjectName: testProject, SourceBranch: sourceBranch}}
}

func gerritNamed(name string) any {
	return mock.MatchedBy(func(instance *gerritApi.Gerrit) bool { return instance.Name == name })
}

func TestReconcile_UsesOneGerrit(t *testing.T) {
	otherGerrit := gerritOwner("other")
	notGerrit := metaV1.OwnerReference{APIVersion: "v1", Kind: "ConfigMap", Name: "parent", Controller: helper.NewTrue()}

	tests := []struct {
		name       string
		ownerName  string
		owners     []metaV1.OwnerReference
		want       string
		wantOwners []string
	}{
		{name: "no owner name", want: testGerrit, wantOwners: []string{testGerrit}},
		{name: "owner name", ownerName: "other", want: "other", wantOwners: []string{"other"}},
		{name: "owner reference", owners: []metaV1.OwnerReference{otherGerrit}, want: "other", wantOwners: []string{"other"}},
		{name: "owner name and another owner reference", ownerName: testGerrit, owners: []metaV1.OwnerReference{otherGerrit}, want: testGerrit, wantOwners: []string{testGerrit}},
		{name: "owner that is not a Gerrit resource", owners: []metaV1.OwnerReference{notGerrit}, want: testGerrit, wantOwners: []string{"parent", testGerrit}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := newProjectFixture(t)

			mergeRequest := newMergeRequest()
			mergeRequest.Spec.OwnerName = tt.ownerName
			mergeRequest.OwnerReferences = tt.owners

			f := newRequestFixture(t, mergeRequest, interceptor.Funcs{}, newGerrit(testGerrit), newGerrit("other"))
			f.rec.gitWorkDir = project.workDir
			f.service.On("GetGitClient", gerritNamed(tt.want), project.workDir).Return(project.gitClient.Client, nil).Once()
			f.service.On("GetRestClient", gerritNamed(tt.want)).Return(f.gerritClient, nil).Once()

			assert.Equal(t, defaultRequeue, f.reconcile(t).RequeueAfter)

			status := f.stored(t).Status
			require.Equal(t, StatusNew, status.Value)
			assert.NotNil(t, project.pushedCommit(t))

			var owners []string

			controllers := 0

			for _, owner := range f.stored(t).OwnerReferences {
				owners = append(owners, owner.Name)

				if owner.Controller != nil && *owner.Controller {
					controllers++
				}
			}

			assert.Equal(t, tt.wantOwners, owners)
			assert.LessOrEqual(t, controllers, 1, "the API server refuses two controllers")

			f.gerritClient.On("ChangeGet", status.ChangeID).Return(&gerritClient.Change{Status: StatusMerged}, nil).Once()

			assert.Zero(t, f.reconcile(t))
			assert.Equal(t, StatusMerged, f.stored(t).Status.Value)
		})
	}
}

func TestReconcile_OwnerNameIsCorrected(t *testing.T) {
	project := newProjectFixture(t)
	f := newRequestFixture(t, newMergeRequest(), interceptor.Funcs{}, newGerrit(testGerrit), newGerrit("other"))

	f.service.On("GetGitClient", gerritNamed(testGerrit), mock.Anything).Return(nil, errServer).Once()
	f.reconcile(t)

	stored := f.stored(t)
	stored.Spec.OwnerName = "other"
	require.NoError(t, f.k8sClient.Update(context.Background(), stored))

	f.service.On("GetGitClient", gerritNamed("other"), mock.Anything).Return(project.gitClient.Client, nil).Once()
	f.reconcile(t)
	assert.Equal(t, StatusNew, f.stored(t).Status.Value)
}

func TestReconcile_NoGerrit(t *testing.T) {
	f := newRequestFixture(t, newMergeRequest(), interceptor.Funcs{})

	assert.Equal(t, defaultRequeue, f.reconcile(t).RequeueAfter)
	assert.Contains(t, f.stored(t).Status.Value, "no root gerrits found")
}

func TestReconcile_GitClientError(t *testing.T) {
	f := newRequestFixture(t, newMergeRequest(), interceptor.Funcs{}, newGerrit(testGerrit))
	f.service.On("GetGitClient", mock.Anything, mock.Anything).Return(nil, errServer)

	assert.Equal(t, defaultRequeue, f.reconcile(t).RequeueAfter)
	assert.Contains(t, f.stored(t).Status.Value, errServer.Error())
}

func TestReconcile_RequestCannotPass(t *testing.T) {
	configMapEntry := func(value string) map[string]string {
		return map[string]string{"add docs": value}
	}

	tests := []struct {
		name string
		spec gerritApi.GerritMergeRequestSpec
		data map[string]string
		want []string
	}{
		{
			name: "entry with an unknown key",
			spec: gerritApi.GerritMergeRequestSpec{ChangesConfigMap: changesConfigMap},
			data: configMapEntry(`{"path": "dir/existing.txt", "content": "new"}`),
			want: []string{`config map entry is refused: "add docs"`, `"content"`},
		},
		{
			name: "entry is not JSON",
			spec: gerritApi.GerritMergeRequestSpec{ChangesConfigMap: changesConfigMap},
			data: configMapEntry("path: new.txt"),
			want: []string{`config map entry is refused: "add docs"`, "JSON"},
		},
		{
			name: "entry is empty",
			spec: gerritApi.GerritMergeRequestSpec{ChangesConfigMap: changesConfigMap},
			data: configMapEntry(""),
			want: []string{`config map entry is refused: "add docs"`, "JSON"},
		},
		{
			name: "entry has two JSON values",
			spec: gerritApi.GerritMergeRequestSpec{ChangesConfigMap: changesConfigMap},
			data: configMapEntry(`{"path": "a.txt", "contents": "a"} {"path": "b.txt", "contents": "b"}`),
			want: []string{`config map entry is refused: "add docs"`, "JSON"},
		},
		{
			name: "entry is not a JSON object",
			spec: gerritApi.GerritMergeRequestSpec{ChangesConfigMap: changesConfigMap},
			data: configMapEntry(`["new.txt"]`),
			want: []string{`config map entry is refused: "add docs"`},
		},
		{
			name: "config map for a branch that is not the default branch",
			spec: gerritApi.GerritMergeRequestSpec{ChangesConfigMap: changesConfigMap, TargetBranch: sourceBranch},
			data: configMapEntry(`{"path": "new.txt", "contents": "new"}`),
			want: []string{`targetBranch is refused: "feature"`},
		},
		{
			name: "no source branch and no config map",
			want: []string{"is refused: sourceBranch and changesConfigMap are empty"},
		},
		{
			name: "source branch is in the target branch",
			spec: gerritApi.GerritMergeRequestSpec{SourceBranch: "master", TargetBranch: sourceBranch},
			want: []string{`source branch "master" has nothing to merge into target branch "feature"`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := newProjectFixture(t)
			tt.spec.ProjectName = testProject

			status, result := project.reconcileSpec(t, tt.spec, tt.data)

			for _, want := range tt.want {
				assert.Contains(t, status.Value, want)
			}

			assert.Empty(t, status.ChangeID)
			assert.Equal(t, helper.MaxTimeOut, result.RequeueAfter)
			assert.Zero(t, project.gitClient.fileChanges)
			assert.Zero(t, project.gitClient.pushes)
		})
	}
}

func TestReconcile_ConfigMapEntryWithOnlyPath(t *testing.T) {
	project := newProjectFixture(t)

	status, _ := project.reconcileSpec(t, gerritApi.GerritMergeRequestSpec{
		ProjectName: testProject, ChangesConfigMap: changesConfigMap,
	}, map[string]string{"remove": `{"path": "dir/existing.txt"}`})
	require.Equal(t, StatusNew, status.Value)

	_, err := project.pushedCommit(t).File(existingFile)
	require.Error(t, err)
}

func TestReconcile_KeepsChangeID(t *testing.T) {
	removeErr := errors.New("directory is not empty")

	tests := []struct {
		name         string
		prepare      func(t *testing.T, project *projectFixture, f *requestFixture)
		failedWrites int
		wantLog      error
	}{
		{
			name: "the clone is not removed",
			prepare: func(_ *testing.T, project *projectFixture, _ *requestFixture) {
				project.gitClient.removeErr = removeErr
			},
			wantLog: removeErr,
		},
		{
			name: "the temporary remote is not deleted",
			prepare: func(t *testing.T, project *projectFixture, _ *requestFixture) {
				project.gitClient.beforePush = func() {
					hooksDir := filepath.Join(project.workDir, testProject, ".git/hooks")
					require.NoError(t, os.MkdirAll(hooksDir, 0o755))
					require.NoError(t, os.WriteFile(filepath.Join(hooksDir, "pre-push"),
						[]byte("#!/bin/sh\ngit remote remove \"$1\"\n"), 0o700))
				}
			},
		},
		{
			name: "the resource changes during the push",
			prepare: func(t *testing.T, project *projectFixture, f *requestFixture) {
				project.gitClient.beforePush = func() {
					current := f.stored(t)
					current.Labels = map[string]string{"team": "docs"}
					require.NoError(t, f.k8sClient.Update(context.Background(), current))
				}
			},
		},
		{
			name:         "the status is not stored at the first try",
			prepare:      func(*testing.T, *projectFixture, *requestFixture) {},
			failedWrites: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := newProjectFixture(t)
			failedWrites := tt.failedWrites
			f := newRequestFixture(t, newMergeRequest(), interceptor.Funcs{
				SubResourcePatch: func(
					ctx context.Context, cl client.Client, name string, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption,
				) error {
					if failedWrites > 0 {
						failedWrites--

						return errServer
					}

					return cl.SubResource(name).Patch(ctx, obj, patch, opts...)
				},
			}, newGerrit(testGerrit))
			f.useGitClient(project.gitClient)
			tt.prepare(t, project, f)

			assert.Equal(t, defaultRequeue, f.reconcile(t).RequeueAfter)

			status := f.stored(t).Status
			assert.Equal(t, StatusNew, status.Value)
			require.NotEmpty(t, status.ChangeID)
			assert.Contains(t, project.pushedCommit(t).Message, "Change-Id: "+status.ChangeID)
			assert.Equal(t, tt.wantLog, f.logger.LastError())

			f.service.On("GetRestClient", mock.Anything).Return(f.gerritClient, nil).Once()
			f.gerritClient.On("ChangeGet", status.ChangeID).Return(&gerritClient.Change{Status: StatusNew}, nil).Once()

			f.reconcile(t)
			assert.Equal(t, 1, project.gitClient.pushes)
			assert.Equal(t, status, f.stored(t).Status)
		})
	}
}

func outdatedCache(cached **gerritApi.GerritMergeRequest) interceptor.Funcs {
	return interceptor.Funcs{
		Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if mergeRequest, ok := obj.(*gerritApi.GerritMergeRequest); ok && *cached != nil {
				(*cached).DeepCopyInto(mergeRequest)
				return nil
			}

			return cl.Get(ctx, key, obj, opts...)
		},
	}
}

func TestReconcile_OutdatedCache(t *testing.T) {
	project := newProjectFixture(t)

	var cached, beforePush *gerritApi.GerritMergeRequest

	f := newRequestFixture(t, newMergeRequest(), outdatedCache(&cached), newGerrit(testGerrit))
	f.useGitClient(project.gitClient)

	project.gitClient.beforePush = func() { beforePush = f.stored(t) }

	f.reconcile(t)

	changeID := f.stored(t).Status.ChangeID
	require.NotEmpty(t, changeID)

	cached = beforePush

	assert.Equal(t, defaultRequeue, f.reconcile(t).RequeueAfter)
	assert.Equal(t, 1, project.gitClient.pushes)
	assert.Equal(t, changeID, f.stored(t).Status.ChangeID)
}

func TestReconcile_OutdatedCacheAfterError(t *testing.T) {
	mergeRequest := newMergeRequest()
	mergeRequest.Finalizers = []string{finalizerName}
	mergeRequest.Status = gerritApi.GerritMergeRequestStatus{ChangeID: testChangeID, Value: StatusMerged}

	var cached *gerritApi.GerritMergeRequest

	f := newRequestFixture(t, mergeRequest, outdatedCache(&cached), newGerrit(testGerrit))
	f.rec.getGerritClient = func(context.Context, *gerritApi.GerritMergeRequest) (GerritClient, error) {
		return f.gerritClient, nil
	}

	beforeError := f.stored(t)

	f.gerritClient.On("ChangeGet", testChangeID).Return(nil, errServer).Once()
	f.reconcile(t)
	require.Contains(t, f.stored(t).Status.Value, errServer.Error())

	cached = beforeError

	f.gerritClient.On("ChangeGet", testChangeID).Return(&gerritClient.Change{Status: StatusMerged}, nil).Once()
	f.reconcile(t)
	assert.Equal(t, StatusMerged, f.stored(t).Status.Value)
}

func TestReconcile_GerritInDeletion(t *testing.T) {
	tests := []struct {
		name       string
		arguments  []string
		changeID   string
		owners     []metaV1.OwnerReference
		finalizers []string
	}{
		{name: "no change"},
		{name: "no change after a failed try", finalizers: []string{finalizerName}},
		{name: "no change, the input is refused", arguments: []string{"--signoff"}},
		{name: "change", changeID: testChangeID, finalizers: []string{finalizerName}},
		{name: "change, owner", changeID: testChangeID, owners: []metaV1.OwnerReference{gerritOwner(testGerrit)}, finalizers: []string{finalizerName}},
		{name: "change, no finalizer", changeID: testChangeID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mergeRequest := newMergeRequest()
			mergeRequest.Spec.AdditionalArguments = tt.arguments
			mergeRequest.OwnerReferences = tt.owners
			mergeRequest.Finalizers = tt.finalizers
			mergeRequest.Status.ChangeID = tt.changeID

			f := newRequestFixture(t, mergeRequest, interceptor.Funcs{}, gerritInDeletion())

			assert.Equal(t, defaultRequeue, f.reconcile(t).RequeueAfter)

			stored := f.stored(t)
			assert.Contains(t, stored.Status.Value, `Gerrit resource "gerrit" is in deletion, nothing is written to Gerrit`)
			assert.Equal(t, tt.changeID, stored.Status.ChangeID)
			assert.Equal(t, tt.finalizers, stored.Finalizers)
			assert.NotNil(t, helper.GetGerritOwner(stored.OwnerReferences), "Kubernetes deletes the request with the Gerrit resource")
		})
	}
}

func TestReconcile_FinalizerOfExistingChange(t *testing.T) {
	tests := []struct {
		name          string
		objects       []client.Object
		funcs         interceptor.Funcs
		restClientErr error
		wantStatus    string
		wantNone      bool
	}{
		{name: "the change is read", objects: []client.Object{newGerrit(testGerrit)}, wantStatus: StatusMerged},
		{name: "the REST client has an error", objects: []client.Object{newGerrit(testGerrit)}, restClientErr: errServer, wantStatus: errServer.Error()},
		{name: "no Gerrit resource", wantStatus: "no root gerrits found"},
		{
			name: "the finalizer is not stored",
			funcs: interceptor.Funcs{Update: func(context.Context, client.WithWatch, client.Object, ...client.UpdateOption) error {
				return errServer
			}},
			wantStatus: "unable to add the finalizer: " + errServer.Error(),
			wantNone:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mergeRequest := newMergeRequest()
			mergeRequest.Status.ChangeID = testChangeID

			f := newRequestFixture(t, mergeRequest, tt.funcs, tt.objects...)

			if len(tt.objects) > 0 {
				f.service.On("GetRestClient", gerritNamed(testGerrit)).Return(f.gerritClient, tt.restClientErr).Once()
			}

			if tt.wantStatus == StatusMerged {
				f.gerritClient.On("ChangeGet", testChangeID).Return(&gerritClient.Change{Status: StatusMerged}, nil).Once()
			}

			f.reconcile(t)

			stored := f.stored(t)
			assert.Contains(t, stored.Status.Value, tt.wantStatus)
			assert.Equal(t, !tt.wantNone, helper.ContainsString(stored.Finalizers, finalizerName))
		})
	}
}

func TestReconcile_PushAndRemoveCloneFail(t *testing.T) {
	project := newProjectFixture(t)
	project.gitClient.pushErr = errors.New("push is refused by the server")
	project.gitClient.removeErr = errors.New("directory is not empty")

	f := newRequestFixture(t, newMergeRequest(), interceptor.Funcs{}, newGerrit(testGerrit))
	f.useGitClient(project.gitClient)

	assert.Equal(t, defaultRequeue, f.reconcile(t).RequeueAfter)
	assert.Contains(t, f.stored(t).Status.Value, project.gitClient.pushErr.Error())

	project.gitClient.pushErr = nil

	f.reconcile(t)
	assert.Equal(t, StatusNew, f.stored(t).Status.Value)
}

func TestReconcile_FailedRequestOwnerAndFinalizer(t *testing.T) {
	withOwner, withFinalizer := []string{testGerrit}, []string{finalizerName}

	tests := []struct {
		name           string
		spec           gerritApi.GerritMergeRequestSpec
		wantStatus     string
		wantOwners     []string
		wantFinalizers []string
	}{
		{
			name:       "additional argument is refused",
			spec:       gerritApi.GerritMergeRequestSpec{ProjectName: testProject, SourceBranch: sourceBranch, AdditionalArguments: []string{"--signoff"}},
			wantStatus: "additionalArguments is refused",
			wantOwners: withOwner,
		},
		{
			name:       "target branch is refused",
			spec:       gerritApi.GerritMergeRequestSpec{ProjectName: testProject, SourceBranch: sourceBranch, TargetBranch: "--detach"},
			wantStatus: "targetBranch is refused",
			wantOwners: withOwner,
		},
		{
			name:       "no source branch and no config map",
			spec:       gerritApi.GerritMergeRequestSpec{ProjectName: testProject},
			wantStatus: "request is refused",
			wantOwners: withOwner,
		},
		{
			name:       "no Gerrit resource has the owner name",
			spec:       gerritApi.GerritMergeRequestSpec{ProjectName: testProject, SourceBranch: sourceBranch, OwnerName: "absent"},
			wantStatus: `"absent" not found`,
		},
		{
			name:       "project name is refused",
			spec:       gerritApi.GerritMergeRequestSpec{ProjectName: "../demo", SourceBranch: sourceBranch},
			wantStatus: "projectName is refused",
			wantOwners: withOwner,
		},
		{
			name:           "config map entry is refused",
			spec:           gerritApi.GerritMergeRequestSpec{ProjectName: testProject, ChangesConfigMap: changesConfigMap},
			wantStatus:     "config map entry is refused",
			wantOwners:     withOwner,
			wantFinalizers: withFinalizer,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := newProjectFixture(t)
			changes := &coreV1.ConfigMap{
				ObjectMeta: metaV1.ObjectMeta{Name: changesConfigMap, Namespace: testNamespace},
				Data:       map[string]string{"add docs": "not JSON"},
			}

			f := newRequestFixture(t, &gerritApi.GerritMergeRequest{Spec: tt.spec}, interceptor.Funcs{}, newGerrit(testGerrit), changes)
			f.useGitClient(project.gitClient)
			f.reconcile(t)

			stored := f.stored(t)
			assert.Contains(t, stored.Status.Value, tt.wantStatus)
			assert.Equal(t, tt.wantFinalizers, stored.Finalizers)

			var owners []string
			for _, owner := range stored.OwnerReferences {
				owners = append(owners, owner.Name)
			}

			assert.Equal(t, tt.wantOwners, owners)

			stored.Spec = newMergeRequest().Spec
			stored.Spec.AuthorName, stored.Spec.AuthorEmail = "John Doe", "john@example.com"
			require.NoError(t, f.k8sClient.Update(context.Background(), stored))

			project.gitClient.beforeClone = func() { assert.Equal(t, withFinalizer, f.stored(t).Finalizers) }

			f.reconcile(t)
			assert.Equal(t, StatusNew, f.stored(t).Status.Value)
			assert.Equal(t, 1, project.gitClient.pushes)
		})
	}
}

func TestReconcile_FinalizerBeforeClone(t *testing.T) {
	project := newProjectFixture(t)

	var failUpdate bool

	f := newRequestFixture(t, newMergeRequest(), interceptor.Funcs{
		Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if failUpdate && helper.ContainsString(obj.GetFinalizers(), finalizerName) {
				return errServer
			}

			return cl.Update(ctx, obj, opts...)
		},
	}, newGerrit(testGerrit))

	clones := 0
	project.gitClient.beforeClone = func() {
		clones++

		assert.Contains(t, f.stored(t).Finalizers, finalizerName)
	}
	f.useGitClient(project.gitClient)

	failUpdate = true

	assert.Equal(t, defaultRequeue, f.reconcile(t).RequeueAfter)
	assert.Contains(t, f.stored(t).Status.Value, errServer.Error())
	assert.Zero(t, clones)

	failUpdate = false

	f.reconcile(t)
	assert.Equal(t, 1, clones)
	assert.Equal(t, StatusNew, f.stored(t).Status.Value)
}

func TestReconcile_Delete(t *testing.T) {
	errNotFound := gerritClient.DoesNotExistError("status: 404")

	tests := []struct {
		name          string
		changeID      string
		owners        []metaV1.OwnerReference
		noGerrit      bool
		gerritDeleted bool
		foreign       bool
		restClientErr error
		change        *gerritClient.Change
		changeErr     error
		abandon       bool
		abandonErr    error
		wantErr       string
	}{
		{name: "no change ID"},
		{name: "no change ID, no Gerrit resource", noGerrit: true},
		{name: "no Gerrit resource", changeID: testChangeID, noGerrit: true},
		{name: "no change ID, Gerrit resource is in deletion", gerritDeleted: true},
		{name: "Gerrit resource is in deletion", changeID: testChangeID, gerritDeleted: true},
		{name: "owner is in deletion", changeID: testChangeID, owners: []metaV1.OwnerReference{gerritOwner(testGerrit)}, gerritDeleted: true},
		{name: "the change is gone", changeID: testChangeID, changeErr: errNotFound},
		{name: "the change is new", changeID: testChangeID, change: &gerritClient.Change{Status: StatusNew}, abandon: true},
		{name: "the change goes before the abandon", changeID: testChangeID, change: &gerritClient.Change{Status: StatusNew}, abandon: true, abandonErr: errNotFound},
		{name: "the change is merged", changeID: testChangeID, change: &gerritClient.Change{Status: StatusMerged}},
		{name: "the change is abandoned", changeID: testChangeID, change: &gerritClient.Change{Status: StatusAbandoned}},
		{name: "another controller has a finalizer", changeID: testChangeID, foreign: true, change: &gerritClient.Change{Status: StatusNew}, abandon: true},
		{name: "the REST client has an error", changeID: testChangeID, restClientErr: errServer, wantErr: errServer.Error()},
		{name: "the change is not read", changeID: testChangeID, changeErr: errServer, wantErr: errServer.Error()},
		{name: "the change is not abandoned", changeID: testChangeID, change: &gerritClient.Change{Status: StatusNew}, abandon: true, abandonErr: errServer, wantErr: errServer.Error()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mergeRequest := newMergeRequest()
			mergeRequest.Finalizers = []string{finalizerName}
			mergeRequest.Status.ChangeID = tt.changeID
			mergeRequest.OwnerReferences = tt.owners

			if tt.foreign {
				mergeRequest.Finalizers = append(mergeRequest.Finalizers, "example.com/other")
			}

			var objects []client.Object
			if tt.gerritDeleted {
				objects = append(objects, gerritInDeletion())
			} else if !tt.noGerrit {
				objects = append(objects, newGerrit(testGerrit))
			}

			f := newRequestFixture(t, mergeRequest, interceptor.Funcs{}, objects...)
			require.NoError(t, f.k8sClient.Delete(context.Background(), f.stored(t)))

			if tt.changeID != "" && !tt.noGerrit && !tt.gerritDeleted {
				f.service.On("GetRestClient", gerritNamed(testGerrit)).Return(f.gerritClient, tt.restClientErr).Once()
			}

			if tt.change != nil || tt.changeErr != nil {
				f.gerritClient.On("ChangeGet", testChangeID).Return(tt.change, tt.changeErr).Once()
			}

			if tt.abandon {
				f.gerritClient.On("ChangeAbandon", testChangeID).Return(tt.abandonErr).Once()
			}

			result := f.reconcile(t)

			if tt.wantErr != "" {
				stored := f.stored(t)
				assert.Equal(t, defaultRequeue, result.RequeueAfter)
				assert.Contains(t, stored.Status.Value, tt.wantErr)
				assert.Equal(t, testChangeID, stored.Status.ChangeID)
				assert.Contains(t, stored.Finalizers, finalizerName)

				return
			}

			assert.Zero(t, result)
			require.NoError(t, f.logger.LastError())

			if tt.foreign {
				assert.Zero(t, f.reconcile(t), "the change is abandoned one time")
				assert.Equal(t, []string{"example.com/other"}, f.stored(t).Finalizers)

				return
			}

			err := f.k8sClient.Get(context.Background(), f.key, &gerritApi.GerritMergeRequest{})
			assert.True(t, k8sErrors.IsNotFound(err), "the object is not deleted: %v", err)
		})
	}
}
