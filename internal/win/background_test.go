//go:build windows

package win

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

// The startup task's definition is one Task Scheduler takes. Registering
// the real one (S4U) needs an administrator; the same definition with an
// interactive logon can be registered by its user, which checks the rest.
func TestStartupTaskDefinition(t *testing.T) {
	sid, err := CurrentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	definition := taskXML("FolderSync test & check <only>", sid, `C:\Program Files\Fold"er\FolderSync.exe`)
	if !strings.Contains(definition, "<LogonType>S4U</LogonType>") || !strings.Contains(definition, "&amp; check &lt;only&gt;") || !strings.Contains(definition, "Fold&quot;er") {
		t.Fatal("the definition is not escaped or not S4U")
	}
	encoded := utf16.Encode([]rune(definition))
	data := make([]byte, 2+len(encoded)*2)
	data[0], data[1] = 0xFF, 0xFE
	for index, unit := range encoded {
		binary.LittleEndian.PutUint16(data[2+index*2:], unit)
	}
	file := filepath.Join(t.TempDir(), "task.xml")
	_ = os.WriteFile(file, data, 0o600)
	// Task Scheduler's own parser (setting a new task's XML checks it against
	// the schema, without registering anything or needing an administrator).
	script := "$s = New-Object -ComObject Schedule.Service; $s.Connect(); $d = $s.NewTask(0); " +
		"$d.XmlText = [IO.File]::ReadAllText('" + file + "'); " +
		"'ok ' + $d.Principal.LogonType + ' ' + $d.Triggers.Count + ' ' + $d.Settings.ExecutionTimeLimit + ' ' + $d.Settings.RestartCount + ' ' + $d.Actions.Item(1).Arguments"
	output, err := exec.Command("powershell.exe", "-NoProfile", "-Command", script).CombinedOutput()
	if err != nil {
		t.Fatalf("Task Scheduler refused the definition: %v %s", err, output)
	}
	// TASK_LOGON_S4U is 2.
	if got := strings.TrimSpace(string(output)); got != "ok 2 2 PT0S 999 --service" {
		t.Fatalf("Task Scheduler read it as %q", got)
	}
}

func decodeUTF16(data []byte) string {
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xFE {
		return ""
	}
	units := make([]uint16, (len(data)-2)/2)
	for index := range units {
		units[index] = binary.LittleEndian.Uint16(data[2+index*2:])
	}
	return string(utf16.Decode(units))
}
