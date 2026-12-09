# Versions and releases

OwnBridge has numbered releases (`0.1.0`, `0.2.0`, …) and a rolling
development build.

## What a release contains

Every release is on the
[releases page](https://github.com/ownlabs-dev/OwnBridge/releases) with what
changed, the image's exact digest and these files:

| File | What it is |
|------|------------|
| `ownbridge_X.Y.Z_linux_amd64.tar.gz` | Linux, Intel/AMD 64-bit |
| `ownbridge_X.Y.Z_linux_arm64.tar.gz` | Linux, ARM 64-bit (e.g. Raspberry Pi 4/5) |
| `ownbridge_X.Y.Z_darwin_arm64.tar.gz` | macOS, Apple silicon |
| `ownbridge_X.Y.Z_darwin_amd64.tar.gz` | macOS, Intel |
| `SHA256SUMS` | the checksums of the files above |

Each archive holds the `ownbridge` program with the web interface built
in, the licence and the README. Check a download before you use it:

```sh
sha256sum -c SHA256SUMS --ignore-missing   # macOS: shasum -a 256 -c SHA256SUMS --ignore-missing
tar xzf ownbridge_X.Y.Z_linux_amd64.tar.gz
```

Running it without containers is described in [Docker.md](Docker.md) (the
part on systemd) and [`../deploy/`](../deploy/). The macOS programs are not
signed by Apple; macOS asks before it starts them the first time.

## Which image to run

The image is `ghcr.io/ownlabs-dev/ownbridge`, for `linux/amd64` and
`linux/arm64`:

| Tag | What it is |
|-----|------------|
| `X.Y.Z` (e.g. `0.2.1`) | exactly that release; never changes |
| `X.Y` (e.g. `0.2`) | the newest release with that number, i.e. fixes only |
| `X` (e.g. `0`) | the newest release with that first number |
| `latest` | the newest release |
| `edge` | the newest state of `main`, built after every change; for testing |

The tags of one release all name the same image (the digest in the release
notes). For a server you rely on, run a release: pin `X.Y.Z` and move it on
purpose, or follow `latest`. `edge` is a development build and may break.

## Which version runs

```sh
docker compose exec ownbridge ownbridge version   # or: ownbridge version
```

prints `ownbridge 0.2.1` for a release, `ownbridge edge-<commit>` for the
`edge` image and `ownbridge dev` for a program built from source without a
version.

## How the version number is chosen

Every commit on `main` follows
[Conventional Commits](https://www.conventionalcommits.org/). A release
counts the commits since the previous release
([`../scripts/next-version.sh`](../scripts/next-version.sh)):

- a new feature (`feat:`) raises the second number: `0.4.2` → `0.5.0`,
- a fix (`fix:`, `perf:`) the third: `0.4.2` → `0.4.3`,
- a breaking change (`feat!:`, `fix!:`, or a `BREAKING CHANGE:` line)
  raises the first number from `1.0.0` on (`1.4.2` → `2.0.0`). Before
  `1.0.0` it raises the second number (`0.4.2` → `0.5.0`), and the release
  notes list it under "Breaking changes".

Other commits (`docs:`, `chore:`, `ci:`, …) release nothing on their own.
The first release is `0.1.0`. Going from `0.x` to `1.0.0` is a decision,
not a count: it is made by changing the script in a pull request.

## Making a release (maintainers)

Releases are made by hand from `main`, when the maintainer decides:
Actions → **release** → Run workflow, on the branch `main`.

1. **`dry-run`** (the default). Shows the next version and its notes in
   the run's summary and builds the binaries (kept for a week as the run's
   artifact `binaries`, to try them). Publishes nothing. Locally the same
   notes come from `scripts/next-version.sh notes.md`.
2. Read the summary. If the version or the notes are wrong, fix the
   commits' effect with a new pull request (the notes are the commit
   subjects), not by editing a release.
3. **`release`**. In this order, and only if the step before worked:
   - builds the binaries again from the same commit,
   - builds the image for both platforms and pushes it as `X.Y.Z`, `X.Y`,
     `X` and `latest`,
   - creates the GitHub release `vX.Y.Z` as a draft with the notes, the
     image digest and the files, then publishes it, which creates the tag
     `vX.Y.Z` on the commit the run started from,
   - lists the version in the
     [MCP Registry](https://registry.modelcontextprotocol.io) (workflow
     **mcp-registry**, see below).

A failed run can simply be re-run (or started again): a draft left behind
is completed, a published release is kept as it is.

**Never push a `v*` tag or create a release by hand.** The tag is what the
next release counts from; a tag without its release, or on the wrong
commit, makes the next run compute the wrong version or stop.

## The MCP Registry

OwnBridge is listed in the official MCP Registry as
`io.github.ownlabs-dev/ownbridge` ([`../server.json`](../server.json)): a
space's MCP address, `https://<host>/mcp/<space>`. The `release` run
publishes the new version after the release (it sets `version` in the file;
the version committed there may be older). It signs in with the run's
GitHub identity, so there is no secret to keep. A version already listed is
skipped and cannot be changed. If that step failed: Actions →
**mcp-registry** → Run workflow on `main`, with the version (empty means the
latest release).

## Repository settings (maintainers)

What the workflows need besides the files in
[`../.github/`](../.github/):

- **No secrets.** Every workflow uses only the run's own `GITHUB_TOKEN`:
  `packages: write` to push the image, `contents: write` for the release
  and the wiki, `id-token: write` for the MCP Registry.
- **The image's visibility.** The first push (the `edge` image after the
  first push to `main`) creates the package `ownbridge` in the
  organisation. Check that it is public, so `docker pull` works without
  signing in; if not, make it public in the package's settings (the
  organisation must allow public packages). There, under "Manage Actions
  access", this repository needs write access.
- **The wiki** must exist (one page is enough) before the **Wiki** workflow
  first runs; the workflow then overwrites it from `docs/`.
- **Tag rules.** If a ruleset ever restricts creating `v*` tags, GitHub
  Actions must be allowed to bypass it, or the release cannot create its
  tag.

### Rules for `main`

Settings → Rules (or Branches) for `main`:

- Require a pull request before merging (no direct pushes, no force
  pushes, no deletion).
- Require status checks to pass, with these checks (the job names as
  GitHub shows them):
  - `go` (workflow ci)
  - `web` (workflow ci)
  - `okf` (workflow ci)
  - `commits` (workflow Commits)
- Settings → General → Pull Requests: allow merge commits only (turn off
  squash merging and rebase merging). Release versions are computed from
  every commit a pull request brings in.

These checks always report on every pull request, so a pull request never
waits for a check that does not come. Renaming one of these jobs means
changing the rules too.
