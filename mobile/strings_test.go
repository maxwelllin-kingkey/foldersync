package foldersync

import (
	"encoding/json"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Every language's table has English's texts, each with the same places;
// the apps' files made from them are up to date (strings/generate.py).
func TestStringTablesMatch(t *testing.T) {
	english := table("en")
	if len(english) == 0 {
		t.Fatal("no English table")
	}
	places := regexp.MustCompile(`\{\d\}`)
	names, _ := fs.Glob(stringTables, "strings/*.json")
	if len(names) < 30 {
		t.Fatalf("only %d languages", len(names))
	}
	for _, name := range names {
		data, _ := stringTables.ReadFile(name)
		var texts map[string]string
		if err := json.Unmarshal(data, &texts); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for key, reference := range english {
			got, ok := texts[key]
			if !ok || strings.TrimSpace(got) == "" {
				t.Errorf("%s: no %s", name, key)
				continue
			}
			want, have := places.FindAllString(reference, -1), places.FindAllString(got, -1)
			sort.Strings(want)
			sort.Strings(have)
			if strings.Join(want, "") != strings.Join(have, "") {
				t.Errorf("%s: %s has %v, English %v", name, key, have, want)
			}
		}
		for key := range texts {
			if _, ok := english[key]; !ok {
				t.Errorf("%s: %s is not in English's table", name, key)
			}
		}
	}
}

func TestLanguageChosen(t *testing.T) {
	defer SetLanguage("zh-Hant")
	for preferred, want := range map[string]string{
		"zh-TW": "zh-Hant", "zh-Hant-HK": "zh-Hant", "zh-CN": "zh-Hans", "zh": "zh-Hans",
		"pt-PT": "pt-PT", "pt": "pt-BR", "nb-NO": "nb", "iw": "he", "in-ID": "id",
		"xx,ja-JP": "ja", "xx": "en", "": "en", "fr-CA,en": "fr",
	} {
		SetLanguage(preferred)
		if chosenLanguage != want {
			t.Errorf("%q: %s, want %s", preferred, chosenLanguage, want)
		}
	}
	SetLanguage("ja")
	if got := text("go_device_name"); got == table("en")["go_device_name"] || got == "" {
		t.Errorf("Japanese message: %q", got)
	}
}
