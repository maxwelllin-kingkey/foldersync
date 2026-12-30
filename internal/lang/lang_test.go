package lang

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Every language has English's texts, each with the same places.
func TestTablesMatch(t *testing.T) {
	english := load("en").texts
	places := regexp.MustCompile(`\{\d\}`)
	names, _ := fs.Glob(files, "strings/*.json")
	if len(names) < 12 {
		t.Fatalf("only %d languages", len(names))
	}
	for _, name := range names {
		data, _ := files.ReadFile(name)
		var texts map[string]string
		if err := json.Unmarshal(data, &texts); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for key, reference := range english {
			text, ok := texts[key]
			if !ok || strings.TrimSpace(text) == "" {
				t.Errorf("%s: no %s", name, key)
				continue
			}
			want, have := places.FindAllString(reference, -1), places.FindAllString(text, -1)
			sort.Strings(want)
			sort.Strings(have)
			if strings.Join(want, "") != strings.Join(have, "") {
				t.Errorf("%s: %s has %v, English %v", name, key, have, want)
			}
			if strings.Count(text, "\n") != strings.Count(reference, "\n") {
				t.Errorf("%s: %s has other line breaks than English", name, key)
			}
		}
		for key := range texts {
			if _, ok := english[key]; !ok {
				t.Errorf("%s: %s is not in English", name, key)
			}
		}
	}
}

// The program's code and page name only texts that exist, every text is
// used, and no Chinese is left in what they show.
func TestTextsUsed(t *testing.T) {
	english := load("en").texts
	used := map[string]bool{}
	word := regexp.MustCompile(`"([a-z]+[a-z0-9_]*)"`)
	calls := regexp.MustCompile(`(?:lang\.T|lang\.Error|words\.T|\bt)\("([a-z0-9_]+)"|data-(?:t|hint|label|alt)="([a-z0-9_]+)"`)
	chinese := regexp.MustCompile(`\p{Han}`)
	for _, root := range []string{"../../cmd", "../app", "../ui", "../win"} {
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || strings.HasSuffix(path, "_test.go") || !strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".html") {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, match := range word.FindAllStringSubmatch(string(data), -1) {
				used[match[1]] = true
			}
			for _, match := range calls.FindAllStringSubmatch(string(data), -1) {
				if key := match[1] + match[2]; english[key] == "" {
					t.Errorf("%s: no text %q", path, key)
				}
			}
			for number, line := range strings.Split(string(data), "\n") {
				if chinese.MatchString(line) && !strings.HasPrefix(strings.TrimSpace(line), "//") {
					t.Errorf("%s:%d: text outside the tables: %s", path, number+1, strings.TrimSpace(line))
				}
			}
			return nil
		})
	}
	for key := range english {
		if !used[key] {
			t.Errorf("%s is not used", key)
		}
	}
}

func TestLanguageChosen(t *testing.T) {
	for preferred, want := range map[string]string{
		"zh-TW,zh;q=0.9,en;q=0.8": "zh-Hant", "zh-Hant-HK": "zh-Hant", "zh-CN": "zh-Hans", "zh": "zh-Hans", "zh_TW.UTF-8": "zh-Hant",
		"pt-PT": "pt-BR", "in-ID": "id", "xx,ja-JP": "ja", "xx": "en", "": "en", "C": "en", "C.UTF-8": "en", "fr-CA,en": "fr", "de_AT@euro": "de",
		"../en": "en", "en-GB,de": "en",
	} {
		if got := For(preferred).Name; got != want {
			t.Errorf("%q: %s, want %s", preferred, got, want)
		}
	}
}

// A message is put into words where it is shown, an error inside it too.
func TestMessage(t *testing.T) {
	defer Set("en")
	Set("en")
	inner := errors.New("disk full")
	err := Error("err_storage", Error("err_cannot_create", inner))
	if got := err.Error(); got != "This storage can't be used: Couldn't create a folder here: disk full" {
		t.Error(got)
	}
	if got := For("zh-TW").Say(err); got != "無法使用這個儲存空間：無法在這裡建立資料夾：disk full" {
		t.Error(got)
	}
	if !errors.Is(err, inner) {
		t.Error("the cause is lost")
	}
	data, _ := json.Marshal(&Message{Key: "err_not_moved", Values: []any{"A{1}", inner}})
	var back Message
	if json.Unmarshal(data, &back) != nil || back.Error() != "\"A{1}\" couldn't be moved. It stays where it was and keeps syncing: disk full" {
		t.Errorf("%s → %s", data, back.Error())
	}
	if strings.ContainsAny(string(For("en").JSON()), "<>&") {
		t.Error("the page's table is not safe inside a script")
	}
}
