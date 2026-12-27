---
name: release
description: Release a new version of video-to-podcast-service. Supports two release types — full (new image + chart) and chart-only (chart bump, existing image). Uses a PR-based flow when there are code changes to commit, so CI runs green on a PR before anything is tagged or published. Run in foreground (run_in_background: false) so step progress is visible in real time.
allowedTools:
  - Read
  - Edit
  - Bash(git *)
  - Bash(gh *)
  - Bash(helm *)
  - Bash(grep *)
  - Bash(docker *)
  - Bash(timeout *)
  - Bash(sleep *)
  - Bash(for *)
  - Bash(seq *)
---

## Release process for video-to-podcast-service

Follow these steps in order. Do not skip steps. After each step, report completion with a one-line status so the user can track progress.

> **Core principle — commit, push, and go green FIRST.** If there are any
> uncommitted or unpushed code/chart changes, they must land on `main` via a
> **pull request whose CI is green and which has been merged** BEFORE any tag is
> pushed or any artifact is published. Never tag or publish from a dirty or
> unmerged working tree. The version bump is part of that PR so CI validates the
> bumped chart. If the working tree is already clean and everything is on
> `main`, skip the PR flow (Step 4) and go straight to tagging/publishing.

### Polling rules (apply to EVERY `gh` wait in this process — never let a step hang)

These rules exist because a single bad poll loop can hang a release for minutes.
Obey them everywhere you wait on CI:

- **Never use the jq `//` default operator in `-q`** (e.g. `.conclusion // "pending"`).
  Under Git-Bash the `//` is rewritten by MSYS path conversion and the whole
  expression breaks, so every poll returns a parse error and the loop sleeps its
  full ceiling. Query `status` and `conclusion` as **separate** `--json` fields
  and default in the shell with `${var:-pending}`.
- **Wrap every `gh` call in `timeout 25 gh ...`** so one hung network call can't
  stall the loop.
- **Hard iteration cap** — at most 12 iterations, 30s apart (~6 min ceiling).
  Always `break` at the cap; never loop unbounded.
- **Run long waits as a background task** (`run_in_background: true`) so the turn
  is never blocked for minutes. Read the task's output file to collect the
  result, or react to its completion notification. Do not foreground-poll for
  more than one quick status check.
- Treat an empty/`null` conclusion as `pending`, never as an error.
- **A backgrounded shell can silently no-op.** If you launch a long `docker
  compose` (or any build) in the background, confirm it is actually progressing
  before waiting on it: its output file must advance beyond the first echoed
  line, and `docker compose ps` / `docker ps` must show the container building or
  running. An output file that stops at the first `echo` with no containers means
  the command never executed — stop it, do not wait on it, and relaunch. Never
  infer a test or build result from a stalled or empty log.

Reusable status snippet (status + conclusion as separate fields, no `//`):
```bash
S=$(timeout 25 gh run view "$RUN_ID" --repo jo-hoe/video-to-podcast-service --json status -q .status 2>/dev/null)
C=$(timeout 25 gh run view "$RUN_ID" --repo jo-hoe/video-to-podcast-service --json conclusion -q .conclusion 2>/dev/null)
echo "image: ${S:-?}/${C:-pending}"
```

### Step 1 — Determine version and release type

Report: `[Step 1/6] Determining version and release type...`

Check the current versions and what has changed since the last tag:
```bash
grep -E '^version:|^appVersion:' charts/video-to-podcast-service/Chart.yaml
git tag --sort=-v:refname | head -3
git log $(git tag --sort=-v:refname | head -1)..HEAD --oneline
git diff $(git tag --sort=-v:refname | head -1)..HEAD -- charts/video-to-podcast-service/ cmd/ internal/ go.mod go.sum Dockerfile Dockerfile.ui
git status --short   # also inspect the uncommitted working tree
```

**Determine release type from the diff AND the working tree:**
- **No release needed** — only non-app, non-chart files changed (e.g. `.claude/`, docs, CI config). Skip the bump and tag steps, but still land any uncommitted working-tree changes via the Step 4 PR flow (no version bump in that PR). Report: `[Step 1/6] No version bump needed — opening PR for non-release changes.`
- **Full release** — app code changed (`cmd/`, `internal/`, `go.mod`, `go.sum`, `Dockerfile`, `Dockerfile.ui`). Bumps both `version` and `appVersion`. Pushes a new semver tag to trigger the `Release` workflow (which builds both the api and ui images, then publishes the chart).
- **Chart-only release** — only chart templates/values changed (`charts/`), no app code changes. Bumps only `version`, keeps `appVersion`. Still pushes a `v<version>` tag: the `Release` workflow is now the only chart-publish trigger (the images job re-runs harmlessly for the unchanged appVersion, then the chart publishes).

Confirm the target version with the user if it is not obvious from the changes.

Report: `[Step 1/6] ✓ Release type: <full|chart-only>, chart version: <new-version>, appVersion: <app-version>`

### Step 2 — Bump Chart.yaml

Report: `[Step 2/6] Bumping Chart.yaml...`

**Full release:** update both fields in `charts/video-to-podcast-service/Chart.yaml`:
```yaml
version: <new-version>
appVersion: "<new-version>"
```

**Chart-only release:** update only `version`, leave `appVersion` unchanged:
```yaml
version: <new-version>
appVersion: "<current-app-version>"   # unchanged
```

This bump is committed as part of the PR in Step 4 so CI validates the bumped
chart — do NOT bump on a detached/main working tree.

Report: `[Step 2/6] ✓ Chart.yaml updated`

### Step 3 — Run integration tests locally

Report: `[Step 3/6] Running integration tests...`

Run the full test suite via Docker (includes CGO, ffmpeg, yt-dlp, and bgutil sidecar)
so the PR starts from a known-good state. Use `docker compose` (NOT a raw
`docker build`) — it builds AND runs the test container in one shot.

> **Freshness invariant — never test a stale image.** A pre-existing
> `video-to-podcast-service-test` image may predate the code being released, so a
> pass on it proves nothing. Every attempt MUST build from the current tree with
> **no cached application layers**: use `up --build` together with
> `--force-recreate`, and `build --no-cache` on the first attempt (a cached
> `go build`/`COPY` layer is exactly what hides a stale binary). Before trusting a
> green result, confirm from the log that the test container actually **ran**
> (test output present, container exited 0) — do not infer success from an empty
> or truncated log.

> **Transient-failure rule (prevents silent multi-minute hangs).** The Docker
> build's `go mod download` pulls modules from `proxy.golang.org`, which
> intermittently returns `stream error ... INTERNAL_ERROR` / HTTP/2 resets. That
> is a **network blip, not a code failure** — and because `go mod download` can
> stall for 10+ minutes before erroring, an un-retried failure looks exactly like
> a hung release. So ALWAYS run the test build through a bounded retry-with-backoff
> loop, and distinguish transient network errors (retry) from real test failures
> (stop immediately — retrying won't help):

```bash
LOG=.release-test.log
echo "HEAD under test: $(git rev-parse --short HEAD)"
docker compose -f docker-compose.test.yml down -v >/dev/null 2>&1   # no stale containers/volumes
ok=0
for attempt in 1 2 3; do
  echo "[Step 3/6] Test build attempt $attempt/3 (HEAD $(git rev-parse --short HEAD))..."
  # Build fresh so a cached layer can never hide a stale binary. --no-cache on the
  # first attempt; --force-recreate so containers are never reused from a prior run.
  nocache=""; [ "$attempt" -eq 1 ] && nocache="--no-cache"
  docker compose -f docker-compose.test.yml build $nocache >"$LOG" 2>&1 \
    && docker compose -f docker-compose.test.yml up --force-recreate --abort-on-container-exit >>"$LOG" 2>&1
  rc=$?
  if [ "$rc" -eq 0 ]; then ok=1; break; fi
  # Real test failures (non-zero test container, assertions) must NOT be retried.
  if grep -qiE 'FAIL|--- FAIL|test container .* exited|assertion' "$LOG" \
     && ! grep -qiE 'stream error|INTERNAL_ERROR|TLS handshake|i/o timeout|connection reset|proxy\.golang\.org.*read' "$LOG"; then
    echo "[Step 3/6] ✗ Real test failure — not retrying."; break
  fi
  # Otherwise treat as a transient network/build blip and back off.
  echo "[Step 3/6] Attempt $attempt failed (likely transient). Last lines:"; tail -15 "$LOG"
  docker compose -f docker-compose.test.yml down -v >/dev/null 2>&1
  [ "$attempt" -lt 3 ] && sleep $((attempt * 20))
done
```

Before trusting `$ok`, confirm the test container actually executed — the log must
show test output (e.g. `ok ` / `PASS` / `--- PASS` lines or the test binary's
summary), not just a successful build. A build that succeeds but runs no tests is
NOT a pass.

Check `$ok`. If it is not `1`, report the failure (`tail -40 "$LOG"`) and stop —
do not open a PR with failing local tests.

Clean up after — **always, on every exit path** (pass, real failure, or abort), so
no test containers, volumes, or networks are left orphaned:
```bash
docker compose -f docker-compose.test.yml down -v
rm -f .release-test.log
```

Report: `[Step 3/6] ✓ All tests passed`

### Step 4 — Open a PR, wait for green CI, and merge

Report: `[Step 4/6] Opening release PR...`

> This is the gate: code lands on `main` only through a green, merged PR. Tagging
> and publishing (Steps 4b–5) happen only AFTER the merge.

**4.1 — Branch.** If the working tree already sits on `main`, create a release
branch so the changes go through a PR rather than a direct push:
```bash
git fetch origin
git switch -c release/v<new-version> origin/main   # or reuse an existing feature branch
```

**4.2 — Commit.** Stage and commit all the release changes (app/test/chart edits
AND the Step 2 version bump) on the branch. Use `git diff --cached` and
`git log --oneline -5` to write an accurate message. Prefer a single feature
commit plus a `chore: bump chart and appVersion to <new-version>` commit, or one
combined commit — either is fine since the PR merges as a unit:
```bash
git add <changed files>
git commit -m "feat: <summary of the change>"
git add charts/video-to-podcast-service/Chart.yaml
git commit -m "chore: bump chart and appVersion to <new-version>"
```

**4.3 — Push the branch and open the PR:**
```bash
git push -u origin release/v<new-version>
gh pr create --repo jo-hoe/video-to-podcast-service --base main --fill \
  --title "release: v<new-version>" \
  --body "Release v<new-version>. <one-line summary of what changed.>"
PR=$(gh pr view --repo jo-hoe/video-to-podcast-service --json number -q .number)
echo "PR=#$PR"
```

**4.4 — Wait for PR CI to go green, then auto-merge.** Enable auto-merge so the PR
merges the moment required checks pass (repo auto-merge is enabled), then wait
(bounded, per the polling rules) for it to actually merge. Run the wait as a
**background task** so the turn is not blocked:
```bash
gh pr merge "$PR" --repo jo-hoe/video-to-podcast-service --squash --auto
```
Background wait loop (≤12 polls, 30s apart, status/conclusion as separate fields):
```bash
for i in $(seq 1 12); do
  STATE=$(timeout 25 gh pr view "$PR" --repo jo-hoe/video-to-podcast-service --json state -q .state 2>/dev/null)
  CHECKS=$(timeout 25 gh pr view "$PR" --repo jo-hoe/video-to-podcast-service --json statusCheckRollup -q '[.statusCheckRollup[].conclusion] | join(",")' 2>/dev/null)
  echo "[Step 4/6] Poll $i/12 — PR state: ${STATE:-?}, checks: ${CHECKS:-pending}"
  [ "$STATE" = "MERGED" ] && { echo "MERGED"; break; }
  if echo "$CHECKS" | grep -qiE 'failure|cancelled|timed_out'; then
    echo "[Step 4/6] ✗ PR checks failed: $CHECKS"
    gh pr checks "$PR" --repo jo-hoe/video-to-podcast-service 2>&1 | tail -20
    exit 1
  fi
  [ "$i" -eq 12 ] && { echo "[Step 4/6] ✗ ceiling reached without merge"; exit 1; }
  sleep 30
done
```
If checks fail, report the failing check and stop — do NOT tag or publish.

After the merge, sync local `main`:
```bash
git switch main && git pull --ff-only origin main
```

Report: `[Step 4/6] ✓ PR #<n> merged to main (CI green)`

> **Both release types now publish via the single `Release` workflow on the
> `v<new-version>` tag** (Step 4b). Chart publishing is no longer merge-triggered —
> it is gated behind the image build inside that one workflow. So even a chart-only
> release must push the tag to publish the chart.

### Step 4b — Tag merged main and wait for the Release workflow (images → chart)

Report: `[Step 4b/6] Tagging merged main and waiting for the Release workflow...`

> **Ordering invariant (image-before-chart):** the single `Release` workflow
> (`.github/workflows/release.yml`) triggers on the `v<new-version>` tag. It builds
> BOTH images (api + ui, a matrix `images` job) and then publishes the Helm chart in
> a `chart` job gated with `needs: images`. So the images are always pushed to GHCR
> before the chart that references them is published — a freshly published chart
> never points at a missing image tag. The whole run's conclusion is `success` only
> if the images matrix AND the chart job pass, so waiting on the single run confirms
> the entire release. For a chart-only release the images job still runs (rebuilding
> the same appVersion images is harmless) before the chart publishes.

Tag the merged `main` HEAD and push the tag:
```bash
git switch main && git pull --ff-only origin main
git tag v<new-version>
git push origin v<new-version>        # triggers the Release workflow (images -> chart)
```

Wait for the `Release` run on the `v<new-version>` tag ref to reach
`completed/success`, as a **background task**, obeying the polling rules:
```bash
RUN_ID=$(timeout 25 gh run list --repo jo-hoe/video-to-podcast-service --branch v<new-version> \
  --workflow "Release" --limit 1 --json databaseId -q '.[0].databaseId')
for i in $(seq 1 12); do
  S=$(timeout 25 gh run view "$RUN_ID" --repo jo-hoe/video-to-podcast-service --json status -q .status 2>/dev/null)
  C=$(timeout 25 gh run view "$RUN_ID" --repo jo-hoe/video-to-podcast-service --json conclusion -q .conclusion 2>/dev/null)
  echo "[Step 4b/6] Poll $i/12 — Release (images+chart): ${S:-?}/${C:-pending}"
  [ "$S" = "completed" ] && [ "$C" = "success" ] && { echo "RELEASE_OK"; break; }
  if [ "$S" = "completed" ] && [ "$C" != "success" ]; then
    echo "release workflow failed: $C"; gh run view "$RUN_ID" --repo jo-hoe/video-to-podcast-service --log-failed 2>&1 | tail -40; exit 1
  fi
  [ "$i" -eq 12 ] && { echo "[Step 4b/6] ✗ ceiling reached"; exit 1; }
  sleep 30
done
```

Report: `[Step 4b/6] ✓ Release workflow green — images (api + ui) pushed, then chart published`

### Step 5 — Confirm the chart job within the Release run

Report: `[Step 5/6] Confirming chart publish within the Release run...`

The chart is published by the `chart` job of the same `Release` run that Step 4b
waited on (gated `needs: images`). Since the run reached `success`, the chart job
succeeded. Confirm the published chart job's conclusion explicitly for the report:
```bash
for i in $(seq 1 12); do
  rc_s=$(timeout 25 gh run view "$RUN_ID" --repo jo-hoe/video-to-podcast-service --json status -q .status 2>/dev/null)
  rc_c=$(timeout 25 gh run view "$RUN_ID" --repo jo-hoe/video-to-podcast-service --json conclusion -q .conclusion 2>/dev/null)
  echo "[Step 5/6] Poll $i/12 — chart (in Release run): ${rc_s:-?}/${rc_c:-pending}"
  [ "$rc_s" = "completed" ] && { echo "CHART=$rc_c"; break; }
  [ "$i" -eq 12 ] && { echo "[Step 5/6] ✗ ceiling reached"; break; }
  sleep 30
done
```
If the chart job shows `failure`, fetch logs and stop:
```bash
timeout 60 gh run view "$RUN_ID" --repo jo-hoe/video-to-podcast-service --log-failed
```

Report: `[Step 5/6] ✓ Chart publish completed`

### Step 6 — Verify and confirm

Report: `[Step 6/6] Verifying published artifacts...`

Verify the chart was published. This repo does **not** publish charts to the OCI
registry — the `Release` workflow's chart job uses the classic chart-releaser flow,
which creates a GitHub Release and updates the gh-pages Helm index. (Do NOT use
`helm show chart oci://...` — there is no OCI chart package for this repo; it
returns "not found" for every version.)

Confirm the GitHub Release created by chart-releaser (created before the gh-pages
index is served, so it's the most reliable signal):
```bash
gh release view video-to-podcast-service-<new-version> --repo jo-hoe/video-to-podcast-service
```

Then confirm it is served from the gh-pages Helm repo (may lag slightly until the
Pages deployment finishes — retry a few times if needed):
```bash
helm repo add video-to-podcast-service https://jo-hoe.github.io/video-to-podcast-service 2>/dev/null; helm repo update video-to-podcast-service
helm search repo video-to-podcast-service/video-to-podcast-service --version <new-version>
```

For full releases, the image tag is confirmed by the image build succeeding in
Step 4b (the image API requires `read:packages` scope which may not be available).

If chart verification fails, report the error and stop.

Report: `[Step 6/6] ✓ Release complete`

Confirm:
- PR: `#<n>` merged to main with green CI
- Chart: GitHub Release `video-to-podcast-service-<new-version>` + gh-pages index lists `<new-version>`
- Images: `ghcr.io/jo-hoe/video-to-podcast-service:v<app-version>` (api) and `ghcr.io/jo-hoe/video-to-podcast-service-ui:v<app-version>` (ui) for a full release, or `unchanged at v<current-app-version>` (chart-only)

### Step 7 — Clean up the release branch

Report: `[Step 7/6] Cleaning up release branch...`

The release branch was squash-merged, so git will report it as "not fully merged"
and refuse a normal `git branch -d`. Force-delete both the local and remote copies:

```bash
git branch -D release/v<new-version>
git push origin --delete release/v<new-version>
```

If the local branch no longer exists (e.g. it was never checked out locally),
skip the `git branch -D` line — only the remote delete matters.

Report: `[Step 7/6] ✓ Branch release/v<new-version> deleted`
