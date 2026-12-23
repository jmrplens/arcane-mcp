# Update images safely

How to find out which containers and projects run outdated images and apply
the updates one step at a time, checking before and after.

## 1. Check for updates (nothing is pulled)

- `image_update.check_images` with action all asks the registries about every tagged local image
  and every image a container uses, waits for the whole scan and stores the
  results. For a few references use `image_update.check_images` with action batch or
  `image_update.check_ref`, and for a local image ID, `image_update.check_by_id`.
- `updater.project_check` checks the services of one Compose project
  (honouring their update-policy labels) and stores the results. Nothing is
  pulled or recreated.

## 2. Read the results (no registry calls)

- `image_update.summary`: totals of images with updates, digest updates and
  errors, from the stored results.
- `project.updates`: one project's stored update state (`hasUpdate`,
  `imagesWithUpdates`, `serviceUpdates`, `lastCheckedAt`).
- `container.list` and `image.list` (also the
  `arcane://environment/{environmentId}/containers` and
  `arcane://environment/{environmentId}/images` resources) show
  `updateInfo` per item. Filter them with `updates=has_update`.

Stored results are only as fresh as the last check: run step 1 again if
`lastCheckedAt` is old.

## 3. Before you apply

- Note what runs now: `project.runtime` (services, images, containers) or
  `container.get` for a standalone container.
- If the project keeps data in volumes, back them up first
  (`volume_backup.create`, see the volume backup guide).
- `updater.status` must show no update in progress: `updater.run` and
  `updater.container_update` refuse to start while another one holds the
  updater.
- `updater.run` with `dryRun=true` reports what it would update without
  changing anything.

## 4. Apply, smallest scope first

- One Compose project: `project.lifecycle` with action updateservices updates the listed services
  (names from `project.runtime`, empty means all), writing a newer tag into the
  compose file when an update-policy label selects one, then pulls and
  recreates them. `project.deploy` with action redeploy pulls every image of the project and
  brings it up again, recreating the containers whose image changed.
  `project.deploy` with action pull alone only downloads: running containers keep their old
  images until `project.deploy` with action up or `project.deploy` with action redeploy.
- One standalone container: `updater.container_update` pulls its tag and
  recreates it when the image changed (same name, new ID).
- Everything pending: `updater.run` applies the standalone image updates found
  by the checks, and `resourceIds` with a `type` limits it. With or without
  `resourceIds`, a manual run also updates the containers that opted out (the
  `com.getarcaneapp.arcane.updater=false` label or the
  `autoUpdateExcludedContainers` setting) and have a pending update: without
  `resourceIds`, every one of them. Pass `automatic=true` to honour those
  opt-outs as the scheduled auto-update does.

All of these except `project.deploy` with action pull are destructive and need confirmation.

## 5. Verify and clean up

- `project.get` / `project.runtime`, or `container.get`, for the new state,
  and `project.logs` or `container.logs` for start-up errors.
- `updater.history` records what `updater.run`, `updater.container_update` and
  the scheduled auto-update did to each container, and `updater.overview` sums
  it up with the newest failures. The project actions report in their own
  result and in `activity.list`.
- Old images stay on disk unless the `pruneAfterUpdating` environment setting
  is on: `image.counts` shows how much is unused, and `image.prune` removes it
  (destructive, `dangling=true` keeps tagged images).
