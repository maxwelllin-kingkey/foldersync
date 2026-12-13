"""The phone apps' text in every language, from one table per language.

strings/<language>.json holds each piece of text by name; "{0}", "{1}"
are the places filled in order. This writes the Android resources and the
iOS string tables from them (both are checked in, so the apps build without
running this):

    py strings/generate.py

en.json is the default (a phone in a language not here sees English) and
the reference: every other table has the same names. The sync (Go) reads
the tables itself (strings.go) for the few messages it makes.
"""

import json
import pathlib
import re
import sys

HERE = pathlib.Path(__file__).resolve().parent
MOBILE = HERE.parent
ANDROID_RES = MOBILE / "android" / "app" / "src" / "main" / "res"
IOS_APP = MOBILE / "ios" / "FolderSync"

# Each table: its Android resource folder and iOS .lproj.
LANGUAGES = {
    "en": ("values", "en"),
    "zh-Hant": ("values-b+zh+Hant", "zh-Hant"),
    "zh-Hans": ("values-b+zh+Hans", "zh-Hans"),
    "ja": ("values-ja", "ja"),
    "ko": ("values-ko", "ko"),
    "es": ("values-es", "es"),
    "fr": ("values-fr", "fr"),
    "de": ("values-de", "de"),
    "it": ("values-it", "it"),
    "pt-BR": ("values-pt-rBR", "pt-BR"),
    "pt-PT": ("values-pt", "pt-PT"),
    "ru": ("values-ru", "ru"),
    "uk": ("values-uk", "uk"),
    "pl": ("values-pl", "pl"),
    "nl": ("values-nl", "nl"),
    "sv": ("values-sv", "sv"),
    "da": ("values-da", "da"),
    "nb": ("values-nb", "nb"),
    "fi": ("values-fi", "fi"),
    "tr": ("values-tr", "tr"),
    "ar": ("values-ar", "ar"),
    "he": ("values-iw", "he"),
    "hi": ("values-hi", "hi"),
    "th": ("values-th", "th"),
    "vi": ("values-vi", "vi"),
    "id": ("values-in", "id"),
    "ms": ("values-ms", "ms"),
    "cs": ("values-cs", "cs"),
    "el": ("values-el", "el"),
    "hu": ("values-hu", "hu"),
    "ro": ("values-ro", "ro"),
    "sk": ("values-sk", "sk"),
    "hr": ("values-hr", "hr"),
    "ca": ("values-ca", "ca"),
}

# iOS's own lists: Info.plist's prompts, and the Shortcuts phrases (whose
# names are the English phrases in Backup.swift).
INFO_PLIST = {"NSCameraUsageDescription": "plist_camera", "NSPhotoLibraryUsageDescription": "plist_photos"}
SHORTCUTS = ("shortcut_1", "shortcut_2")
PLACE = re.compile(r"\{(\d)\}")


def load(language):
    return json.loads((HERE / f"{language}.json").read_text(encoding="utf-8"))


def check(tables):
    """Every table has English's names, and each text the same places."""
    problems = []
    reference = tables["en"]
    for language, table in tables.items():
        for name in reference:
            if name not in table:
                problems.append(f"{language}: no {name}")
            elif sorted(PLACE.findall(table[name])) != sorted(PLACE.findall(reference[name])):
                problems.append(f"{language}: {name} has other places than English's")
        for name in table:
            if name not in reference:
                problems.append(f"{language}: {name} is not in en.json")
    return problems


def android(text):
    places = bool(PLACE.search(text))
    if places:
        text = text.replace("%", "%%")
    text = (text.replace("\\", "\\\\").replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")
            .replace("'", "\\'").replace('"', '\\"').replace("\n", "\\n"))
    if text[:1] in ("@", "?"):
        text = "\\" + text
    return PLACE.sub(lambda m: f"%{int(m.group(1)) + 1}$s", text)


def ios(text, formatted=True):
    if formatted and PLACE.search(text):
        text = text.replace("%", "%%")
        text = PLACE.sub(lambda m: f"%{int(m.group(1)) + 1}$@", text)
    return text.replace("\\", "\\\\").replace('"', '\\"').replace("\n", "\\n")


def write(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    data = text.encode("utf-8")
    if not path.exists() or path.read_bytes() != data:
        path.write_bytes(data)


def main():
    tables = {language: load(language) for language in LANGUAGES}
    problems = check(tables)
    if problems:
        sys.exit("\n".join(problems))
    english = tables["en"]
    header = "Made by strings/generate.py from strings/{}.json: change that, not this."
    for language, (values, lproj) in LANGUAGES.items():
        table = tables[language]
        lines = ['<?xml version="1.0" encoding="utf-8"?>', f"<!-- {header.format(language)} -->", "<resources>"]
        if values == "values":
            lines.append('  <string name="app_name" translatable="false">FolderSync</string>')
        for name in english:
            if name.startswith(("plist_", "shortcut_", "go_")):
                continue
            lines.append(f'  <string name="{name}">{android(table[name])}</string>')
        lines.append("</resources>")
        write(ANDROID_RES / values / "strings.xml", "\n".join(lines) + "\n")

        def strings(pairs):
            return f"/* {header.format(language)} */\n" + "".join(f'"{ios(k, False)}" = "{v}";\n' for k, v in pairs)

        write(IOS_APP / f"{lproj}.lproj" / "Localizable.strings", strings(
            (name, ios(table[name])) for name in english if not name.startswith(("plist_", "shortcut_", "go_"))))
        write(IOS_APP / f"{lproj}.lproj" / "InfoPlist.strings", strings(
            (key, ios(table[name], False)) for key, name in INFO_PLIST.items()))
        write(IOS_APP / f"{lproj}.lproj" / "AppShortcuts.strings", strings(
            (english[name], ios(table[name], False)) for name in SHORTCUTS))

    # Android 13's per-app language setting lists these.
    locales = "".join(f'  <locale android:name="{language}" />\n' for language in LANGUAGES)
    write(ANDROID_RES / "xml" / "locales_config.xml",
          '<?xml version="1.0" encoding="utf-8"?>\n<locale-config xmlns:android="http://schemas.android.com/apk/res/android">\n'
          + locales + "</locale-config>\n")
    print(f"{len(LANGUAGES)} languages, {len(english)} texts")


if __name__ == "__main__":
    main()
