# Releasing the tools

A `tools-vX.Y.Z` tag runs [`.github/workflows/release.yml`](../.github/workflows/release.yml):

| Job | Does |
|---|---|
| `build` | `flow-tools` for darwin/arm64, darwin/amd64, linux/amd64, linux/arm64 and windows/amd64 (stamped `-X main.version=X.Y.Z`), `machine-tools` for the four unix targets with `.github/scripts/build-machine-tools.sh` (unstamped, so its bytes depend only on the source), and fails when one differs from the copy committed under `plugins/machine/bin` |
| `publish` | `checksums.txt`, a provenance attestation for every binary, and the GitHub Release with the 9 binaries and `checksums.txt` |
| `bump` | the branch `tools-lock/X.Y.Z`, one commit by `.github/scripts/pin-flow-tools.sh`: `plugins/flow/tools.lock` pinned to the release (its version, the four unix hashes and `ported=`, what the released `flow-tools --tools` prints) and the four unix `flow-tools-<os>-<arch>` assets in `plugins/flow/bin`, mode 755. It tries to open the PR; the organization's policy refuses, and its summary links the compare page |

Merging the bump PR is the update: the plugins carry no `version`, so users get it when they update
the marketplace. A pull request that touches `tools/`, `.github/scripts/` or the workflow runs only
`build`. [`tools-lock.yml`](../.github/workflows/tools-lock.yml) fails any change whose lock does not
match the checksums of the release it names (`.github/scripts/check-tools-lock.sh`), or whose
`plugins/flow/bin` binaries do not match the lock (`.github/scripts/check-flow-binaries.sh`): binary =
lock = release. The flow binaries are committed once per release, by its bump, so the repository's
history grows by four binaries per release and never on an ordinary `tools/` PR.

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

## The bump PR is opened by hand

The organization's policy stops GitHub Actions from creating pull requests, and a repository cannot
turn that on. So `bump` pushes `tools-lock/X.Y.Z`, its `gh pr create` fails, and the job ends red with
a summary that links the compare page. That red `bump` is the usual end of a release: open the PR
from the branch (below).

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

Open it from the pushed branch; a PR a person opens runs its checks like any other:

```bash
gh pr create --base main --head tools-lock/X.Y.Z --title "chore(flow): pin flow-tools X.Y.Z" \
  --body "Pins plugins/flow/tools.lock to tools-vX.Y.Z and commits its four unix flow-tools binaries."
gh pr checkout <bump PR>
.github/scripts/check-tools-lock.sh     # fetches the release's checksums.txt
.github/scripts/check-flow-binaries.sh  # the committed binaries are the ones the lock pins
```

Its diff is one commit: `plugins/flow/tools.lock` (the version, the four hashes and `ported=`) and
the four `plugins/flow/bin/flow-tools-<os>-<arch>` binaries, mode 100755. `tools-lock.yml` runs on it.

**By hand**, when `bump` cannot run: from a clean `main`, put the release's `checksums.txt` and four
unix assets in a directory and run the job's script, which checks, pins and stages all five files:

```bash
gh release download tools-vX.Y.Z -p checksums.txt -p 'flow-tools-darwin-*' -p 'flow-tools-linux-*' -D /tmp/rel
chmod +x /tmp/rel/flow-tools-*
.github/scripts/pin-flow-tools.sh X.Y.Z /tmp/rel "$(/tmp/rel/flow-tools-<this os>-<arch> --tools)"
git switch -c tools-lock/X.Y.Z && git commit -m "chore(flow): pin flow-tools X.Y.Z"
git push -u origin tools-lock/X.Y.Z   # then open its PR as above
```

## Verify

```bash
# The committed files are the attested release assets:
gh attestation verify plugins/flow/bin/flow-tools-linux-amd64 --repo zoolutions/claude-plugins

# From main after the merge, with no network:
plugins/flow/bin/flow-tools --version   # flow-tools X.Y.Z, the committed binary
```

## Recover

- **A job failed.** "Re-run failed jobs". `publish` fails if the release already holds an asset
  with other bytes, uploads only what an earlier attempt left out, and publishes a release an
  interrupted attempt left as a draft; `bump` reuses a pushed
  `tools-lock/X.Y.Z` branch that holds the same lock and binaries and ends green when the PR is already open or
  `main` or an open `tools-lock/X.Y.Z` PR already pins the release or a newer one (close a stale
  bump PR and re-run `bump` to pin an older tag on purpose).
- **A `bump` was cancelled** (another tag's bump arrived while it waited): re-run it.
- **An asset was left half-uploaded** and a re-run of `publish` cannot list or download it: delete
  it (`gh release delete-asset tools-vX.Y.Z <asset>`) and re-run; the other assets are still checked.
- **A release is bad.** Cut a new patch tag. Never move a tag, delete a release or replace its
  assets: users keep running the bytes committed in `plugins/flow/bin`, but the release would no
  longer hold what `main` pins, and `tools-lock.yml` notices only when `checksums.txt` changes too.
- **The bump branch exists with another lock or other binaries**: `bump` refuses it; delete the
  branch and re-run the job.
