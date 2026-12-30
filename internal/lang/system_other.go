//go:build !windows && !darwin

package lang

import (
	"os"
	"strings"
)

// systemLanguages are the desktop's languages, best first (gettext's order).
func systemLanguages() string {
	locale := ""
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if locale = os.Getenv(name); locale != "" {
			break
		}
	}
	// LANGUAGE is a list; a C locale switches translation off.
	if list := os.Getenv("LANGUAGE"); list != "" && locale != "" && locale != "C" && locale != "POSIX" && !strings.HasPrefix(locale, "C.") {
		return strings.ReplaceAll(list, ":", ",") + "," + locale
	}
	return locale
}
