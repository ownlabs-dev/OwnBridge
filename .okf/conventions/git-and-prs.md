---
type: Convention
title: Git and pull requests
description: Conventional Commits, merge commits into protected main, pinned actions, releases by hand, and the public-repository rules.
tags: [git, process, ci, releases]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, Git
  - id: ci-yml
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/.github/workflows/ci.yml
    title: .github/workflows/ci.yml
  - id: commits-yml
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/.github/workflows/commits.yml
    title: .github/workflows/commits.yml
  - id: release-yml
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/.github/workflows/release.yml
    title: .github/workflows/release.yml
---

# Commits and merging

* `main` is protected: pull requests only, merged with a **merge commit**.
* Conventional Commits for every commit and PR title (`feat`, `fix`,
  `docs`, `build`, `ci`, `chore`, `refactor`, `test`, `perf`, optional
  scope and `!`); `commits.yml` checks both against
  `scripts/commit-type.sh`.[^agents] [^commits-yml]

# CI

`ci.yml` runs `go` (the scripts' tests, gofmt, `go mod tidy -diff`, vet,
`go test -race`, govulncheck), `web` (lint, test, `i18n:check`, build,
then a Go build with `-tags webui`) and `okf` (the validator with
`--strict`). They always run and report; on a pull request a job skips its
steps when the change cannot affect it (`scripts/ci-changes.sh`). Never
put `paths:` on `ci.yml`: a skipped workflow leaves required checks
waiting. `image.yml` builds the image for pull requests that touch it and
pushes `edge` from `main`.[^ci-yml]

# Dependencies and actions

New dependencies need a good reason; prefer the standard library and what
is already in `go.mod`. GitHub Actions are pinned to commit SHAs with a
version comment (the same SHAs OwnMail uses, raised together by
Dependabot).

# Releases

Made by hand with the `release` workflow on `main` (`dry-run` first). The
version comes from the Conventional Commits since the last tag
(`scripts/next-version.sh`); the image is pushed before the release is
published, and the notes carry its digest. Nothing tags or releases on its
own, and agents never push `v*` tags or publish releases.[^release-yml]

# Done

Done means tested end to end the way a person uses it; the pull request
template asks what was tested and what was not.

[^agents]: AGENTS.md, Git
[^ci-yml]: .github/workflows/ci.yml
[^commits-yml]: .github/workflows/commits.yml
[^release-yml]: .github/workflows/release.yml
