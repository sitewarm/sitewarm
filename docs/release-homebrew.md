# Homebrew release

For maintainers. A tagged release publishes a Homebrew cask to
[`sitewarm/homebrew-tap`](https://github.com/sitewarm/homebrew-tap), so macOS
users can run:

```
brew install sitewarm/tap/sitewarm
```

GoReleaser writes `Casks/sitewarm.rb` into the tap on each stable tag. The
steps below are one-time setup, done by a maintainer, before the first tag that
should publish to Homebrew. For the rest of the release order see
[RELEASING.md](RELEASING.md).

## Why a cask

GoReleaser deprecated the `brews` key (formulas) in 2.10, and the release
workflow pins v2.18.3, so `.goreleaser.yaml` uses `homebrew_casks`. Two
consequences:

- A cask has no `test` block, so there is no `sitewarm --version` check in the
  tap. Check by hand after a release: `brew install sitewarm/tap/sitewarm &&
  sitewarm --version`.
- Homebrew quarantines cask downloads, which makes Gatekeeper block an unsigned
  binary. The cask has a post-install step that runs
  `xattr -dr com.apple.quarantine` on the installed binary. Remove that step
  from `.goreleaser.yaml` once releases are signed and notarized.

## One-time setup

1. **Create the tap repository.** Create a public repository
   `sitewarm/homebrew-tap` with a default branch named `main` and a README that
   says what it is and shows `brew install sitewarm/tap/sitewarm`. The
   `homebrew-` prefix is required: Homebrew maps `sitewarm/tap` to
   `sitewarm/homebrew-tap`. The repository needs at least one commit, so create
   it with the README.
2. **Create a fine-grained personal access token.** In GitHub, go to Settings,
   Developer settings, Personal access tokens, Fine-grained tokens. Set the
   resource owner to `sitewarm`, repository access to **Only select
   repositories** with `sitewarm/homebrew-tap` alone, and the repository
   permission **Contents: Read and write**. Leave every other permission unset.
   Give it an expiry and note the date, because an expired token makes the
   Homebrew step fail.
3. **Add the secret.** In `sitewarm/sitewarm`, go to Settings, Secrets and
   variables, Actions, and add a repository secret named
   `HOMEBREW_TAP_GITHUB_TOKEN` with the token as its value.
4. **Pass the secret to the release step.** `.github/workflows/release.yml`
   must give the token to the GoReleaser step, and only that step. Add this line
   to the `env:` block of the `goreleaser/goreleaser-action` step in the
   `release` job:

   ```yaml
   HOMEBREW_TAP_GITHUB_TOKEN: ${{ secrets.HOMEBREW_TAP_GITHUB_TOKEN }}
   ```

   Optionally add a step before it that prints a workflow warning when the
   secret is empty, so a skipped upload is visible in the run summary:

   ```yaml
   - name: Warn when the Homebrew tap is not configured
     env:
       TAP_TOKEN: ${{ secrets.HOMEBREW_TAP_GITHUB_TOKEN }}
     run: |
       if [ -z "$TAP_TOKEN" ]; then
         echo "::warning title=Homebrew tap skipped::HOMEBREW_TAP_GITHUB_TOKEN is not set, so the Homebrew cask will not be published."
       fi
   ```
5. **Tag a release.** Follow [RELEASING.md](RELEASING.md). When the workflow
   finishes, the tap has a new commit that updates `Casks/sitewarm.rb`.
6. **Check it.** On a Mac, run `brew install sitewarm/tap/sitewarm` and then
   `sitewarm --version`, which should print the release version.

## When the upload is skipped or fails

- The cask is not uploaded, and GoReleaser logs that it skipped it, when
  `HOMEBREW_TAP_GITHUB_TOKEN` is empty or unset, and for pre-release tags such
  as `v1.2.3-rc.1`. The GitHub release and its archives are still published.
  This is `skip_upload` in `.goreleaser.yaml`.
- If the token is set but the tap repository is missing or the token cannot
  write to it, the GoReleaser step reports an error after the GitHub release is
  already published. Fix the tap or the token, then re-run the failed job. Do
  not move or reuse the tag.

## Keep it private-safe

This repository and the tap are public. The cask holds only the public archive
URLs and checksums. Do not put tokens, plans or prices in either repository.
