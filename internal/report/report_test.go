package report

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestScrub(t *testing.T) {
	text := strings.Join([]string{
		`time=2026-12-06T09:13:25.795+08:00 level=ERROR msg="the sync engine could not start" err="open C:\Users\someone\Documents\tax 2026.xlsx: denied"`,
		`path="docs/plan b.txt" room=abcdefghjk12 device=LAPTOP-7 to=D:\Backup Holiday Photos was here`,
		`dial https://example.org/api/rooms/abc: 203.0.113.9:3478 and 2001:db8::1 mail me@example.com`,
		`\\nas\share\x and /Users/someone/Pictures/a.jpg and token 3f9a8b7c6d5e4f3a2b1c`,
	}, "\n")
	out := Scrub(text, []string{"Holiday Photos", "roomcodeqq"})
	for _, kept := range []string{"someone", "tax 2026", "plan b", "abcdefghjk12", "LAPTOP-7", "Backup", "Holiday Photos", "example.org", "203.0.113.9", "2001:db8", "me@example.com", "nas", "Pictures", "3f9a8b7c6d5e4f3a2b1c"} {
		if strings.Contains(out, kept) {
			t.Errorf("%q is still in the report:\n%s", kept, out)
		}
	}
	for _, want := range []string{"the sync engine could not start", "time=2026-12-06T09:13:25.795+08:00"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q was taken out:\n%s", want, out)
		}
	}
}

type received struct {
	mu      sync.Mutex
	reports []map[string]string
}

func (r *received) server(t *testing.T) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/api/app-reports" {
			http.NotFound(w, req)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(req.Body).Decode(&body)
		r.mu.Lock()
		r.reports = append(r.reports, body)
		r.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(server.Close)
	return server
}

func (r *received) wait(t *testing.T, n int) []map[string]string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		r.mu.Lock()
		got := append([]map[string]string(nil), r.reports...)
		r.mu.Unlock()
		if len(got) >= n || time.Now().After(deadline) {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The crashing half of TestCrashIsSentAtTheNextStart, in a process of its own.
func TestCrashChild(t *testing.T) {
	dir := os.Getenv("REPORT_CRASH_DIR")
	if dir == "" {
		t.Skip("only as the crashing process")
	}
	reporter := &Reporter{Dir: dir, Process: "service", LogFile: filepath.Join(dir, "log.txt")}
	reporter.CatchCrashes()
	_ = os.WriteFile(reporter.LogFile, []byte("level=INFO msg=\"syncing C:\\Users\\someone\\Secret\"\n"), 0o600)
	go func() { panic("boom in a goroutine") }()
	time.Sleep(5 * time.Second)
}

func TestCrashIsSentAtTheNextStart(t *testing.T) {
	dir := t.TempDir()
	child := exec.Command(os.Args[0], "-test.run=^TestCrashChild$")
	child.Env = append(os.Environ(), "REPORT_CRASH_DIR="+dir)
	if err := child.Run(); err == nil {
		t.Fatal("the child did not crash")
	}
	var got received
	server := got.server(t)
	reporter := &Reporter{Dir: dir, Origin: func() string { return server.URL }, App: "foldersync", Version: "0.0.1", Process: "service", LogFile: filepath.Join(dir, "log.txt")}
	reporter.CatchCrashes()
	t.Cleanup(func() { _ = debug.SetCrashOutput(nil, debug.CrashOptions{}) }) // the runtime holds the file
	reports := got.wait(t, 1)
	if len(reports) != 1 {
		t.Fatalf("reports: %d", len(reports))
	}
	report := reports[0]
	if report["kind"] != "crash" || report["message"] != "panic: boom in a goroutine" || report["process"] != "service" || report["platform"] == "" || report["installId"] == "" {
		t.Fatalf("report: %+v", report)
	}
	if !strings.Contains(report["detail"], "goroutine") || !strings.Contains(report["detail"], "---- log ----") {
		t.Fatalf("the stack or the log is missing:\n%s", report["detail"])
	}
	if strings.Contains(report["detail"], "someone") || strings.Contains(report["detail"], "Secret") {
		t.Fatalf("a path went along:\n%s", report["detail"])
	}
	// Sent once: the next start has nothing to send.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "crash-service-pending.txt")); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the sent crash is still pending")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestErrorsAreSentOnceAndCanBeTurnedOff(t *testing.T) {
	dir := t.TempDir()
	var got received
	server := got.server(t)
	reporter := &Reporter{Dir: dir, Origin: func() string { return server.URL }, App: "foldersync", Version: "0.0.1", Process: "icon",
		Hidden: func() []string { return []string{"myroomcode"} }}
	logger := slog.New(Handler(slog.NewTextHandler(io.Discard, nil), reporter))
	logger.Info("not sent")
	logger.Error("the sync engine could not start", "err", "room myroomcode is gone")
	logger.Error("the sync engine could not start", "err", "again")
	got.wait(t, 1)
	time.Sleep(300 * time.Millisecond)
	reports := got.wait(t, 0)
	if len(reports) != 1 {
		t.Fatalf("reports: %d %+v", len(reports), reports)
	}
	if reports[0]["kind"] != "error" || reports[0]["message"] != "the sync engine could not start" || strings.Contains(reports[0]["detail"], "myroomcode") {
		t.Fatalf("report: %+v", reports[0])
	}

	if err := SetOff(dir, true); err != nil || !Off(dir) {
		t.Fatal("not turned off")
	}
	logger.Error("another fault")
	time.Sleep(300 * time.Millisecond)
	if n := len(got.wait(t, 0)); n != 1 {
		t.Fatalf("sent while turned off: %d", n)
	}
	if err := SetOff(dir, false); err != nil || Off(dir) {
		t.Fatal("not turned back on")
	}
}
