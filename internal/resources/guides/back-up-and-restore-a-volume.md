# Back up and restore a volume

How to take a backup of one Docker volume, check what it holds, and put
it back, whole or in part. These are Arcane's per-volume backups. Arcane's
own database and settings are backed up with `backup.create` instead.

## 1. Find the volume

- `volume.list` gives the `volumeName` of each volume and the containers that
  mount it, and `volume.get` shows one volume's details.

## 2. Back it up

- `volume_backup.create` with `volumeName` starts the backup and returns at
  once with the new entry (`status` running). Without a body the backup is
  local. `destination` (local, s3, local_s3) with `s3DestinationId` from
  `s3_destination.list` sends it to S3.
- Poll `volume_backup.list` (same `volumeName`) until the entry's `status` is
  succeeded or failed. Its `id` is the `backupId` of every later step.
- A second backup of the same volume while one runs fails with 409.

## 3. Check what the backup holds

- `volume_backup.files`: every file path in the backup.
- `volume_backup.browse_files`: one directory level at a time, with paging and
  search.
- `volume_backup.has_path`: whether one path is in the backup.
- `volume_backup.download`: the backup as a .tar.gz blob, only for backups with
  a local copy and within the server's download limit.

## 4. Restore

Both restores are destructive and need confirmation. Before either, Arcane
stops the running containers that use the volume, takes a **safety backup**
(listed by `volume_backup.list` with trigger safety) and starts the containers
again afterwards.

- `volume_backup.restore` (`volumeName` and `backupId`) overwrites the whole
  volume: files not in the backup are removed. A missing volume is created
  first. It is refused while a running Arcane-managed container mounts the
  volume.
- `volume_backup.restore` with action restorefiles restores only the given `paths` (from
  `volume_backup.files` or `volume_backup.browse_files`), and a directory path is
  restored as a whole. Other files stay as they are.

Then check the application: `container.get` or `project.runtime` for the
containers, `container.logs` for errors.

## Scheduled backups and retention

- `volume_backup.policy_get` shows the volume's schedules, and `volume_backup.policy_update`
  replaces the whole list (an omitted policy is deleted). Schedules use a
  six-field cron with seconds, such as `0 0 3 * * *`.
- `volume_backup.delete` removes one backup, its S3 copy included
  (destructive).
- `volume_backup.upload_to_s3` copies a succeeded local backup to S3.
