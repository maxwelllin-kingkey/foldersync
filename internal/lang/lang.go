// Package lang is the desktop program's text in every language
// (strings/<language>.json): the settings page takes the browser's
// language, everything else the system's. English where a language is
// missing here.
//
// (The phone apps have their own tables, mobile/strings.)
package lang

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

//go:embed strings/*.json
var files embed.FS

// Table is one language's texts.
type Table struct {
	// Name is the language tag ("en", "zh-Hant", "pt-BR"…).
	Name  string
	texts map[string]string
}

var (
	mu      sync.Mutex
	loaded  = map[string]*Table{}
	current *Table
)

func load(name string) *Table {
	mu.Lock()
	defer mu.Unlock()
	if table, ok := loaded[name]; ok {
		return table
	}
	data, err := files.ReadFile("strings/" + name + ".json")
	if err != nil {
		return nil
	}
	table := &Table{Name: name}
	if json.Unmarshal(data, &table.texts) != nil {
		return nil
	}
	loaded[name] = table
	return table
}

// For is the table for the preferred languages, best first, separated by
// commas (BCP 47 tags, a browser's Accept-Language, or a system's
// "zh_TW.UTF-8").
func For(preferred string) *Table {
	for _, tag := range strings.Split(preferred, ",") {
		tag, _, _ = strings.Cut(tag, ";") // a browser's ";q=0.8": browsers list the best first
		if table := load(tableName(strings.TrimSpace(tag))); table != nil {
			return table
		}
	}
	return load("en")
}

// tableName is the table a language tag asks for (it may not exist).
func tableName(tag string) string {
	tag, _, _ = strings.Cut(tag, ".")
	tag, _, _ = strings.Cut(tag, "@")
	parts := strings.Split(strings.ReplaceAll(tag, "_", "-"), "-")
	rest := map[string]bool{}
	for _, part := range parts[1:] {
		rest[strings.ToUpper(part)] = true
	}
	switch base := strings.ToLower(parts[0]); base {
	case "zh":
		if rest["HANT"] || !rest["HANS"] && (rest["TW"] || rest["HK"] || rest["MO"]) {
			return "zh-Hant"
		}
		return "zh-Hans"
	case "pt":
		return "pt-BR"
	case "in":
		return "id"
	default:
		return base
	}
}

// Current is the program's language: the system's (FOLDERSYNC_LANGUAGE says otherwise).
func Current() *Table {
	mu.Lock()
	table := current
	mu.Unlock()
	if table != nil {
		return table
	}
	preferred := os.Getenv("FOLDERSYNC_LANGUAGE")
	if preferred == "" {
		preferred = systemLanguages()
	}
	return Set(preferred)
}

// Set chooses the program's language (the languages as For takes them).
func Set(preferred string) *Table {
	table := For(preferred)
	mu.Lock()
	current = table
	mu.Unlock()
	return table
}

// T is a text in the program's language, its places ("{0}") filled.
func T(key string, values ...any) string { return Current().T(key, values...) }

// T is a text of this table (English where it lacks one), its places filled.
func (t *Table) T(key string, values ...any) string {
	text, ok := t.texts[key]
	if !ok {
		if text, ok = load("en").texts[key]; !ok {
			text = key // "{0}": the value alone
		}
	}
	if len(values) == 0 {
		return text
	}
	pairs := make([]string, 0, 2*len(values))
	for index, value := range values {
		filled := ""
		if err, ok := value.(error); ok {
			filled = t.Say(err)
		} else {
			filled = fmt.Sprint(value)
		}
		pairs = append(pairs, fmt.Sprintf("{%d}", index), filled)
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// JSON is every text of the table (English where it lacks one), for the settings page.
func (t *Table) JSON() []byte {
	texts := map[string]string{}
	for key, text := range load("en").texts {
		texts[key] = text
	}
	for key, text := range t.texts {
		texts[key] = text
	}
	data, _ := json.Marshal(texts) // escapes <, > and &: safe inside a <script>
	return data
}

// Message is an error to show: a text and what fills its places, put into
// words where it is shown (the background program does not know the language
// of the browser or window that will).
type Message struct {
	Key    string `json:"key"`
	Values []any  `json:"values,omitempty"`
}

// Error is an error that says a text.
func Error(key string, values ...any) error { return &Message{Key: key, Values: values} }

// Error is the message in the program's language.
func (m *Message) Error() string { return Current().T(m.Key, m.Values...) }

// Unwrap is the error among the values, if any (errors.Is sees through a message).
func (m *Message) Unwrap() error {
	for _, value := range m.Values {
		if err, ok := value.(error); ok {
			return err
		}
	}
	return nil
}

// MarshalJSON keeps the values as text (an error among them in the program's language).
func (m *Message) MarshalJSON() ([]byte, error) {
	values := make([]string, len(m.Values))
	for index, value := range m.Values {
		values[index] = fmt.Sprint(value)
	}
	return json.Marshal(struct {
		Key    string   `json:"key"`
		Values []string `json:"values,omitempty"`
	}{m.Key, values})
}

// Say is an error in this language (an error that is no Message as it is).
func (t *Table) Say(err error) string {
	if err == nil {
		return ""
	}
	var message *Message
	if errors.As(err, &message) {
		return t.T(message.Key, message.Values...)
	}
	return err.Error()
}

// ResetTime is when the relay's daily allowance starts again (midnight UTC), on this computer's clock.
func ResetTime() string {
	return time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour).Local().Format("15:04")
}

// Names are the languages there are.
func Names() []string {
	entries, _ := files.ReadDir("strings")
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, strings.TrimSuffix(entry.Name(), ".json"))
	}
	return names
}
