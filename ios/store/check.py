#!/usr/bin/env python3
"""Check the App Store listing sources under store/source/<locale>/.

Standard library only. Run from anywhere, inside a venv:

    python3 -m venv /tmp/store-venv && /tmp/store-venv/bin/python check.py

Options:
    --require-all   fail when a locale of the app has no source directory yet
    --dir PATH      the store folder (default: the folder of this script)

Exit status 0 when every check passes, 1 otherwise.
"""

import argparse
import json
import re
import sys
import unicodedata
from pathlib import Path

# The app's own language codes (ios/README.md "Languages"); a source directory must be one of them.
LOCALES = [
    "en", "ru", "uk", "de", "pl", "es", "fr", "it", "pt-BR", "nl", "tr", "ar", "zh-Hans", "zh-Hant",
]

# Apple's limits (App Store Connect Help, "Platform version information"; guideline 2.3.7 for the name).
LIMITS = {"name": 30, "subtitle": 30, "promotionalText": 170}
KEYWORDS_MAX_BYTES = 100
DESCRIPTION_MAX_CHARS = 4000
REVIEW_NOTES_MAX_BYTES = 4000
REQUIRED_FIELDS = ["name", "subtitle", "promotionalText", "keywords"]

# Trademarks that must never appear in the name, the subtitle or the keywords (guideline 2.3.7).
# They may appear in the description, as plain compatibility statements plus the disclaimer.
BANNED = [
    "chatgpt", "openai", "gpt", "claude", "anthropic", "apple", "applewatch", "iphone", "ipad", "siri",
    "telegram", "whatsapp", "monobank", "google", "gemini", "copilot", "alexa",
]

# Hygiene of the public repo: hosts the store texts may name, and strings they must never hold.
ALLOWED_HOSTS = {"familyhub.devxpro.net", "push.devxpro.net", "github.com"}
# The private server's name is split so that this file does not itself hold it.
FORBIDDEN_SUBSTRINGS = ["/Users/", "job" + "by", "Co-Authored"]
# The docs (*.md) may also link Apple's own pages, and one news source, as sources.
DOC_HOSTS = {"developer.apple.com", "www.apple.com", "appstoreconnect.apple.com", "appleinsider.com"}
PLACEHOLDERS_ALLOWED = {"{{DEMO_HUB_URL}}", "{{REVIEW_LINKS}}"}
# What the placeholders become in App Store Connect, at their longest: a hub address of 40 characters, and 5 one-time
# links (that address, "/join#t=" and a 43-character token), one per line.
_HUB_URL = "https://" + "h" * 32
PLACEHOLDER_FILLED = {
    "{{DEMO_HUB_URL}}": _HUB_URL,
    "{{REVIEW_LINKS}}": "\n".join([_HUB_URL + "/join#t=" + "t" * 43] * 5),
}

CYRILLIC = re.compile(r"[\u0400-\u04ff]")
CJK = re.compile(r"[\u3040-\u30ff\u3400-\u9fff\uac00-\ud7af]")
WORD = re.compile(r"[^\W\d_]+(?:['\u2019][^\W\d_]+)?", re.UNICODE)


def words(text):
    return [w.casefold() for w in WORD.findall(text)]


def stem(word):
    """A crude plural/possessive stem: Apple treats singular and plural as one keyword."""
    word = word.replace("\u2019", "'")
    if word.endswith("'s"):
        word = word[:-2]
    if len(word) > 3 and word.endswith("ies"):
        return word[:-3] + "y"
    if len(word) > 3 and word.endswith("s") and not word.endswith("ss"):
        return word[:-1]
    return word


def check_fields(locale, fields, errors):
    def err(msg):
        errors.append(f"{locale}/fields.json: {msg}")

    for key in REQUIRED_FIELDS:
        value = fields.get(key)
        if not isinstance(value, str) or not value.strip():
            err(f"missing or empty field '{key}'")
    extra = set(fields) - set(REQUIRED_FIELDS)
    if extra:
        err(f"unknown fields {sorted(extra)}")
    if any(not isinstance(fields.get(k), str) for k in REQUIRED_FIELDS):
        return

    for key, limit in LIMITS.items():
        value = fields[key]
        if len(value) > limit:
            err(f"{key} is {len(value)} characters, the limit is {limit}")
        if value != value.strip():
            err(f"{key} has leading or trailing whitespace")
        if "\n" in value:
            err(f"{key} has a line break")

    keywords = fields["keywords"]
    size = len(keywords.encode("utf-8"))
    if size > KEYWORDS_MAX_BYTES:
        err(f"keywords are {size} bytes, the limit is {KEYWORDS_MAX_BYTES}")
    if re.search(r"\s", keywords):
        err("keywords contain whitespace (no spaces after commas)")
    if keywords.startswith(",") or keywords.endswith(",") or ",," in keywords:
        err("keywords have an empty entry")

    entries = [k for k in keywords.replace("\uff0c", ",").split(",") if k]
    seen = {}
    taken = set()
    for part in (fields["name"], fields["subtitle"]):
        for w in words(part):
            taken.add(w)
            taken.add(stem(w))
    listing = unicodedata.normalize("NFKC", f"{fields['name']} {fields['subtitle']}").casefold()

    for entry in entries:
        folded = entry.casefold()
        key = stem(folded)
        if key in seen:
            err(f"keyword '{entry}' repeats '{seen[key]}' (a plural counts as a repeat)")
        seen[key] = entry
        has_cjk = bool(CJK.search(entry))
        if len(entry) < (2 if has_cjk else 3):
            err(f"keyword '{entry}' is too short")
        if folded in taken or key in taken:
            err(f"keyword '{entry}' is already a word of the name or the subtitle")
        elif has_cjk and folded in listing:
            err(f"keyword '{entry}' already appears in the name or the subtitle")
        for banned in BANNED:
            if banned in folded.replace(" ", ""):
                err(f"keyword '{entry}' holds the trademark '{banned}'")

    for key in ("name", "subtitle"):
        flat = fields[key].casefold().replace(" ", "")
        for banned in BANNED:
            if banned in flat:
                err(f"{key} holds the trademark '{banned}'")

    for key, value in fields.items():
        if "{{" in value:
            err(f"{key} holds a placeholder")
        if locale == "en" and CYRILLIC.search(value):
            err(f"{key} holds Cyrillic")


def check_description(locale, text, errors):
    def err(msg):
        errors.append(f"{locale}/description.txt: {msg}")

    if not text.strip():
        err("is empty")
        return
    if len(text) > DESCRIPTION_MAX_CHARS:
        err(f"is {len(text)} characters, the limit is {DESCRIPTION_MAX_CHARS}")
    if re.search(r"<[a-zA-Z/][^>]*>", text):
        err("looks like it holds HTML; the description is plain text")
    if "\t" in text:
        err("holds a tab")
    if "{{" in text:
        err("holds a placeholder")
    if re.search(r"[ ]+\n", text):
        err("has trailing spaces at the end of a line")
    if "\n\n\n" in text:
        err("has two blank lines in a row")
    if locale == "en":
        if CYRILLIC.search(text):
            err("holds Cyrillic")
        last = text.strip().split("\n\n")[-1].casefold()
        for need in ("trademark", "affiliated"):
            if need not in last:
                err(f"the last paragraph must be the disclaimer (missing '{need}')")


def check_hygiene(root, errors):
    """The store folder is public: no local paths, no private hosts, no placeholders that were filled."""
    for path in sorted(root.rglob("*")):
        if not path.is_file() or path.suffix == ".pyc" or "__pycache__" in path.parts:
            continue
        rel = path.relative_to(root)
        text = path.read_text(encoding="utf-8")
        for bad in FORBIDDEN_SUBSTRINGS:
            if bad in text and rel.name != "check.py":
                errors.append(f"{rel}: holds '{bad}'")
        for host in re.findall(r"https?://([A-Za-z0-9.-]+)", text):
            host = host.lower()
            allowed = ALLOWED_HOSTS | (DOC_HOSTS if path.suffix == ".md" else set())
            if host not in allowed and rel.name != "check.py":
                errors.append(f"{rel}: names the host '{host}', which is not an allowed public host")
        if rel.parts[0] == "source" and "{{" in text:
            errors.append(f"{rel}: holds a placeholder (placeholders belong to review-notes.txt only)")
        if rel.name == "review-notes.txt":
            for ph in re.findall(r"\{\{[^}]*\}\}", text):
                if ph not in PLACEHOLDERS_ALLOWED:
                    errors.append(f"{rel}: unknown placeholder {ph}")
            # The limit is on what App Store Connect holds, with the placeholders filled in.
            filled = text
            for ph, value in PLACEHOLDER_FILLED.items():
                filled = filled.replace(ph, value)
            if len(filled.encode("utf-8")) > REVIEW_NOTES_MAX_BYTES:
                errors.append(f"{rel}: is {len(filled.encode('utf-8'))} bytes with the placeholders filled in, "
                              f"the limit is {REVIEW_NOTES_MAX_BYTES}")


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--require-all", action="store_true", help="fail on a locale with no source directory")
    parser.add_argument("--dir", default=str(Path(__file__).resolve().parent), help="the store folder")
    args = parser.parse_args()

    root = Path(args.dir)
    source = root / "source"
    errors = []
    checked = []

    if not source.is_dir():
        print(f"no source folder at {source}", file=sys.stderr)
        return 1

    for entry in sorted(p for p in source.iterdir() if p.is_dir()):
        locale = entry.name
        if locale not in LOCALES:
            errors.append(f"{locale}: not one of the app's languages {LOCALES}")
            continue
        fields_path = entry / "fields.json"
        desc_path = entry / "description.txt"
        for p in (fields_path, desc_path):
            if not p.is_file():
                errors.append(f"{locale}/{p.name}: missing")
        if fields_path.is_file():
            try:
                fields = json.loads(fields_path.read_text(encoding="utf-8"))
            except json.JSONDecodeError as exc:
                errors.append(f"{locale}/fields.json: invalid JSON ({exc})")
            else:
                if isinstance(fields, dict):
                    check_fields(locale, fields, errors)
                else:
                    errors.append(f"{locale}/fields.json: must be an object")
        if desc_path.is_file():
            check_description(locale, desc_path.read_text(encoding="utf-8"), errors)
        checked.append(locale)

    missing = [loc for loc in LOCALES if loc not in checked]
    if missing:
        note = f"locales without a source yet: {', '.join(missing)}"
        if args.require_all:
            errors.append(note)
        else:
            print(f"note: {note}")

    check_hygiene(root, errors)

    if errors:
        print(f"FAILED, {len(errors)} problem(s):")
        for e in errors:
            print(f"  - {e}")
        return 1
    print(f"ok: {len(checked)} locale(s) checked ({', '.join(checked)})")
    return 0


if __name__ == "__main__":
    sys.exit(main())
