package foldersync

import (
	"embed"
	"encoding/json"
	"strings"
	"sync"

	"streaming-cdn-sync/internal/lang"
)

// The apps' text in every language (strings/<language>.json); the sync
// makes a few messages itself (a room code not right, …), in the language
// the app shows.
//
//go:embed strings/*.json
var stringTables embed.FS

var (
	languageMu sync.RWMutex
	// The chosen table, and English for a text it lacks. Until the app
	// says, Traditional Chinese (the language the sync spoke first).
	chosenTable, englishTable map[string]string
	chosenLanguage            = "zh-Hant"
)

func table(language string) map[string]string {
	data, err := stringTables.ReadFile("strings/" + language + ".json")
	if err != nil {
		return nil
	}
	var texts map[string]string
	if json.Unmarshal(data, &texts) != nil {
		return nil
	}
	return texts
}

// SetLanguage chooses the language of the sync's messages: the phone's
// preferred languages (BCP 47, best first, comma-separated), as the app's
// own text was chosen. English if none is here.
func SetLanguage(preferred string) {
	language := "en"
	for _, tag := range strings.Split(preferred, ",") {
		if found := tableFor(strings.TrimSpace(tag)); found != "" {
			language = found
			break
		}
	}
	languageMu.Lock()
	defer languageMu.Unlock()
	chosenLanguage, chosenTable = language, nil
	lang.Set(preferred) // the shared settings actions' messages
}

// tableFor names the table for a language tag ("" if none): its own, else
// its language's (Chinese by script, Portuguese Brazil's unless Portugal's).
func tableFor(tag string) string {
	parts := strings.Split(strings.ReplaceAll(tag, "_", "-"), "-")
	base := strings.ToLower(parts[0])
	rest := map[string]bool{}
	for _, part := range parts[1:] {
		rest[strings.ToUpper(part)] = true
	}
	switch base {
	case "":
		return ""
	case "zh":
		if rest["HANT"] || (!rest["HANS"] && (rest["TW"] || rest["HK"] || rest["MO"])) {
			return "zh-Hant"
		}
		return "zh-Hans"
	case "pt":
		if rest["PT"] {
			return "pt-PT"
		}
		return "pt-BR"
	case "no", "nn":
		base = "nb"
	case "iw":
		base = "he"
	case "in":
		base = "id"
	}
	if _, err := stringTables.Open("strings/" + base + ".json"); err != nil {
		return ""
	}
	return base
}

// text is a message in the chosen language, its places ("{0}") filled.
func text(name string, values ...string) string {
	languageMu.Lock()
	if chosenTable == nil {
		chosenTable = table(chosenLanguage)
	}
	if englishTable == nil {
		englishTable = table("en")
	}
	message, ok := chosenTable[name]
	if !ok {
		message = englishTable[name]
	}
	languageMu.Unlock()
	for i, value := range values {
		message = strings.ReplaceAll(message, "{"+string(rune('0'+i))+"}", value)
	}
	return message
}
