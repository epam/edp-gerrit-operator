package gerritproject

import (
	"context"
	coreerrors "errors"
	"fmt"
	"strings"
	"time"

	"github.com/pkg/errors"
	metaV1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	gerritApi "github.com/epam/edp-gerrit-operator/v2/api/v1"
	"github.com/epam/edp-gerrit-operator/v2/controllers/helper"
	gerritClient "github.com/epam/edp-gerrit-operator/v2/pkg/client/gerrit"
)

const (
	syncRetries = 3

	createdByLabel     = "app.edp.epam.com/created-by"
	createdByLabelSync = "gerrit-project-sync"
)

func (r *Reconcile) syncBackendProjects(ctx context.Context, interval time.Duration) {
	ticker := time.Tick(interval)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker:
		}

		for i := 0; i < syncRetries && ctx.Err() == nil; i++ {
			if err := r.syncBackendProjectsTick(ctx); err != nil {
				r.log.Error(err, "unable to sync gerrit projects")
				continue
			}

			break
		}
	}
}

func (r *Reconcile) syncBackendProjectsTick(ctx context.Context) error {
	var (
		gerritList        gerritApi.GerritList
		gerritProjectList gerritApi.GerritProjectList
	)

	if err := r.client.List(ctx, &gerritList); err != nil {
		return errors.Wrap(err, "unable to list gerrits")
	}

	if err := r.client.List(ctx, &gerritProjectList); err != nil {
		return errors.Wrap(err, "unable to list gerrit projects")
	}

	errs := make([]error, 0, len(gerritList.Items))

	for i := range gerritList.Items {
		err := r.syncGerritInstance(ctx, &gerritList.Items[i], gerritProjectList.Items)
		errs = append(errs, errors.Wrapf(err, "unable to sync gerrit instance: %s", gerritList.Items[i].Name))
	}

	return coreerrors.Join(errs...)
}

func (r *Reconcile) syncGerritInstance(ctx context.Context, gr *gerritApi.Gerrit,
	allK8sGerritProjects []gerritApi.GerritProject,
) error {
	cl, err := r.service.GetRestClient(gr)
	if err != nil {
		return errors.Wrap(err, "unable to init gerrit client")
	}

	backendProjects, err := cl.ListProjects("CODE")
	if err != nil {
		return errors.Wrap(err, "unable to list projects from gerrit")
	}

	// Two project names can give one object name: a gone project must not block the object of a new project.
	removeErr := r.removeGoneProjects(ctx, cl, gr, backendProjects, allK8sGerritProjects)
	syncErr := r.syncExistingProjects(ctx, cl, gr, backendProjects, allK8sGerritProjects)

	return coreerrors.Join(removeErr, syncErr)
}

func (r *Reconcile) removeGoneProjects(ctx context.Context, cl gerritClient.ClientInterface, gr *gerritApi.Gerrit,
	backendProjects []gerritClient.Project, allK8sGerritProjects []gerritApi.GerritProject,
) error {
	listed := make(map[string]bool, len(backendProjects))
	for i := range backendProjects {
		listed[backendProjects[i].Name] = true
	}

	var errs []error

	for i := range allK8sGerritProjects {
		// The Gerrit client takes no context.
		if ctx.Err() != nil {
			break
		}

		k8sProject := &allK8sGerritProjects[i]

		if !isCreatedBySync(k8sProject) || !isOwnedByGerrit(gr, k8sProject) ||
			!k8sProject.DeletionTimestamp.IsZero() || listed[k8sProject.Spec.Name] {
			continue
		}

		if err := r.removeIfGone(ctx, cl, k8sProject); err != nil {
			errs = append(errs, errors.Wrapf(err, "unable to remove gerrit project %s", k8sProject.Name))
		}
	}

	return coreerrors.Join(errs...)
}

func (r *Reconcile) removeIfGone(ctx context.Context, cl gerritClient.ClientInterface,
	k8sProject *gerritApi.GerritProject,
) error {
	// The list has only the projects of one type.
	_, err := cl.GetProject(k8sProject.Spec.Name)
	if !gerritClient.IsErrDoesNotExist(err) {
		return err
	}

	// Remove the finalizer first: with it, the controller deletes a project that was created again after the check.
	if controllerutil.RemoveFinalizer(k8sProject, finalizerName) {
		if err := r.client.Update(ctx, k8sProject); err != nil {
			return errors.Wrap(client.IgnoreNotFound(err), "unable to remove finalizer")
		}
	}

	err = r.client.Delete(ctx, k8sProject, client.Preconditions{
		UID:             &k8sProject.UID,
		ResourceVersion: &k8sProject.ResourceVersion,
	})
	if err != nil {
		return errors.Wrap(client.IgnoreNotFound(err), "unable to delete object")
	}

	r.log.Info("GerritProject removed, its project does not exist in Gerrit",
		"namespace", k8sProject.Namespace, "name", k8sProject.Name, "project", k8sProject.Spec.Name)

	return nil
}

func (r *Reconcile) syncExistingProjects(ctx context.Context, cl gerritClient.ClientInterface, gr *gerritApi.Gerrit,
	backendProjects []gerritClient.Project, allK8sGerritProjects []gerritApi.GerritProject,
) error {
	k8sProjects := filterGerritProjectsByGerrit(gr, allK8sGerritProjects)

	for _, backendProject := range backendProjects {
		k8sProject, ok := k8sProjects[backendProject.Name]
		if !ok {
			var err error

			k8sProject, err = r.createGerritProject(ctx, gr, &backendProject)
			if err != nil {
				return errors.Wrap(err, "unable to create gerrit project")
			}
		}

		if err := r.syncProjectBranches(ctx, cl, k8sProject); err != nil {
			return errors.Wrap(err, "unable to sync gerrit project branches")
		}
	}

	return nil
}

func (r *Reconcile) syncProjectBranches(ctx context.Context, cl gerritClient.ClientInterface,
	k8sProject *gerritApi.GerritProject,
) error {
	branches, err := cl.ListProjectBranches(k8sProject.Spec.Name)
	if err != nil {
		return errors.Wrap(err, "unable to list project branches")
	}

	// reload gerrit project to prevent conflict with gerrit project operator
	var prj gerritApi.GerritProject
	if err := r.client.Get(ctx, types.NamespacedName{
		Name:      k8sProject.Name,
		Namespace: k8sProject.Namespace,
	}, &prj); err != nil {
		return errors.Wrap(err, "unable to get gerrit project")
	}

	prj.Status.Branches = make([]string, 0, len(branches))
	for _, br := range branches {
		prj.Status.Branches = append(prj.Status.Branches, br.Ref)
	}

	if err := r.client.Status().Update(ctx, &prj); err != nil {
		return errors.Wrap(err, "unable to update gerrit project")
	}

	return nil
}

func (r *Reconcile) createGerritProject(ctx context.Context, gr *gerritApi.Gerrit,
	backendProject *gerritClient.Project,
) (*gerritApi.GerritProject, error) {
	prj := gerritApi.GerritProject{
		ObjectMeta: metaV1.ObjectMeta{
			Name:      strings.ToLower(fmt.Sprintf("%s-%s", gr.Name, backendProject.SlugifyName())),
			Namespace: gr.Namespace,
			Labels:    map[string]string{createdByLabel: createdByLabelSync},
		},
		Spec: gerritApi.GerritProjectSpec{
			Name:              backendProject.Name,
			Parent:            backendProject.Parent,
			Description:       backendProject.Description,
			SubmitType:        backendProject.SubmitType,
			Owners:            backendProject.Owners,
			RejectEmptyCommit: backendProject.RejectEmptyCommit,
			PermissionsOnly:   backendProject.PermissionsOnly,
			CreateEmptyCommit: backendProject.CreateEmptyCommit,
			Branches:          backendProject.Branches,
			OwnerName:         gr.Name,
		},
	}

	if err := r.client.Create(ctx, &prj); err != nil {
		return nil, errors.Wrap(err, "unable to create gerrit project")
	}

	return &prj, nil
}

func filterGerritProjectsByGerrit(g *gerritApi.Gerrit, projects []gerritApi.GerritProject) map[string]*gerritApi.GerritProject {
	result := make(map[string]*gerritApi.GerritProject)

	for i := range projects {
		if isOwnedByGerrit(g, &projects[i]) {
			result[projects[i].Spec.Name] = &projects[i]
		}
	}

	return result
}

func isOwnedByGerrit(g *gerritApi.Gerrit, project *gerritApi.GerritProject) bool {
	owner := helper.GetGerritOwner(project.OwnerReferences)

	return owner != nil && owner.UID == g.UID
}

func isCreatedBySync(project *gerritApi.GerritProject) bool {
	return project.Labels[createdByLabel] == createdByLabelSync
}
