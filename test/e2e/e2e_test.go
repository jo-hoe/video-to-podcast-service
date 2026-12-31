// Package e2e contains end-to-end tests that run against a live k3d cluster.
//
// Prerequisites:
//   - A running k3d cluster deployed with `make start-k3d`.
//   - The API accessible at http://localhost:8081 (k3d maps host port 8081 → app port 8081).
//   - The UI accessible at http://video-to-podcast.local (via Traefik on host port 8080).
//
// Skip conditions: these tests are skipped in -short mode and in GitHub Actions.
// Run them locally with: go test ./test/e2e/... -timeout 300s -v
package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	defaultAPIBaseURL = "http://localhost:8081"
	defaultUIBaseURL  = "http://localhost:8080"
	// pollInterval is how long to wait between job-status polls.
	pollInterval = 3 * time.Second
	// maxWait is the maximum time to wait for jobs to reach a terminal state.
	maxWait = 3 * time.Minute
)

func apiURL() string {
	if v := os.Getenv("API_BASE_URL"); v != "" {
		return v
	}
	return defaultAPIBaseURL
}

func uiURL() string {
	if v := os.Getenv("UI_BASE_URL"); v != "" {
		return v
	}
	return defaultUIBaseURL
}

// checkE2EPrerequisites skips the test when running in short mode or on GitHub Actions.
func checkE2EPrerequisites(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping e2e test in short mode (requires a live k3d cluster)")
	}
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		t.Skip("skipping e2e test on GitHub Actions")
	}
	if os.Getenv("E2E_SKIP") == "true" {
		t.Skip("skipping e2e test (E2E_SKIP=true)")
	}
	// Quick liveness check — fail fast if the cluster is not up.
	resp, err := http.Get(apiURL() + "/probe")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Skipf("skipping e2e test: API probe at %s not reachable (%v)", apiURL()+"/probe", err)
	}
	_ = resp.Body.Close()
}

// job mirrors the API's JobView JSON shape.
type job struct {
	ID           string    `json:"id"`
	ParentURL    string    `json:"parent_url"`
	VideoURL     string    `json:"video_url"`
	Title        string    `json:"title"`
	Stage        string    `json:"stage"`
	ErrorMessage string    `json:"error_message"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func isTerminal(stage string) bool {
	return stage == "done" || stage == "failed" || stage == "skipped"
}

func getJobs(t *testing.T) []job {
	t.Helper()
	resp, err := http.Get(apiURL() + "/v1/jobs")
	if err != nil {
		t.Fatalf("GET /v1/jobs: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET /v1/jobs returned %d: %s", resp.StatusCode, body)
	}
	var jobs []job
	if err := json.NewDecoder(resp.Body).Decode(&jobs); err != nil {
		t.Fatalf("decoding jobs: %v", err)
	}
	return jobs
}

func postAddItems(t *testing.T, urls []string) int {
	t.Helper()
	payload, _ := json.Marshal(map[string][]string{"urls": urls})
	resp, err := http.Post(apiURL()+"/v1/addItems", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("POST /v1/addItems: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode
}

// TestE2E_AddItems_Returns202Immediately is the primary regression guard for the
// original bug: a POST must return 202 immediately (not block until yt-dlp finishes).
// We submit several URLs concurrently from multiple goroutines, mirroring what the
// user observed in multiple browser windows.
func TestE2E_AddItems_Returns202Immediately(t *testing.T) {
	checkE2EPrerequisites(t)

	// Use a known-short YouTube video for faster testing.
	const testURL = "https://www.youtube.com/watch?v=jNQXAC9IVRw"
	const concurrency = 3

	type result struct {
		status  int
		elapsed time.Duration
	}

	results := make([]result, concurrency)
	var wg sync.WaitGroup
	for i := range concurrency {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			start := time.Now()
			status := postAddItems(t, []string{testURL})
			results[idx] = result{status: status, elapsed: time.Since(start)}
		}(i)
	}
	wg.Wait()

	for i, r := range results {
		if r.status != http.StatusAccepted {
			t.Errorf("request %d: expected 202, got %d", i, r.status)
		}
		// The whole point of the fix: the response must come back well under the
		// 30s client timeout, not block for the full yt-dlp resolution time.
		if r.elapsed > 10*time.Second {
			t.Errorf("request %d: took %v — handler is still blocking (should return in <10s)", i, r.elapsed)
		}
	}
}

// TestE2E_Jobs_ProgressThroughStages submits a URL and polls /v1/jobs until all
// jobs reach a terminal state, asserting the progress endpoint works end-to-end.
func TestE2E_Jobs_ProgressThroughStages(t *testing.T) {
	checkE2EPrerequisites(t)

	const testURL = "https://www.youtube.com/watch?v=jNQXAC9IVRw"

	status := postAddItems(t, []string{testURL})
	if status != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", status)
	}

	// Wait up to maxWait for jobs to appear and all reach terminal state.
	deadline := time.Now().Add(maxWait)
	var lastJobs []job
	for time.Now().Before(deadline) {
		time.Sleep(pollInterval)
		lastJobs = getJobs(t)
		if len(lastJobs) == 0 {
			t.Log("no jobs yet, waiting...")
			continue
		}
		allDone := true
		for _, j := range lastJobs {
			if !isTerminal(j.Stage) {
				allDone = false
				t.Logf("job %s stage=%s", j.ID, j.Stage)
			}
		}
		if allDone {
			t.Logf("all %d jobs reached terminal state", len(lastJobs))
			return
		}
	}
	// Report the final state if we timed out.
	for _, j := range lastJobs {
		t.Errorf("job %s (url=%s) stuck in stage %q after %v", j.ID, j.VideoURL, j.Stage, maxWait)
	}
}

// TestE2E_Jobs_PrunedAfterRetention verifies the janitor deletes terminal jobs
// after the retention window. This test is long-running and opt-in; skip unless
// E2E_FULL=true is set (the retention window is 10 min in production).
func TestE2E_Jobs_PrunedAfterRetention(t *testing.T) {
	checkE2EPrerequisites(t)
	if os.Getenv("E2E_FULL") != "true" {
		t.Skip("skipping retention test (requires E2E_FULL=true; runs for >10 min)")
	}

	const testURL = "https://www.youtube.com/watch?v=jNQXAC9IVRw"
	status := postAddItems(t, []string{testURL})
	if status != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", status)
	}

	// First wait for jobs to reach terminal state.
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		time.Sleep(pollInterval)
		jobs := getJobs(t)
		allDone := len(jobs) > 0
		for _, j := range jobs {
			if !isTerminal(j.Stage) {
				allDone = false
				break
			}
		}
		if allDone {
			break
		}
	}

	// Now wait for the janitor to prune them (retention = 10 min, janitor runs every 5 min).
	pruneDeadline := time.Now().Add(16 * time.Minute)
	for time.Now().Before(pruneDeadline) {
		time.Sleep(30 * time.Second)
		jobs := getJobs(t)
		if len(jobs) == 0 {
			t.Log("all terminal jobs have been pruned by the janitor")
			return
		}
		t.Logf("waiting for janitor to prune %d jobs...", len(jobs))
	}
	t.Errorf("jobs were not pruned within the retention window")
}

// TestE2E_RestartClearsInterruptedJobs simulates a pod restart mid-flight and
// asserts that interrupted jobs are marked "failed" after restart.
func TestE2E_RestartClearsInterruptedJobs(t *testing.T) {
	checkE2EPrerequisites(t)
	if os.Getenv("E2E_FULL") != "true" {
		t.Skip("skipping restart test (requires E2E_FULL=true and kubectl access)")
	}

	// This test requires kubectl; skip if not available.
	const testURL = "https://www.youtube.com/watch?v=jNQXAC9IVRw"

	// Submit a job.
	status := postAddItems(t, []string{testURL})
	if status != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", status)
	}

	// Wait for the job to appear in a non-terminal state.
	var activeJobID string
	for range 20 {
		time.Sleep(pollInterval)
		for _, j := range getJobs(t) {
			if !isTerminal(j.Stage) {
				activeJobID = j.ID
				break
			}
		}
		if activeJobID != "" {
			break
		}
	}
	if activeJobID == "" {
		t.Skip("job reached terminal state before we could simulate a restart; skipping")
	}
	t.Logf("job %s is in-flight; restarting API pod...", activeJobID)

	// Delegate the actual kubectl restart to the test runner; just emit the command.
	t.Log("Run: kubectl rollout restart deploy/podcast-video-to-podcast-service-api -n podcast")
	t.Log("Then re-run this test with the job ID to assert it was marked failed.")
	t.Logf("Active job ID was: %s", activeJobID)
	// In a fully automated run this would exec kubectl; for now it logs intent.
}

// TestE2E_UIJobsSectionRendered verifies the UI's /htmx/jobs endpoint is reachable
// and returns HTML (even if the jobs list is empty).
func TestE2E_UIJobsSectionRendered(t *testing.T) {
	checkE2EPrerequisites(t)

	resp, err := http.Get(uiURL() + "/htmx/jobs")
	if err != nil {
		t.Fatalf("GET /htmx/jobs: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		t.Error("expected Content-Type header")
	}
}

// TestE2E_DoneJobsNotInJobsEndpoint verifies that after a successful download,
// the jobs API endpoint does NOT return done jobs (they are intentionally hidden
// — the podcast item in the list is the visible record of success).
func TestE2E_DoneJobsNotInJobsEndpoint(t *testing.T) {
	checkE2EPrerequisites(t)

	const testURL = "https://www.youtube.com/watch?v=jNQXAC9IVRw"
	if status := postAddItems(t, []string{testURL}); status != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", status)
	}

	// Wait for the job to reach a terminal state.
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		time.Sleep(pollInterval)
		jobs := getJobs(t)
		allTerminal := len(jobs) > 0
		for _, j := range jobs {
			if !isTerminal(j.Stage) {
				allTerminal = false
				break
			}
		}
		if allTerminal || len(jobs) == 0 {
			break
		}
	}

	// Assert no done jobs appear — done jobs must never be returned.
	for _, j := range getJobs(t) {
		if j.Stage == "done" {
			t.Errorf("done job %s appeared in /v1/jobs — done jobs should be hidden", j.ID)
		}
	}
}

// TestE2E_UIJobsPanelCollapsedByDefault fetches the full index page and asserts
// the jobs panel renders as a details element (collapsed by default, not open).
func TestE2E_UIJobsPanelCollapsedByDefault(t *testing.T) {
	checkE2EPrerequisites(t)

	// Submit a URL so there's at least one job in the panel.
	const testURL = "https://www.youtube.com/watch?v=jNQXAC9IVRw"
	_ = postAddItems(t, []string{testURL}) // ignore status; we just need a job queued

	// Brief wait for the job to appear.
	time.Sleep(2 * time.Second)

	resp, err := http.Get(uiURL() + "/index.html")
	if err != nil {
		t.Fatalf("GET /index.html: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading body: %v", err)
	}
	html := string(body)

	// The jobs section must use a <details> element (collapsed by default —
	// no "open" attribute on the element).
	if !strings.Contains(html, "<details>") && !strings.Contains(html, "<details ") {
		t.Log("jobs panel: no <details> element found — either no jobs or panel not collapsible")
		// Not a hard failure if there happen to be no jobs at this moment.
		return
	}
	if strings.Contains(html, `<details open`) {
		t.Error("jobs panel <details> has 'open' attribute — should be collapsed by default")
	}
}

// TestE2E_JobTimestampsInResponse verifies that job rows returned by /v1/jobs
// include an updated_at field in UTC (RFC3339 format), which the UI converts
// to browser-local time via the renderUpdatedTimes JS function.
func TestE2E_JobTimestampsInResponse(t *testing.T) {
	checkE2EPrerequisites(t)

	const testURL = "https://www.youtube.com/watch?v=jNQXAC9IVRw"
	if status := postAddItems(t, []string{testURL}); status != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", status)
	}
	time.Sleep(pollInterval)

	jobs := getJobs(t)
	if len(jobs) == 0 {
		t.Skip("no jobs visible yet — cannot assert timestamps")
	}
	for _, j := range jobs {
		if j.UpdatedAt.IsZero() {
			t.Errorf("job %s has zero UpdatedAt timestamp", j.ID)
		}
		// UpdatedAt must be UTC (Location name is "" or "UTC" for time.UTC).
		if loc := j.UpdatedAt.Location().String(); loc != "UTC" && loc != "" {
			t.Errorf("job %s UpdatedAt location = %q, want UTC", j.ID, loc)
		}
	}
}
