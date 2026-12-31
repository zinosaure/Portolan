---
name: release
description: Publish a version of Portolan, its Docker image and its APK. Use only when the owner asks for a release.
---

# Release a version

1. The tests pass, all of them: see the `test-app` skill.
2. Move what is under `## [Unreleased]` in `CHANGELOG.md` to `## [X.Y.Z] - date`, set `VERSION`, commit
   `chore(release): vX.Y.Z`.
3. `./release.sh` builds the signed APK, puts it in the image, runs the server's tests and checks that nothing
   private is in the repository. It publishes nothing.
4. Install that APK on a real phone, over the previous version, and pair it with that image.
5. With the owner's agreement: `./release.sh publish` pushes the image to GitHub and to Docker Hub, the tag, and the GitHub release.

## Traps

- **The key that signs the APK** is in the folder `PORTOLAN_KEY` (`release.jks` and `password`), never in the
  repository. Lost, no update installs over the app any more: everyone has to uninstall it. Keep a copy elsewhere.
- **`VERSION` must grow**: Android refuses an older number, `X * 10000 + Y * 100 + Z`.
- **The page of the server installs the app that is in its own image**: an image built without `release.sh` has none. Updates come from GitHub, except from an image made by
  `./release.sh dev`, for one's own phones: its app is named `X.Y.Z-dev` and has the same number, so the next one published must be higher.
