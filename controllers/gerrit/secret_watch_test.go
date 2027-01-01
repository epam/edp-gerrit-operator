package gerrit

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	coreV1Api "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/meta/testrestmapper"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	toolsCache "k8s.io/client-go/tools/cache"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/cache/informertest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllertest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	gmock "github.com/epam/edp-gerrit-operator/v2/mock/gerrit"
)

const watchTimeout = 10 * time.Second

var (
	gerritGVK = gerritApi.GroupVersion.WithKind("Gerrit")
	secretGVK = coreV1Api.SchemeGroupVersion.WithKind("Secret")
)

type watchedInformer struct {
	*controllertest.FakeInformer
	object     client.Object
	registered chan struct{}
}

func (i *watchedInformer) AddEventHandlerWithOptions(
	handler toolsCache.ResourceEventHandler,
	options toolsCache.HandlerOptions,
) (toolsCache.ResourceEventHandlerRegistration, error) {
	defer close(i.registered)

	return i.FakeInformer.AddEventHandlerWithOptions(handler, options)
}

type watchedCache struct {
	informertest.FakeInformers
	secrets *watchedInformer
}

func (c *watchedCache) GetInformer(
	ctx context.Context,
	object client.Object,
	_ ...cache.InformerGetOption,
) (cache.Informer, error) {
	gvk, err := apiutil.GVKForObject(object, c.Scheme)
	if err != nil {
		return nil, err
	}

	if gvk != secretGVK {
		return c.GetInformerForKind(ctx, gvk)
	}

	c.secrets.object = object

	return c.secrets, nil
}

func startController(t *testing.T) (secrets *watchedInformer, reconciled <-chan types.NamespacedName) {
	t.Helper()

	scheme := runtime.NewScheme()
	require.NoError(t, coreV1Api.AddToScheme(scheme))
	require.NoError(t, gerritApi.AddToScheme(scheme))

	secrets = &watchedInformer{
		FakeInformer: controllertest.NewFakeInformer(controllertest.Synced),
		registered:   make(chan struct{}),
	}

	skipNameValidation := true

	mgr, err := ctrl.NewManager(&rest.Config{Host: "http://127.0.0.1:1"}, ctrl.Options{
		Scheme:     scheme,
		Metrics:    metricsserver.Options{BindAddress: "0"},
		Controller: config.Controller{SkipNameValidation: &skipNameValidation},
		NewCache: func(*rest.Config, cache.Options) (cache.Cache, error) {
			return &watchedCache{FakeInformers: informertest.FakeInformers{Scheme: scheme}, secrets: secrets}, nil
		},
		MapperProvider: func(*rest.Config, *http.Client) (meta.RESTMapper, error) {
			return testrestmapper.TestOnlyStaticRESTMapper(scheme), nil
		},
	})
	require.NoError(t, err)

	requests := make(chan types.NamespacedName, 10)
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(
			ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption,
		) error {
			requests <- key

			return c.Get(ctx, key, obj, opts...)
		},
	}).Build()

	require.NoError(t, (&ReconcileGerrit{client: k8sClient}).SetupWithManager(mgr))

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)

	go func() { stopped <- mgr.Start(ctx) }()

	t.Cleanup(func() {
		cancel()
		assert.NoError(t, <-stopped)
	})

	select {
	case <-secrets.registered:
	case <-time.After(watchTimeout):
		require.Fail(t, "the controller does not watch Secrets")
	}

	return secrets, requests
}

func secretOf(ownerGVK schema.GroupVersionKind, ownerName string) *metaV1.PartialObjectMetadata {
	owner := &metaV1.ObjectMeta{Name: ownerName, UID: types.UID(ownerName)}

	secret := &metaV1.PartialObjectMetadata{ObjectMeta: metaV1.ObjectMeta{
		Name:            ownerName + "-secret",
		Namespace:       namespace,
		ResourceVersion: "1",
		OwnerReferences: []metaV1.OwnerReference{*metaV1.NewControllerRef(owner, ownerGVK)},
	}}
	secret.SetGroupVersionKind(secretGVK)

	return secret
}

func requireReconciled(t *testing.T, reconciled <-chan types.NamespacedName, want types.NamespacedName) {
	t.Helper()

	select {
	case got := <-reconciled:
		require.Equal(t, want, got)
	case <-time.After(watchTimeout):
		require.Fail(t, "no reconcile started", "expected %s", want)
	}
}

func TestReconcileGerrit_DeletedOwnSecretStartsReconcile(t *testing.T) {
	secrets, reconciled := startController(t)

	secrets.Delete(secretOf(gerritGVK, name))

	requireReconciled(t, reconciled, nsn)
}

func TestReconcileGerrit_OtherSecretEventsStartNoReconcile(t *testing.T) {
	own := secretOf(gerritGVK, name)

	// controller-runtime gives an update with an unchanged ResourceVersion a low queue priority.
	changed := own.DeepCopy()
	changed.ResourceVersion = "2"

	tests := map[string]func(secrets *watchedInformer){
		"create of an own Secret": func(secrets *watchedInformer) {
			secrets.Add(own)
		},
		"update of an own Secret": func(secrets *watchedInformer) {
			secrets.Update(own, changed)
		},
		"delete of a Secret with another owner": func(secrets *watchedInformer) {
			secrets.Delete(secretOf(coreV1Api.SchemeGroupVersion.WithKind("ConfigMap"), name))
		},
	}

	for testName, sendEvent := range tests {
		t.Run(testName, func(t *testing.T) {
			secrets, reconciled := startController(t)

			sendEvent(secrets)

			// The queue is ordered: an unwanted reconcile is received before this one.
			secrets.Delete(secretOf(gerritGVK, "last"))

			requireReconciled(t, reconciled, types.NamespacedName{Namespace: namespace, Name: "last"})
		})
	}
}

func TestReconcileGerrit_SecretWatchHasNoSecretData(t *testing.T) {
	secrets, _ := startController(t)

	assert.IsType(t, &metaV1.PartialObjectMetadata{}, secrets.object)
}

func TestReconcileGerrit_Reconcile_InDeletionMakesNoSecret(t *testing.T) {
	now := metaV1.Now()
	instance := createGerritByStatus(StatusReady)
	instance.DeletionTimestamp = &now
	instance.Finalizers = []string{metaV1.FinalizerDeleteDependents}

	service := gmock.NewInterface(t)

	rg := ReconcileGerrit{client: createClient(instance), service: service}

	result, err := rg.Reconcile(context.Background(), reconcile.Request{NamespacedName: nsn})

	require.NoError(t, err)
	assert.Equal(t, reconcile.Result{}, result)
}
