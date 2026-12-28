# Send review files from Dayguild Connect

Connect 2.3 can publish selected files directly from an approved computer to a private, project-owned storage Worker. Dayguild stores the issue link, file metadata, checksums and reviews. The publisher keeps the user's local paths, storage URLs and file bodies out of the issue. Reviewers open published results in the browser even when the computer is offline.

## Set up one project

1. Configure the project's [storage gateway](../storage/) in Dayguild. Use a separate private bucket and signing key for each project. Keep the bucket's public URL disabled.
2. On the Guild owner's paired computer, enable project execution, register the trusted source, and link it to the correct project under **Project workspaces**. Check **Ready** for this installation. A personal folder created by default or assigned with the older `execution bind` command cannot publish.
3. While the worker is idle, run the following command using the project's ID and its exact Workers origin. The local approval is independent of the web setting.

```sh
dayguild execution publish PROJECT_ID https://project.account.workers.dev
dayguild execution status
```

This enables automatic publication of explicitly declared media for successful owner assignments on this source. Treat task text and files as untrusted. Enable this only for projects whose agents may select files for this audience. File type and path checks cannot determine whether a valid screenshot contains confidential information.

To opt in to source archives and text diffs, append `--source`. Reviewers need their own source access grant to open them. Titles, summaries, test notes, file labels and change lists are visible to the review audience. Do not put source, credentials, personal information or local paths there.

To enable verified playable builds, supply an absolute path to the owner-installed packager. This example enables builds and keeps source publication off.

```sh
dayguild execution publish PROJECT_ID https://project.account.workers.dev /opt/review/package-game
```

**Changing or removing a grant prevents pending work from continuing under a new grant.** Wait for the queue to finish before changing settings. Use `dayguild execution unpublish PROJECT_ID` to stop future uploads locally. Revoke published revisions in Dayguild separately. Storage retention and deletion remain under the project owner's control.

## Declare a review

Connect tells eligible agents how to deliver media. Each turn has a fresh `$TMPDIR/dayguild-review` directory, or `%TEMP%\dayguild-review` on Windows. The agent copies finished files there and writes `manifest.json` last. Connect reads only this manifest and its named files on a successful task completion. A handoff, checkpoint, failure, chat or independent QA pass does not publish. No manifest means no transfer. Keep originals in the project when needed, since turn scratch is temporary.

```json
{
  "title": "Checkpoint entrance",
  "summary": "Check the fog and the sound as the outer door opens.",
  "snapshot": "Working copy based on revision 14",
  "engine": "Unreal Engine",
  "platform": "Linux",
  "tests": "Walked the route in the editor",
  "files": [
    {"name": "entrance.png", "kind": "image", "label": "Entry frame"},
    {"name": "route.mp4", "kind": "video"},
    {"name": "door.wav", "kind": "audio"}
  ],
  "changes": [
    {"path": "Content/Maps/Entrance.umap", "status": "modified"},
    {"path": "Content/Audio/Door.uasset", "status": "added"}
  ]
}
```

Use ordinary files with unique, simple ASCII basenames up to 160 bytes. Begin each name with a letter or digit. Spaces, dots, underscores and hyphens are allowed. Subdirectories, symlinks, hard links and device files are refused. Connect checks the file signature and computes size and SHA-256 itself. Maximums are 64 files, 16 GiB each, 32 GiB combined and 200 changes. A change path is project-relative and its status is `added`, `modified` or `removed`.

| Kind | Extensions |
| --- | --- |
| image | png, jpg, jpeg, webp |
| video | mp4, webm |
| audio | mp3, wav, ogg, m4a |
| source, with opt-in | zip, tar.gz |
| diff, with opt-in | diff, patch, txt |
| build | Reserved to the local packager |

Browser playback depends on the codec. For broad compatibility export an MP4 preview with H.264 video and AAC audio. Keep large originals and unapproved edits in the source workflow.

## Package and launch a playable build

For an approved source revision, set `"build": true` and use the exact full Git HEAD hash as `snapshot`. A build-only request may set `"files": []`. Never list a build archive in the agent manifest. The worker accepts no build command or launch assertion from the project. Uncommitted edits are not part of a Git build. Keep such previews separate until the revision is reviewed and promoted.

A locally trusted packager runs as the Connect service user. Install it outside every agent-controlled folder. Its bytes are pinned at configuration. Re-enroll after editing it. Connect executes a private copy with a restricted environment and two arguments, the full commit hash and an empty output directory. The tool must check the commit against a separately maintained approval source, build in isolation and launch the packaged game. It must exit successfully and write both `build.zip` and UTF-8 `verified.json` to the output directory. The report requires `snapshot`, lowercase `sha256` for the archive, `launched: true`, `engine`, `platform` and a nonempty `tests` summary. Only the matching archive is published. The maximum runtime is six hours.

**Linux Unreal example.** Copy [package-unreal-linux.py](../scripts/package-unreal-linux.py) to an operator-controlled location and customize its approved checkout root, private build volume, Unreal installation and game name. It requires Python 3.11+, Git, a working Linux Unreal toolchain and a volume large enough for a source copy, cooked files and the ZIP. Keep the trusted script executable and writable only by its owner.

For each approved build, have the trusted source workflow place a clean, complete checkout in `APPROVED/<full-commit>` with Git LFS content materialized and submodules initialized. Keep this tree immutable while packaging. Do not point that directory at the mutable agent checkout. Connect's optional per-issue clones omit submodules and intentionally skip LFS downloads. The example uses only tracked files from the independently approved checkout.

The example calls Unreal Automation Tool's [BuildCookRun](https://dev.epicgames.com/documentation/en-us/unreal-engine/build-operations-cook-package-deploy-and-run) for a Linux Development build. It expects a Linux launcher with the game's name and a working default map. Set COOK_RESERVE for the project’s peak build space. The example checks capacity, Git LFS pointers, submodules and enabled Linux plugin names before calling Unreal. Customize the plugin search if the project uses additional directories. It archives the staged files, extracts the ZIP into a fresh directory, launches that copy headlessly and checks for a clean exit and completed map load. Test and adjust the staging layout, launcher, startup marker and [command-line options](https://dev.epicgames.com/documentation/en-us/unreal-engine/unreal-engine-command-line-arguments-reference) for your version and project before enabling it. This smoke check does not exercise rendered frames, sound, multiplayer or gameplay. A Windows build needs a suitable toolchain and launch test for that target.

## Recovery

Connect freezes the selected files in private pairing state, reserves the result under the live assignment lease, and handles packaging and uploads independently of the agent turn. The owner gateway receives file bytes directly. Keep enough free space for both scratch and the private copy. Avoid credentials or arbitrary artifacts in the export folder.

The queue journals multipart progress in 16 MiB steps and checks for a completed upload before retrying. Resuming the same pairing can recover network transfers without repeating the agent turn. Signed upload URLs are refreshed in memory. Reservations expire after seven days. A failed or interrupted build is never automatically relaunched. Independent media can still publish with a warning. A build-only failure produces no playable result.

The issue receives a review revision after storage confirms every file and Dayguild rechecks the project, assignment and access. Until then a queued status does not establish delivery. Check worker logs for a rejected transfer. An interrupted or invalidated task may require a new approved result. Do not repeat external operations on the basis of a missing review alone.
