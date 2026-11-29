package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// syncBuffer is a concurrency-safe buffer for subprocess output.
type syncBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *syncBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buffer.Write(data)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buffer.String()
}

// findLogEntryArgs holds the inputs for findLogEntry and lastLogEntry.
type findLogEntryArgs struct {
	Logs    *syncBuffer
	Message string
}

// findLogEntry returns the first JSON log line with the given message.
func findLogEntry(args findLogEntryArgs) (map[string]any, bool) {
	for _, entry := range parseLogEntries(args.Logs) {
		if entry["message"] == args.Message {
			return entry, true
		}
	}

	return nil, false
}

// lastLogEntry returns the most recent JSON log line with the given message.
func lastLogEntry(args findLogEntryArgs) (map[string]any, bool) {
	var (
		last  map[string]any
		found bool
	)

	for _, entry := range parseLogEntries(args.Logs) {
		if entry["message"] == args.Message {
			last = entry
			found = true
		}
	}

	return last, found
}

// parseLogEntries decodes every valid JSON line from the subprocess output.
func parseLogEntries(logs *syncBuffer) []map[string]any {
	var entries []map[string]any

	for _, line := range strings.Split(logs.String(), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		entries = append(entries, entry)
	}

	return entries
}

// chromiumPIDs lists running Chromium processes by PID.
func chromiumPIDs(t testing.TB) map[string]struct{} {
	t.Helper()

	entries, err := os.ReadDir("/proc")
	require.NoError(t, err)

	pids := make(map[string]struct{})
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}

		cmdline, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil {
			continue
		}

		if strings.Contains(string(cmdline), "chromium") {
			pids[entry.Name()] = struct{}{}
		}
	}

	return pids
}

// requireChromium fails fast when no Chromium binary exists at the configured
// path. Rendering for real is mandatory here: replacing the generator with a
// double would turn these tests into fakes, so a missing binary is a hard
// error with install guidance instead of a silent skip.
func requireChromium(t testing.TB) {
	t.Helper()

	binaryPath := os.Getenv("CHROMIUM_BINARY_PATH")
	if binaryPath == "" {
		binaryPath = "/usr/bin/chromium"
	}
	require.FileExists(t, binaryPath,
		"Chromium binary not found at %q: install it (Debian/Ubuntu: apt install chromium, "+
			"Fedora: dnf install chromium, macOS: brew install chromium) or set CHROMIUM_BINARY_PATH",
		binaryPath)
}

// pdfPoolMetricsMessage identifies the periodic pool metrics entry.
const pdfPoolMetricsMessage = "pdf_pool_metrics"

// latestGoroutines reads the goroutine gauge from the most recent metrics entry.
func latestGoroutines(t testing.TB, logs *syncBuffer) (int, bool) {
	t.Helper()

	entry, ok := lastLogEntry(findLogEntryArgs{
		Logs:    logs,
		Message: pdfPoolMetricsMessage,
	})
	if !ok {
		return 0, false
	}

	value, ok := entry["goroutines"].(float64)
	if !ok {
		return 0, false
	}

	return int(value), true
}

// requireNoNewChromiumArgs holds the snapshot taken before the server started.
type requireNoNewChromiumArgs struct {
	Existing map[string]struct{}
	Message  string
}

// requireNoNewChromium waits until only pre-existing Chromium processes remain.
func requireNoNewChromium(t testing.TB, args requireNoNewChromiumArgs) {
	t.Helper()

	require.Eventually(t, func() bool {
		for pid := range chromiumPIDs(t) {
			if _, existed := args.Existing[pid]; !existed {
				return false
			}
		}

		return true
	}, 10*time.Second, 100*time.Millisecond, args.Message)
}

var (
	serverBinaryOnce sync.Once
	serverBinaryDir  string
	serverBinaryPath string
	serverBinaryErr  error
)

// buildServerBinary builds cmd/http once per test binary and returns its path.
func buildServerBinary(t testing.TB) (string, error) {
	t.Helper()

	serverBinaryOnce.Do(func() {
		repoRoot, err := filepath.Abs("../..")
		if err != nil {
			serverBinaryErr = err
			return
		}

		serverBinaryDir, err = os.MkdirTemp("", "serpentarius-e2e-bin-")
		if err != nil {
			serverBinaryErr = err
			return
		}

		serverBinaryPath = filepath.Join(serverBinaryDir, "serpentarius-http")
		build := exec.Command("go", "build", "-o", serverBinaryPath, "./cmd/http")
		build.Dir = repoRoot
		output, err := build.CombinedOutput()
		if err != nil {
			serverBinaryErr = fmt.Errorf("build cmd/http: %w: %s", err, output)
		}
	})

	return serverBinaryPath, serverBinaryErr
}

// cleanupServerBinary removes the shared build directory.
func cleanupServerBinary() {
	if serverBinaryDir == "" {
		return
	}

	_ = os.RemoveAll(serverBinaryDir)
}

// freePort reserves and releases a loopback port for a subprocess.
func freePort(t testing.TB) int {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())

	return port
}

// mergedEnv overlays overrides on the current process environment.
func mergedEnv(overrides map[string]string) []string {
	merged := make(map[string]string)
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		merged[key] = value
	}

	for key, value := range overrides {
		merged[key] = value
	}

	environment := make([]string, 0, len(merged))
	for key, value := range merged {
		environment = append(environment, key+"="+value)
	}
	sort.Strings(environment)

	return environment
}

// startServerProcessArgs holds the inputs for starting the real HTTP binary.
type startServerProcessArgs struct {
	Env              map[string]string
	Port             int
	ReadinessTimeout time.Duration
}

// serverProcess is a running real HTTP server started as a subprocess.
type serverProcess struct {
	BaseURL string
	Logs    *syncBuffer

	cmd     *exec.Cmd
	done    chan struct{}
	waitErr error
}

// startServerProcess builds on first use, starts the real binary and waits
// until it answers HTTP requests.
func startServerProcess(t testing.TB, args startServerProcessArgs) *serverProcess {
	t.Helper()

	binary, err := buildServerBinary(t)
	require.NoError(t, err)

	port := args.Port
	if port == 0 {
		port = freePort(t)
	}

	overrides := make(map[string]string, len(args.Env)+2)
	for key, value := range args.Env {
		overrides[key] = value
	}
	if _, ok := overrides["ENVIRONMENT"]; !ok {
		overrides["ENVIRONMENT"] = "test"
	}
	overrides["PORT"] = strconv.Itoa(port)

	logs := &syncBuffer{}
	cmd := exec.Command(binary)
	cmd.Env = mergedEnv(overrides)
	cmd.Stdout = logs
	cmd.Stderr = logs
	require.NoError(t, cmd.Start())

	process := &serverProcess{
		BaseURL: fmt.Sprintf("http://127.0.0.1:%d", port),
		Logs:    logs,
		cmd:     cmd,
		done:    make(chan struct{}),
	}

	go func() {
		process.waitErr = cmd.Wait()
		close(process.done)
	}()

	t.Cleanup(func() {
		process.kill()
		if t.Failed() {
			t.Logf("server logs:\n%s", logs.String())
		}
	})

	readinessTimeout := args.ReadinessTimeout
	if readinessTimeout == 0 {
		readinessTimeout = 20 * time.Second
	}

	client := &http.Client{Timeout: 2 * time.Second}
	require.Eventually(t, func() bool {
		response, err := client.Get(process.BaseURL + "/")
		if err != nil {
			return false
		}
		_ = response.Body.Close()

		return true
	}, readinessTimeout, 100*time.Millisecond, "server did not become ready")

	return process
}

// Signal sends a signal to the running server.
func (p *serverProcess) Signal(t testing.TB, signal os.Signal) {
	t.Helper()

	select {
	case <-p.done:
		t.Fatalf("server exited before receiving %v", signal)
	default:
	}

	err := p.cmd.Process.Signal(signal)
	if errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("server exited before receiving %v", signal)
	}

	require.NoError(t, err)
}

// Wait waits for the server to exit and returns its wait error.
func (p *serverProcess) Wait(t testing.TB, timeout time.Duration) error {
	t.Helper()

	select {
	case <-p.done:
		return p.waitErr
	case <-time.After(timeout):
		t.Fatalf("server did not exit within %s", timeout)

		return nil
	}
}

// Stop sends SIGTERM and waits for a clean exit, killing the process on timeout.
func (p *serverProcess) Stop(t testing.TB) {
	t.Helper()

	select {
	case <-p.done:
		return
	default:
	}

	_ = p.cmd.Process.Signal(syscall.SIGTERM)

	select {
	case <-p.done:
	case <-time.After(30 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

// kill forcefully terminates the server if it is still running.
func (p *serverProcess) kill() {
	select {
	case <-p.done:
		return
	default:
	}

	_ = p.cmd.Process.Kill()
	<-p.done
}

// postPDFArgs holds the inputs for sending one PDF request.
type postPDFArgs struct {
	BaseURL string
	Token   string
	Body    []byte
	Client  *http.Client
}

// postPDFResult carries the response and the observed round-trip duration.
type postPDFResult struct {
	StatusCode int
	Header     http.Header
	Body       []byte
	Duration   time.Duration
	Err        error
}

// doPDF sends one PDF request and reports transport failures instead of
// failing the test, so it is safe to call from concurrent goroutines.
func doPDF(args postPDFArgs) postPDFResult {
	client := args.Client
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}

	request, err := http.NewRequest(http.MethodPost, args.BaseURL+pdfEndpointPath, bytes.NewReader(args.Body))
	if err != nil {
		return postPDFResult{Err: err}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+args.Token)

	started := time.Now()
	response, err := client.Do(request)
	if err != nil {
		return postPDFResult{
			Duration: time.Since(started),
			Err:      err,
		}
	}
	defer func() {
		_ = response.Body.Close()
	}()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		return postPDFResult{
			Duration: time.Since(started),
			Err:      err,
		}
	}

	return postPDFResult{
		StatusCode: response.StatusCode,
		Header:     response.Header.Clone(),
		Body:       body,
		Duration:   time.Since(started),
	}
}

// postPDF sends a pre-serialized PDF request and reads the whole response.
func postPDF(t testing.TB, args postPDFArgs) postPDFResult {
	t.Helper()

	result := doPDF(args)
	if result.Err != nil {
		require.FailNow(t, "PDF request failed", "%v", result.Err)
	}

	return result
}

// tryProcessRSSBytes returns the resident set size and whether the process
// still exists. It tolerates processes disappearing while a sample is taken.
func tryProcessRSSBytes(pid int) (uint64, bool) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0, false
	}

	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "VmRSS:") {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0, false
		}

		kilobytes, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return 0, false
		}

		return kilobytes * 1024, true
	}

	return 0, false
}

// processRSSBytes returns the resident set size of a process that must stay alive.
func processRSSBytes(t testing.TB, pid int) uint64 {
	t.Helper()

	value, ok := tryProcessRSSBytes(pid)
	require.True(t, ok, "VmRSS not found for pid %d", pid)

	return value
}

// processFDCount returns the number of open file descriptors of a process.
func processFDCount(t testing.TB, pid int) int {
	t.Helper()

	entries, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	require.NoError(t, err)

	return len(entries)
}

// descendantPIDs returns every live process below root.
func descendantPIDs(t testing.TB, root int) []int {
	t.Helper()

	parentByPID := make(map[int]int)
	entries, err := os.ReadDir("/proc")
	require.NoError(t, err)

	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}

		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue
		}

		closeParen := strings.LastIndexByte(string(data), ')')
		if closeParen < 0 {
			continue
		}

		fields := strings.Fields(string(data)[closeParen+1:])
		if len(fields) < 2 {
			continue
		}

		parent, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		parentByPID[pid] = parent
	}

	var descendants []int
	for pid := range parentByPID {
		if pid == root {
			continue
		}

		current := pid
		for range 32 {
			parent, ok := parentByPID[current]
			if !ok || parent == current {
				break
			}
			if parent == root {
				descendants = append(descendants, pid)
				break
			}
			current = parent
		}
	}
	sort.Ints(descendants)

	return descendants
}

// chromiumDescendantPIDs returns the Chromium processes below root.
func chromiumDescendantPIDs(t testing.TB, root int) []int {
	t.Helper()

	var pids []int
	for _, pid := range descendantPIDs(t, root) {
		cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err != nil {
			continue
		}
		if strings.Contains(string(cmdline), "chromium") {
			pids = append(pids, pid)
		}
	}

	return pids
}

// chromiumRSSBytes returns the summed resident memory of Chromium below root.
func chromiumRSSBytes(t testing.TB, root int) uint64 {
	t.Helper()

	var total uint64
	for _, pid := range chromiumDescendantPIDs(t, root) {
		if value, ok := tryProcessRSSBytes(pid); ok {
			total += value
		}
	}

	return total
}
