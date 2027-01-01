# API Reference

Packages:

- [v2.edp.epam.com/v1](#v2edpepamcomv1)

# v2.edp.epam.com/v1

Resource Types:

- [GerritGroupMember](#gerritgroupmember)

- [GerritGroup](#gerritgroup)

- [GerritMergeRequest](#gerritmergerequest)

- [GerritProjectAccess](#gerritprojectaccess)

- [GerritProject](#gerritproject)

- [Gerrit](#gerrit)




## GerritGroupMember
<sup><sup>[↩ Parent](#v2edpepamcomv1 )</sup></sup>






GerritGroupMember is the Schema for the gerrit group member API.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
      <td><b>apiVersion</b></td>
      <td>string</td>
      <td>v2.edp.epam.com/v1</td>
      <td>true</td>
      </tr>
      <tr>
      <td><b>kind</b></td>
      <td>string</td>
      <td>GerritGroupMember</td>
      <td>true</td>
      </tr>
      <tr>
      <td><b><a href="https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.20/#objectmeta-v1-meta">metadata</a></b></td>
      <td>object</td>
      <td>Refer to the Kubernetes API documentation for the fields of the `metadata` field.</td>
      <td>true</td>
      </tr><tr>
        <td><b><a href="#gerritgroupmemberspec">spec</a></b></td>
        <td>object</td>
        <td>
          GerritGroupMemberSpec defines the desired state of GerritGroupMember.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b><a href="#gerritgroupmemberstatus">status</a></b></td>
        <td>object</td>
        <td>
          GerritGroupMemberStatus defines the observed state of GerritGroupMember.<br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### GerritGroupMember.spec
<sup><sup>[↩ Parent](#gerritgroupmember)</sup></sup>



GerritGroupMemberSpec defines the desired state of GerritGroupMember.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>accountId</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>true</td>
      </tr><tr>
        <td><b>groupId</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>true</td>
      </tr><tr>
        <td><b>ownerName</b></td>
        <td>string</td>
        <td>
          OwnerName indicates which gerrit CR should be taken to initialize correct client.<br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### GerritGroupMember.status
<sup><sup>[↩ Parent](#gerritgroupmember)</sup></sup>



GerritGroupMemberStatus defines the observed state of GerritGroupMember.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>accountNumber</b></td>
        <td>integer</td>
        <td>
          AccountNumber is the number of the account that the operator added to the group.
A delete of the resource removes the account with this number from the group.<br/>
          <br/>
            <i>Format</i>: int64<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>failureCount</b></td>
        <td>integer</td>
        <td>
          Preserves Number of Failures during reconciliation phase. Used for exponential back-off calculation<br/>
          <br/>
            <i>Format</i>: int64<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>value</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>

## GerritGroup
<sup><sup>[↩ Parent](#v2edpepamcomv1 )</sup></sup>






GerritGroup is the Schema for the gerrit group API.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
      <td><b>apiVersion</b></td>
      <td>string</td>
      <td>v2.edp.epam.com/v1</td>
      <td>true</td>
      </tr>
      <tr>
      <td><b>kind</b></td>
      <td>string</td>
      <td>GerritGroup</td>
      <td>true</td>
      </tr>
      <tr>
      <td><b><a href="https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.20/#objectmeta-v1-meta">metadata</a></b></td>
      <td>object</td>
      <td>Refer to the Kubernetes API documentation for the fields of the `metadata` field.</td>
      <td>true</td>
      </tr><tr>
        <td><b><a href="#gerritgroupspec">spec</a></b></td>
        <td>object</td>
        <td>
          GerritGroupSpec defines the desired state of GerritGroup.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b><a href="#gerritgroupstatus">status</a></b></td>
        <td>object</td>
        <td>
          GerritGroupStatus defines the observed state of GerritGroup.<br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### GerritGroup.spec
<sup><sup>[↩ Parent](#gerritgroup)</sup></sup>



GerritGroupSpec defines the desired state of GerritGroup.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>name</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>true</td>
      </tr><tr>
        <td><b>description</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>gerritOwner</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>visibleToAll</b></td>
        <td>boolean</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### GerritGroup.status
<sup><sup>[↩ Parent](#gerritgroup)</sup></sup>



GerritGroupStatus defines the observed state of GerritGroup.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>groupId</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>id</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>value</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>

## GerritMergeRequest
<sup><sup>[↩ Parent](#v2edpepamcomv1 )</sup></sup>






GerritMergeRequest is the Schema for the gerrit merge request API.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
      <td><b>apiVersion</b></td>
      <td>string</td>
      <td>v2.edp.epam.com/v1</td>
      <td>true</td>
      </tr>
      <tr>
      <td><b>kind</b></td>
      <td>string</td>
      <td>GerritMergeRequest</td>
      <td>true</td>
      </tr>
      <tr>
      <td><b><a href="https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.20/#objectmeta-v1-meta">metadata</a></b></td>
      <td>object</td>
      <td>Refer to the Kubernetes API documentation for the fields of the `metadata` field.</td>
      <td>true</td>
      </tr><tr>
        <td><b><a href="#gerritmergerequestspec">spec</a></b></td>
        <td>object</td>
        <td>
          GerritMergeRequestSpec defines the desired state of GerritMergeRequest.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b><a href="#gerritmergerequeststatus">status</a></b></td>
        <td>object</td>
        <td>
          GerritMergeRequestStatus defines the observed state of GerritMergeRequest.<br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### GerritMergeRequest.spec
<sup><sup>[↩ Parent](#gerritmergerequest)</sup></sup>



GerritMergeRequestSpec defines the desired state of GerritMergeRequest.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>authorEmail</b></td>
        <td>string</td>
        <td>
          AuthorEmail is the email of the user who creates the merge request.<br/>
        </td>
        <td>true</td>
      </tr><tr>
        <td><b>authorName</b></td>
        <td>string</td>
        <td>
          AuthorName is the name of the user who creates the merge request.<br/>
        </td>
        <td>true</td>
      </tr><tr>
        <td><b>projectName</b></td>
        <td>string</td>
        <td>
          ProjectName is gerrit project name.
The name is a relative path, and a project in a folder has slashes in its name: team/my-project.
Refused with an error in the status: an empty name, an absolute path, a path with parent segments that leaves
the root of the projects, a name with one of the characters % ? #.<br/>
        </td>
        <td>true</td>
      </tr><tr>
        <td><b>additionalArguments</b></td>
        <td>[]string</td>
        <td>
          AdditionalArguments contains additional command line options of the git merge command.
They are used only with sourceBranch. Permitted options:
-q, --quiet, -v, --verbose, --no-ff, --allow-unrelated-histories;
-s or --strategy with one of the values ort, recursive, resolve, ours, subtree;
-X or --strategy-option with one of the values ours, theirs, subtree, patience, histogram,
diff-algorithm=(histogram|minimal|myers|patience), ignore-space-change, ignore-all-space, ignore-space-at-eol,
ignore-cr-at-eol, renormalize, no-renormalize, no-renames, find-renames, find-renames=N, rename-threshold=N.
The strategy resolve has no strategy options.
A value is the next argument, or a part of the same argument: -s ours, -sours, --strategy=ours.
Each other argument is refused with an error in the status, and no merge is made. This includes abbreviated
options, combined short options, arguments that are not options, options that read a file, start an editor or
sign, and options that can end without a merge commit: --ff, --ff-only, --squash, --no-commit.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>changesConfigMap</b></td>
        <td>string</td>
        <td>
          ChangesConfigMap is the name of the ConfigMap, which contains files contents that should be merged.
ConfigMap should contain eny data keys with content in the json
format: {"path": "/controllers/user.go", "contents": "some code here"} - to add file
or format: {"path": "/controllers/user.go"} - to remove file.
An entry that is not JSON, or has a key other than path and contents, is refused with an error in the status, and
no change of the ConfigMap is committed.
A targetBranch that is not the default branch of the project is refused with an error in the status, if
sourceBranch is empty. With sourceBranch, the ConfigMap is not used.
If files already exist in the project, they will be overwritten.
The path is relative to the project directory, with or without a leading slash. Absent directories are created.
A path that is not the path of a project file is refused with an error in the status, and no change of the
ConfigMap is committed. Refused: a path that leaves the project directory or goes through a symbolic link,
a path in a .git directory, a path in a submodule, a directory, a name that Git does not accept.
A ConfigMap that changes nothing in the project gives an error in the status.
After a correction of the ConfigMap, the operator tries again within one hour.
If empty, sourceBranch should be set.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>commitMessage</b></td>
        <td>string</td>
        <td>
          CommitMessage is the commit message for the merge request.
If empty, the operator will generate the commit message.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>ownerName</b></td>
        <td>string</td>
        <td>
          OwnerName is the name of Gerrit CR, which should be used to initialize the client.
If empty, the operator will get first Gerrit CR from the namespace.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>sourceBranch</b></td>
        <td>string</td>
        <td>
          SourceBranch is the name of the branch from which the changes should be merged.
If empty, changesConfigMap should be set. A request with neither of them is refused with an error in the status.
A source branch that is already in the target branch gives an error in the status, and no change is created.
After new commits in the source branch, the operator tries again within one hour.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>targetBranch</b></td>
        <td>string</td>
        <td>
          TargetBranch is the name of the branch to which the changes should be merged.
If changesConfigMap is set and sourceBranch is empty, the targetBranch can be only the default branch (HEAD) of
the project. Another branch is refused with an error in the status.
Refused with an error in the status: a name that is not a valid branch name, a name with the character %.<br/>
          <br/>
            <i>Default</i>: master<br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### GerritMergeRequest.status
<sup><sup>[↩ Parent](#gerritmergerequest)</sup></sup>



GerritMergeRequestStatus defines the observed state of GerritMergeRequest.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>changeId</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>changeUrl</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>value</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>

## GerritProjectAccess
<sup><sup>[↩ Parent](#v2edpepamcomv1 )</sup></sup>






GerritProjectAccess is the Schema for the gerrit project access API.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
      <td><b>apiVersion</b></td>
      <td>string</td>
      <td>v2.edp.epam.com/v1</td>
      <td>true</td>
      </tr>
      <tr>
      <td><b>kind</b></td>
      <td>string</td>
      <td>GerritProjectAccess</td>
      <td>true</td>
      </tr>
      <tr>
      <td><b><a href="https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.20/#objectmeta-v1-meta">metadata</a></b></td>
      <td>object</td>
      <td>Refer to the Kubernetes API documentation for the fields of the `metadata` field.</td>
      <td>true</td>
      </tr><tr>
        <td><b><a href="#gerritprojectaccessspec">spec</a></b></td>
        <td>object</td>
        <td>
          GerritProjectAccessSpec defines the desired state of GerritProjectAccess.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b><a href="#gerritprojectaccessstatus">status</a></b></td>
        <td>object</td>
        <td>
          GerritProjectAccessStatus defines the observed state of GerritProjectAccess.<br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### GerritProjectAccess.spec
<sup><sup>[↩ Parent](#gerritprojectaccess)</sup></sup>



GerritProjectAccessSpec defines the desired state of GerritProjectAccess.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>projectName</b></td>
        <td>string</td>
        <td>
          ProjectName is gerrit project name.<br/>
        </td>
        <td>true</td>
      </tr><tr>
        <td><b>ownerName</b></td>
        <td>string</td>
        <td>
          OwnerName indicates which gerrit CR should be taken to initialize correct client.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>parent</b></td>
        <td>string</td>
        <td>
          Parent is parent project.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b><a href="#gerritprojectaccessspecreferencesindex">references</a></b></td>
        <td>[]object</td>
        <td>
          References contains gerrit references.<br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### GerritProjectAccess.spec.references[index]
<sup><sup>[↩ Parent](#gerritprojectaccessspec)</sup></sup>





<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>action</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>force</b></td>
        <td>boolean</td>
        <td>
          Force indicates whether the force flag is set.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>groupName</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>max</b></td>
        <td>integer</td>
        <td>
          Max is the max value of the permission range.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>min</b></td>
        <td>integer</td>
        <td>
          Min is the min value of the permission range.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>permissionLabel</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>permissionName</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>refPattern</b></td>
        <td>string</td>
        <td>
          Patter is reference pattern, example: refs/heads/*.<br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### GerritProjectAccess.status
<sup><sup>[↩ Parent](#gerritprojectaccess)</sup></sup>



GerritProjectAccessStatus defines the observed state of GerritProjectAccess.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>created</b></td>
        <td>boolean</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>value</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>

## GerritProject
<sup><sup>[↩ Parent](#v2edpepamcomv1 )</sup></sup>






GerritProject is the Schema for the gerrit project API.
The project sync creates a GerritProject for each Gerrit project of the type CODE that has none. It sets
the label app.edp.epam.com/created-by=gerrit-project-sync. When the project of a GerritProject with this
label does not exist in Gerrit, the operator does not create the project, and the next project sync
removes the GerritProject. Remove the label to keep the GerritProject and to let the operator create the
project.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
      <td><b>apiVersion</b></td>
      <td>string</td>
      <td>v2.edp.epam.com/v1</td>
      <td>true</td>
      </tr>
      <tr>
      <td><b>kind</b></td>
      <td>string</td>
      <td>GerritProject</td>
      <td>true</td>
      </tr>
      <tr>
      <td><b><a href="https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.20/#objectmeta-v1-meta">metadata</a></b></td>
      <td>object</td>
      <td>Refer to the Kubernetes API documentation for the fields of the `metadata` field.</td>
      <td>true</td>
      </tr><tr>
        <td><b><a href="#gerritprojectspec">spec</a></b></td>
        <td>object</td>
        <td>
          GerritProjectSpec defines the desired state of GerritProject.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b><a href="#gerritprojectstatus">status</a></b></td>
        <td>object</td>
        <td>
          GerritProjectStatus defines the observed state of GerritProject.<br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### GerritProject.spec
<sup><sup>[↩ Parent](#gerritproject)</sup></sup>



GerritProjectSpec defines the desired state of GerritProject.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>name</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>true</td>
      </tr><tr>
        <td><b>branches</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>createEmptyCommit</b></td>
        <td>boolean</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>description</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>ownerName</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>owners</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>parent</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>permissionsOnly</b></td>
        <td>boolean</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>rejectEmptyCommit</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>submitType</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### GerritProject.status
<sup><sup>[↩ Parent](#gerritproject)</sup></sup>



GerritProjectStatus defines the observed state of GerritProject.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>branches</b></td>
        <td>[]string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>value</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>

## Gerrit
<sup><sup>[↩ Parent](#v2edpepamcomv1 )</sup></sup>






Gerrit is the Schema for the gerrits API.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
      <td><b>apiVersion</b></td>
      <td>string</td>
      <td>v2.edp.epam.com/v1</td>
      <td>true</td>
      </tr>
      <tr>
      <td><b>kind</b></td>
      <td>string</td>
      <td>Gerrit</td>
      <td>true</td>
      </tr>
      <tr>
      <td><b><a href="https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.20/#objectmeta-v1-meta">metadata</a></b></td>
      <td>object</td>
      <td>Refer to the Kubernetes API documentation for the fields of the `metadata` field.</td>
      <td>true</td>
      </tr><tr>
        <td><b><a href="#gerritspec">spec</a></b></td>
        <td>object</td>
        <td>
          GerritSpec defines the desired state of Gerrit.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b><a href="#gerritstatus">status</a></b></td>
        <td>object</td>
        <td>
          GerritStatus defines the observed state of Gerrit.<br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### Gerrit.spec
<sup><sup>[↩ Parent](#gerrit)</sup></sup>



GerritSpec defines the desired state of Gerrit.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>externalURL</b></td>
        <td>string</td>
        <td>
          ExternalURL gerrit full external url.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>restAPIUrl</b></td>
        <td>string</td>
        <td>
          RestAPIUrl gerrit http full api url.<br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>


### Gerrit.status
<sup><sup>[↩ Parent](#gerrit)</sup></sup>



GerritStatus defines the observed state of Gerrit.

<table>
    <thead>
        <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Description</th>
            <th>Required</th>
        </tr>
    </thead>
    <tbody><tr>
        <td><b>externalUrl</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>true</td>
      </tr><tr>
        <td><b>allProjectsSetup</b></td>
        <td>enum</td>
        <td>
          AllProjectsSetup is the state of the setup of the All-Projects project: its groups, access rules and webhooks.
pending: the setup started and did not end. The operator runs it again at each reconcile.
complete: the setup ended, or Gerrit had its default groups before the operator wrote this field.
A complete setup runs again only for a Gerrit with new data.<br/>
          <br/>
            <i>Enum</i>: pending, complete<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>available</b></td>
        <td>boolean</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>error</b></td>
        <td>string</td>
        <td>
          Error is the text of the last failure of the setup or of the step that exposes the configuration.
It is empty after a reconcile with no failure.<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>lastTimeUpdated</b></td>
        <td>string</td>
        <td>
          <br/>
          <br/>
            <i>Format</i>: date-time<br/>
        </td>
        <td>false</td>
      </tr><tr>
        <td><b>status</b></td>
        <td>string</td>
        <td>
          <br/>
        </td>
        <td>false</td>
      </tr></tbody>
</table>