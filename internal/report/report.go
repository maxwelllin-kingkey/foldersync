// Package report sends what went wrong to the website, so a fault on
// someone's computer can be looked into: a crash (written to a file by the
// Go runtime as the process dies, sent at the next start) and the errors the
// app logs. File names, paths, room codes, device names, addresses and keys
// are taken out first; the website takes them out again.
//
// It can be turned off (Off / SetOff): a marker file in the app's data
// folder, so the background program and the window agree.
package report

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
)

// Reporter sends one process's reports.
type Reporter struct {
	// Dir is the app's data folder (the crash file, the marker, the install id).
	Dir string
	// Origin is the website (the settings' origin; tests use their own).
	Origin func() string
	// App, Version and Process say what sent it ("foldersync", "0.6.8", "service").
	App, Version, Process string
	// Hidden gives the words that must not leave the computer although no
	// pattern finds them: room codes, folder and device names, keys.
	Hidden func() []string
	// LogFile is this process's log: its last lines go with a report.
	LogFile string
	// Client is the HTTP client (nil: one with a 20-second timeout).
	Client *http.Client

	mu    sync.Mutex
	sent  map[string]bool
	day   string
	count int
}

// dailyLimit: reports one process sends a day at most (an error that comes
// back every minute must not become a stream).
const dailyLimit = 20

// logLines: how much of the log goes with a report.
const logLines = 80

// Platform is this computer's platform as the website names it.
func Platform() string {
	switch runtime.GOOS {
	case "darwin":
		return "mac"
	default:
		return runtime.GOOS
	}
}

const offMarker = "no-error-reports"

// Off says whether reports are turned off on this computer.
func Off(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, offMarker))
	return err == nil
}

// SetOff turns reports off (true) or back on.
func SetOff(dir string, off bool) error {
	path := filepath.Join(dir, offMarker)
	if !off {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return os.WriteFile(path, []byte("Error reports are turned off on this computer.\n"), 0o600)
}

// installID is a random name for this computer's copy of the app, only so
// the reports can say how many computers a fault reaches; nothing else uses it.
func (r *Reporter) installID() string {
	path := filepath.Join(r.Dir, "report-id")
	if data, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(data)); len(id) == 22 {
			return id
		}
	}
	buffer := make([]byte, 11)
	_, _ = rand.Read(buffer)
	id := hex.EncodeToString(buffer)
	_ = os.WriteFile(path, []byte(id), 0o600)
	return id
}

func (r *Reporter) crashFile() string {
	return filepath.Join(r.Dir, "crash-"+r.Process+".txt")
}

// CatchCrashes has the Go runtime write a crash of this process (a panic
// nobody recovers, a fatal error) to a file from now on, and sends what an
// earlier crash wrote there. Call it before the log is written to, so the
// log's last lines are still the crashed run's.
func (r *Reporter) CatchCrashes() {
	path := r.crashFile()
	pending := filepath.Join(r.Dir, "crash-"+r.Process+"-pending.txt")
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		if data, err := os.ReadFile(path); err == nil {
			crash := string(data)
			if len(crash) > 32<<10 {
				crash = crash[:32<<10]
			}
			_ = os.WriteFile(pending, []byte(crash+"\n\n---- log ----\n"+r.logTail()), 0o600)
		}
	}
	if file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
		_ = debug.SetCrashOutput(file, debug.CrashOptions{})
		_ = file.Close() // the runtime keeps its own copy
	}
	if _, err := os.Stat(pending); err == nil {
		go r.sendPending(pending)
	}
}

// SaveCrash keeps a crash this process's own runtime cannot write (a phone
// app's Kotlin or Swift side, about to end) for SendSavedCrash at the next start.
func (r *Reporter) SaveCrash(text string) {
	if len(text) > 32<<10 {
		text = text[:32<<10]
	}
	_ = os.WriteFile(filepath.Join(r.Dir, "crash-"+r.Process+"-pending.txt"), []byte(text+"\n\n---- log ----\n"+r.logTail()), 0o600)
}

// SendSavedCrash sends what SaveCrash kept at an earlier run (in the background).
func (r *Reporter) SendSavedCrash() {
	pending := filepath.Join(r.Dir, "crash-"+r.Process+"-pending.txt")
	if _, err := os.Stat(pending); err == nil {
		go r.sendPending(pending)
	}
}

// sendPending sends a crash written at an earlier run, retrying for a while
// (the computer may have just started, without a network yet); kept for the
// next start when it never gets through.
func (r *Reporter) sendPending(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	text := string(data)
	message, _, _ := strings.Cut(text, "\n")
	for attempt := 0; attempt < 6; attempt++ {
		if Off(r.Dir) {
			_ = os.Remove(path)
			return
		}
		if r.post("crash", message, text) == nil {
			_ = os.Remove(path)
			return
		}
		time.Sleep(time.Duration(attempt+1) * 30 * time.Second)
	}
}

// Error sends an error the app logged: once per message a run, a few a day.
func (r *Reporter) Error(message, line string) {
	if r == nil || Off(r.Dir) {
		return
	}
	r.mu.Lock()
	today := time.Now().UTC().Format("2006-01-02")
	if r.day != today {
		r.day, r.count, r.sent = today, 0, map[string]bool{}
	}
	if r.sent[message] || r.count >= dailyLimit {
		r.mu.Unlock()
		return
	}
	r.sent[message] = true
	r.count++
	r.mu.Unlock()
	go func() {
		_ = r.post("error", message, line+"\n\n---- log ----\n"+r.logTail())
	}()
}

// logTail is the log's last lines.
func (r *Reporter) logTail() string {
	if r.LogFile == "" {
		return ""
	}
	file, err := os.Open(r.LogFile)
	if err != nil {
		return ""
	}
	defer file.Close()
	const tail = 24 << 10
	if info, err := file.Stat(); err == nil && info.Size() > tail {
		_, _ = file.Seek(info.Size()-tail, 0)
	}
	data := make([]byte, tail)
	n, _ := file.Read(data)
	lines := strings.Split(strings.TrimRight(string(data[:n]), "\n"), "\n")
	if len(lines) > 1 && n == tail {
		lines = lines[1:] // the first is cut
	}
	if len(lines) > logLines {
		lines = lines[len(lines)-logLines:]
	}
	return strings.Join(lines, "\n")
}

func (r *Reporter) post(kind, message, detail string) error {
	origin := ""
	if r.Origin != nil {
		origin = strings.TrimRight(r.Origin(), "/")
	}
	if origin == "" {
		return errors.New("no website")
	}
	var hidden []string
	if r.Hidden != nil {
		hidden = r.Hidden()
	}
	body, _ := json.Marshal(map[string]string{
		"app": r.App, "platform": Platform(), "kind": kind, "version": r.Version, "os": osVersion(),
		"process": r.Process, "message": Scrub(message, hidden), "detail": Scrub(detail, hidden), "installId": r.installID(),
	})
	client := r.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/app-reports", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("content-type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	response.Body.Close()
	if response.StatusCode >= 500 {
		return errors.New(response.Status)
	}
	return nil // a refusal (4xx) is not tried again
}

var (
	urlPattern     = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>]+`)
	emailPattern   = regexp.MustCompile(`[\w.+-]+@[\w-]+(\.[\w-]+)+`)
	uncPattern     = regexp.MustCompile(`\\\\[^\s"'<>]+`)
	drivePattern   = regexp.MustCompile(`\b[A-Za-z]:[\\/][^\s"'<>]*`)
	homePattern    = regexp.MustCompile(`(^|[\s="'(])~?/(Users|home|private|var|tmp|Volumes|storage|data|mnt|media|sdcard|root)\b[^\s"'<>]*`)
	ipv4Pattern    = regexp.MustCompile(`\b(\d{1,3}\.){3}\d{1,3}(:\d+)?\b`)
	ipv6Pattern    = regexp.MustCompile(`(?i)\b([0-9a-f]{1,4}:){3,7}[0-9a-f]{1,4}\b|\b([0-9a-f]{1,4}:)+:([0-9a-f]{1,4}:?)*`)
	keyPattern     = regexp.MustCompile(`(?i)\b(path|paths|file|files|name|folder|folders|dir|room|share|to|from|target|device|devicename|key|secret|code|bucket|endpoint|url|user|email|address|addr|ip|remote|local|candidate)=("(?:[^"\\]|\\.)*"|\S+)`)
	randomPattern  = regexp.MustCompile(`(?i)\b[a-z0-9]{16,}\b`)
	hasDigitLetter = regexp.MustCompile(`(?i)[0-9].*[a-z]|[a-z].*[0-9]`)
)

// Scrub takes out of a report what could tell who sent it or what they keep.
func Scrub(text string, hidden []string) string {
	// Longest first, so a name inside another goes with it.
	words := append([]string(nil), hidden...)
	sort.Slice(words, func(i, j int) bool { return len(words[i]) > len(words[j]) })
	for _, word := range words {
		if len(strings.TrimSpace(word)) >= 3 {
			text = strings.ReplaceAll(text, word, "<hidden>")
		}
	}
	text = urlPattern.ReplaceAllString(text, "<url>")
	text = emailPattern.ReplaceAllString(text, "<email>")
	text = uncPattern.ReplaceAllString(text, "<path>")
	text = drivePattern.ReplaceAllString(text, "<path>")
	text = homePattern.ReplaceAllString(text, "$1<path>")
	text = ipv4Pattern.ReplaceAllString(text, "<ip>")
	text = ipv6Pattern.ReplaceAllString(text, "<ip>")
	text = keyPattern.ReplaceAllString(text, "$1=<hidden>")
	text = randomPattern.ReplaceAllStringFunc(text, func(word string) string {
		if hasDigitLetter.MatchString(word) {
			return "<id>"
		}
		return word
	})
	return text
}
