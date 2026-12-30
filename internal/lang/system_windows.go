package lang

import (
	"strings"

	"golang.org/x/sys/windows"
)

// systemLanguages are Windows' display languages, best first.
func systemLanguages() string {
	const byName = 0x8 // MUI_LANGUAGE_NAME
	languages, err := windows.GetUserPreferredUILanguages(byName)
	if err != nil {
		return ""
	}
	return strings.Join(languages, ",")
}
