# Releasing the tools

A `tools-vX.Y.Z` tag runs [`.github/workflows/release.yml`](../.github/workflows/release.yml):

| Job | Does |
|---|---|
| `build` | `flow-tools` for darwin/arm64, darwin/amd64, linux/amd64, linux/arm64 and windows/amd64 (stamped `-X main.version=X.Y.Z`), `machine-tools` for the four unix targets with `.github/scripts/build-machine-tools.sh` (unstamped, so its bytes depend only on the source), and fails when one differs from the copy committed under `plugins/machine/bin` |
| `publish` | `checksums.txt`, a provenance attestation for every binary, and the GitHub Release with the 9 binaries and `checksums.txt` |
| `bump` | a PR from `tools-lock/X.Y.Z` that pins `plugins/flow/tools.lock` to the release: its version, the four unix hashes and `ported=` (what the released `flow-tools --tools` prints) |

Merging the bump PR is the update: the plugins carry no `version`, so users get it when they update
the marketplace. A pull request that touches `tools/`, `.github/scripts/` or the workflow runs only
`build`. [`tools-lock.yml`](../.github/workflows/tools-lock.yml) fails any change whose lock does not
match the checksums of the release it names (`.github/scripts/check-tools-lock.sh`).

**The machine binaries are committed, not downloaded.** From the cut-over (#75) on, launchd,
systemd and the SessionStart hook run `plugins/machine/bin/machine-tools` (a dispatcher) at a
fixed path, with no network; until then they still run `machine.rb`. The test
workflow's `machine` job fails any change whose four `machine-tools-<os>-<arch>` files differ from
a rebuild (`.github/scripts/build-machine-tools.sh --check`), so a PR that changes
`tools/cmd/machine-tools` or a package it imports commits its rebuild:

```bash
.github/scripts/build-machine-tools.sh plugins/machine/bin   # the toolchain of tools/go.mod, no -X
```

`build` then fails a tag whose `machine-tools` differ from the files its commit carries, so the
released binaries are the committed ones, byte for byte, and their provenance attestation verifies
the committed files too (`gh attestation verify plugins/machine/bin/machine-tools-darwin-arm64 --repo
zoolutions/claude-plugins`). The bump PR has nothing to copy: `main` already carries them.

## When

When a change under `tools/` must reach a plugin: a port that the cut-over (#75) switches on, or a
fix to a tool already ported. Nothing else needs a release.

**Order.** Only `tools-v0.1.0` is cut before #75: it registers no tool, so it proves the pipeline
and changes nothing a user runs. Later tags wait for #75, and a bump PR whose `ported=` lists a tool
is merged only there.

## One-time setting

The `bump` job opens its PR with the workflow's token, which needs Settings → Actions → General →
Workflow permissions → "Allow GitHub Actions to create and approve pull requests" turned on, or:

```bash
gh api -X PUT repos/zoolutions/claude-plugins/actions/permissions/workflow \
  -f default_workflow_permissions=read -F can_approve_pull_request_reviews=true
```

With it off, `bump` pushes the branch, fails, and its summary links the compare page to open the PR
by hand.

## Cut a release

```bash
git switch main && git pull --ff-only
(cd tools && go vet ./... && go test ./...)
git tag tools-vX.Y.Z && git push origin tools-vX.Y.Z
gh run watch --exit-status "$(gh run list --workflow release.yml --event push --limit 1 --json databaseId --jq '.[0].databaseId')"
gh release view tools-vX.Y.Z --json assets --jq '.assets[].name'   # 9 binaries and checksums.txt
```

The tag must be `tools-v` and three numbers, on a commit of `main`; `build` refuses anything else.

## Merge the bump PR

A PR the workflow opens does not start other workflows, so its checks have not run. Run the check
locally, then close and reopen the PR (or push an empty commit to it) so CI runs, then merge:

```bash
gh pr checkout <bump PR>
.github/scripts/check-tools-lock.sh     # fetches the release's checksums.txt
gh pr close <bump PR> && gh pr reopen <bump PR>
```

Its diff is `plugins/flow/tools.lock` only: the version, the four hashes and `ported=`.

## Verify

```bash
gh release download tools-vX.Y.Z -p flow-tools-linux-amd64
gh attestation verify flow-tools-linux-amd64 --repo zoolutions/claude-plugins

# End to end from main, on a clean cache:
cache=${XDG_CACHE_HOME:-$HOME/.cache}; case $cache in /*) ;; *) cache=$HOME/.cache ;; esac
rm -rf "$cache/zoolutions-claude-plugins"   # the launcher ignores a relative XDG_CACHE_HOME
plugins/flow/bin/flow-tools --version                            # flow-tools X.Y.Z, downloaded and verified
FLOW_TOOLS_NO_DOWNLOAD=1 plugins/flow/bin/flow-tools --version   # the same, from the cache
```

## Recover

- **A job failed.** "Re-run failed jobs". `publish` fails if the release already holds an asset
  with other bytes, uploads only what an earlier attempt left out, and publishes a release an
  interrupted attempt left as a draft; `bump` reuses a pushed
  `tools-lock/X.Y.Z` branch that pins the same lock and ends green when the PR is already open or
  `main` or an open `tools-lock/X.Y.Z` PR already pins the release or a newer one (close a stale
  bump PR and re-run `bump` to pin an older tag on purpose).
- **A `bump` was cancelled** (another tag's bump arrived while it waited): re-run it.
- **An asset was left half-uploaded** and a re-run of `publish` cannot list or download it: delete
  it (`gh release delete-asset tools-vX.Y.Z <asset>`) and re-run; the other assets are still checked.
- **A release is bad.** Cut a new patch tag. Never move a tag, delete a release or replace its
  assets: the pin of everyone who merged the old lock would stop matching and their launcher would
  refuse the binary.
