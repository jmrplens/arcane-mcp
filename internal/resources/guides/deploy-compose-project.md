# Deploy a Compose project

How to put a Docker Compose application on an Arcane environment and check
that it runs. Every step names the catalog action that performs it.

## 1. Pick the environment

- `environment.list` (or the `arcane://environments` resource) gives the
  `environmentId` of every Docker host. `"0"` is Arcane's local host. Most
  actions default to the configured environment when `environmentId` is
  omitted.
- `project.list` (or `arcane://environment/{environmentId}/projects`) shows
  what is already deployed, so you do not create a second project with the
  same name.

## 2. Get the compose text

- Write it yourself, or start from a template: `template.list` or
  `template.list_all` finds one, and `template.content` returns its compose
  YAML (`content`) and env file (`envContent`), ready for the next step.
- From a Git repository instead, use GitOps: `gitops.create` (repository from
  `git_repository.list`) clones the repository and creates the project, but it
  starts it only when `redeployAfterSync` is true.

## 3. Create the project

`project.create` writes the project directory and record without starting
anything. `project` is a JSON **string**
`{"name": ..., "composeContent": ..., "envContent": ...}` and `manifest` is a
JSON string too: `{"fileChanges":[]}` when there are no extra files. The
result carries the new project's `id`, the `projectId` of every later step.

## 4. Deploy

- `project.deploy` with action up brings the project up and waits until Arcane reports
  completion. The result has `status`, an `activityId` and the tail of the
  compose output. `pullPolicy` (missing, always, never) overrides the
  instance default.
- Services with a `build:` directive need `project.build` first
  (`project.get` reports `hasBuildDirective`).

## 5. Verify

- `project.get` (or `arcane://environment/{environmentId}/project/{projectId}`):
  `status`, `serviceCount` versus `runningCount`, and `configurationError`
  when the compose file is wrong.
- `project.runtime`: each service's container, status and health. Its
  `containerId` works with every `container.*` action.
- `project.logs`: the interleaved logs of all services, each line tagged with
  its service.

## Changing it later

- `project.compose` returns the current compose, env and override text. Read
  it before `project.update`, which **replaces** those files (destructive,
  needs confirmation) and does not touch running containers: apply with
  `project.deploy` with action up or `project.deploy` with action redeploy.
- `project.lifecycle` with action restart only restarts existing containers. Compose or env changes
  need `project.deploy` with action up or `project.deploy` with action redeploy.
- `project.lifecycle` with action down stops and removes the containers and networks but keeps
  files and volumes, so `project.deploy` with action up starts it again. `project.destroy` also
  deletes the project (its files by default, its volumes with
  `removeVolumes=true`) and cannot be undone. Both are destructive.
