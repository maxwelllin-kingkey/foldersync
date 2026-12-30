package lang

import (
	"os/exec"
	"strings"
)

// systemLanguages are the Mac's preferred languages, best first.
func systemLanguages() string {
	out, err := exec.Command("defaults", "read", "-g", "AppleLanguages").Output()
	if err != nil {
		return ""
	}
	return plistWords(string(out))
}

// plistWords turns `( "zh-Hant-TW", en )` into "zh-Hant-TW,en".
func plistWords(list string) string {
	return strings.NewReplacer("(", "", ")", "", `"`, "", "\n", "", " ", "").Replace(list)
}
