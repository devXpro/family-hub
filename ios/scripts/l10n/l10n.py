#!/usr/bin/env python3
"""The translation pipeline of the app's string tables (see README.md "Strings" and translator-instructions.md).

    l10n.py prep              write build/l10n-work/source.json from every FamilyHub/Resources/*.xcstrings
    l10n.py check <code>      validate build/l10n-work/<code>.json (and <code>.N.json parts) against source.json
    l10n.py merge [--partial] write every language file found into the tables, formatted as Xcode writes them

Standard library only. Run it from a venv: `python3 -m venv build/l10n-venv`, then `build/l10n-venv/bin/python3
scripts/l10n/l10n.py prep` (any path of the repository works; the tool finds `ios/` from its own location).
English and Russian are written by hand: they are never touched by merge. A new table needs no change here.
"""
import json
import re
import sys
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import xcformat  # noqa: E402

IOS = Path(__file__).resolve().parents[2]
RESOURCES = IOS / "FamilyHub" / "Resources"
WORK = IOS / "build" / "l10n-work"
SOURCE = WORK / "source.json"
SWIFT_DIRS = [IOS / "FamilyHub", IOS / "FamilyHubWatch", IOS / "Shared", IOS / "HubKit" / "Sources"]

LANGUAGES = ["uk", "de", "pl", "es", "fr", "it", "pt-BR", "nl", "tr", "ar", "zh-Hans", "zh-Hant"]

# The CLDR plural categories of each language: the same as FamilyHubTests/Support/CatalogueCheck.swift.
CATEGORIES = {
    "uk": ["one", "few", "many", "other"], "pl": ["one", "few", "many", "other"],
    "ar": ["zero", "one", "two", "few", "many", "other"],
    "de": ["one", "other"], "nl": ["one", "other"], "tr": ["one", "other"],
    "es": ["one", "many", "other"], "fr": ["one", "many", "other"], "it": ["one", "many", "other"],
    "pt-BR": ["one", "many", "other"], "zh-Hans": ["other"], "zh-Hant": ["other"],
}

# Never translated. A token is kept where the source has it, in Latin letters, whatever grammar attaches to it.
KEEP = ["Family Hub AI", "Family Hub", "ChatGPT", "Claude", "Face ID", "Touch ID"]
# Where iOS itself writes a native term, the iOS term wins (l10n/apple-terms.md): Simplified Chinese says 面容ID, 触控ID.
EXEMPT = {"zh-Hans": {"Face ID", "Touch ID"}}

# Apple's passkey terms (l10n/apple-terms.md), singular and plural. A missing one is a warning: grammar inflects them.
PASSKEY = {
    "uk": ("ключ допуску", "ключі допуску"), "pl": ("klucz", "klucze"), "de": ("Passkey", "Passkeys"),
    "nl": ("passkey", "passkeys"), "es": ("llave de acceso", "llaves de acceso"), "fr": ("clé d’accès", "clés d’accès"),
    "it": ("passkey", "passkey"), "pt-BR": ("chave‑senha", "chaves‑senha"),
    "tr": ("geçiş anahtarı", "geçiş anahtarları"), "ar": ("مفتاح المرور", "مفاتيح المرور"),
    "zh-Hans": ("通行密钥", "通行密钥"), "zh-Hant": ("通行密鑰", "通行密鑰"),
}

NOT_TRANSLATED = {("InfoPlist", "CFBundleDisplayName"): "Family Hub"}

SPEC = re.compile(r"%(?:(\d+)\$)?[-+ #0']*\d*(?:\.\d+)?(ll|l|h|hh|q|z|t|j)?([@dDiuUxXoOfFeEgGcCsSpaA%])")
URL = re.compile(r"https?://[^\s)\"']+")
ARABIC_INDIC_DIGITS = re.compile("[٠-٩۰-۹]")


# ---------------------------------------------------------------- catalogues

def tables():
    return sorted(p.stem for p in RESOURCES.glob("*.xcstrings"))


def load(table):
    return json.loads((RESOURCES / f"{table}.xcstrings").read_text(encoding="utf-8"))


def english(entry, key):
    """The English text of a catalogue entry: ("plain", text) or ("plural", {category: text}). The key is the
    fallback source when the entry has no English text."""
    loc = (entry.get("localizations") or {}).get("en") or {}
    if "stringUnit" in loc:
        return "plain", loc["stringUnit"]["value"]
    plural = (loc.get("variations") or {}).get("plural")
    if plural:
        return "plural", {c: v["stringUnit"]["value"] for c, v in plural.items()}
    return "plain", key


def specifiers(text):
    """The format specifiers as in CatalogueCheck: a multiset, positions ignored (`%1$@` is `%@`)."""
    counts = {}
    for m in SPEC.finditer(text):
        if m.group(3) == "%":
            continue
        spec = "%" + (m.group(2) or "") + m.group(3)
        counts[spec] = counts.get(spec, 0) + 1
    return sorted(s for s, n in counts.items() for _ in range(n))


def has_token(token, text):
    """True when `token` stands in `text` not glued to other Latin letters."""
    for m in re.finditer(re.escape(token), text):
        before = text[m.start() - 1] if m.start() else " "
        after = text[m.end()] if m.end() < len(text) else " "
        if not (before.isascii() and before.isalpha()) and not (after.isascii() and after.isalpha()):
            return True
    return False


# ---------------------------------------------------------------- prep

def swift_files():
    files = []
    for base in SWIFT_DIRS:
        for path in sorted(base.rglob("*.swift")):
            files.append((path.relative_to(IOS).as_posix(), path.read_text(encoding="utf-8")))
    return files


# A call that shows a literal string to the user, outside the string tables: reported by prep.
LITERAL_CALL = re.compile(
    r"\b(Text|Button|Label|Section|Toggle|TextField|SecureField|Picker|Menu|LabeledContent|Link|ProgressView|"
    r"ContentUnavailableView|navigationTitle|accessibilityLabel|accessibilityHint|accessibilityValue|"
    r"confirmationDialog|alert|prompt|help)\(\s*\"((?:[^\"\\]|\\.)*)\"")


def outside_the_tables(files, known_keys):
    """Heuristic scan for user-visible literals that bypass the string tables (Text("Hello") without a table, a
    LocalizedStringResource with no `table:`, NSLocalizedString...). Keys of the tables are not findings."""
    findings = []
    for path, text in files:
        for n, line in enumerate(text.splitlines(), 1):
            stripped = line.strip()
            if stripped.startswith("//"):
                continue
            for m in LITERAL_CALL.finditer(line):
                literal = m.group(2)
                if not re.search(r"[A-Za-z]{2}", re.sub(r"\\\([^)]*\)", "", literal)) or literal in known_keys:
                    continue
                if "Text(\"" in line and re.fullmatch(r"[a-z0-9_.]+", literal):
                    continue
                findings.append(f"{path}:{n}: {m.group(1)}(\"{literal}\")")
            if re.search(r"NSLocalizedString\(|String\(localized:\s*\"|LocalizedStringKey\(|LocalizedStringResource\(\s*\"", line):
                # A literal passed to a localizing call; its `table:` may sit on a later line of the same call.
                rest = " ".join(text.splitlines()[n - 1:n + 3])
                if "table:" not in rest:
                    findings.append(f"{path}:{n}: no table: {stripped[:100]}")
    return findings


def prep():
    files = swift_files()
    entries = []
    known = set()
    for table in tables():
        for key, entry in sorted(load(table)["strings"].items()):
            known.add(key)
            if entry.get("extractionState") == "stale" or entry.get("shouldTranslate") is False:
                continue
            if (table, key) in NOT_TRANSLATED:
                continue
            kind, source = english(entry, key)
            out = {"key": f"{table}/{key}", "source": source if kind == "plain" else source.get("other", "")}
            if entry.get("comment"):
                out["comment"] = entry["comment"]
            if kind == "plural":
                out["plural"] = True
                out["forms"] = source
            needle = f'"{key}"'
            used = [path for path, text in files if needle in text]
            if table == "InfoPlist":
                used = ["project.yml"]
            out["where"] = used
            entries.append(out)
    WORK.mkdir(parents=True, exist_ok=True)
    SOURCE.write_text(json.dumps(entries, ensure_ascii=False, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    plurals = sum(1 for e in entries if e.get("plural"))
    per_table = {t: sum(1 for e in entries if e["key"].startswith(t + "/")) for t in tables()}
    print(f"entries: {len(entries)}, plural: {plurals}")
    print("per table:", ", ".join(f"{t} {n}" for t, n in per_table.items()))
    print("no `where`:", [e["key"] for e in entries if not e["where"]])
    findings = outside_the_tables(files, known)
    print(f"strings outside the tables: {len(findings)}")
    for f in findings:
        print("  " + f)
    return 0


# ---------------------------------------------------------------- language files

def read_language(code):
    """All `<code>.json` and `<code>.N.json` parts of the work folder, as one dict (or None: no file)."""
    parts = sorted(p for p in WORK.glob(f"{code}*.json") if re.fullmatch(rf"{re.escape(code)}(\.\d+)?\.json", p.name))
    if not parts:
        return None
    merged = {}
    for part in parts:
        data = json.loads(part.read_text(encoding="utf-8"))
        if not isinstance(data, dict):
            raise SystemExit(f"ERROR {part.name}: not a JSON object")
        merged.update(data)
    return merged


def problems_of(code, translations, source):
    errors, warnings = [], []
    by_key = {e["key"]: e for e in source}
    for key in sorted(set(translations) - set(by_key)):
        table, _, name = key.partition("/")
        if (table, name) in NOT_TRANSLATED:
            if translations[key] != NOT_TRANSLATED[(table, name)]:
                errors.append(f"KEEP {key}: must stay \"{NOT_TRANSLATED[(table, name)]}\"")
        else:
            errors.append(f"UNKNOWN {key}: not in source.json")
    need = CATEGORIES[code]
    for entry in source:
        key = entry["key"]
        if key not in translations:
            errors.append(f"MISSING {key}")
            continue
        value = translations[key]
        if entry.get("plural"):
            if not isinstance(value, dict):
                errors.append(f"PLURAL {key}: an object of forms is expected")
                continue
            for c in need:
                if c not in value:
                    errors.append(f"PLURAL {key} lacks {c}")
            for c in value:
                if c not in need:
                    errors.append(f"PLURAL {key} has extra {c}")
            variants = [(f" [{c}]", v) for c, v in value.items()]
            allowed = set(specifiers(" ".join(entry["forms"].values())))
        else:
            if not isinstance(value, str):
                errors.append(f"STRING {key}: a string is expected")
                continue
            variants = [("", value)]
            allowed = None
        source_specs = specifiers(entry["source"])
        for suffix, text in variants:
            label = key + suffix
            if not isinstance(text, str) or not text.strip():
                errors.append(f"EMPTY {label}")
                continue
            specs = specifiers(text)
            if allowed is not None:
                # A plural form may leave the number out (Arabic "two"), but adds no argument of its own.
                if not set(specs) <= allowed:
                    errors.append(f"SPECIFIERS {label}: {specs} vs {sorted(allowed)}")
            elif specs != source_specs:
                errors.append(f"SPECIFIERS {label}: {specs} vs {source_specs}")
            elif len(specs) > 1 and not re.search(r"%\d+\$", text):
                order = [m.group(3) for m in SPEC.finditer(text) if m.group(3) != "%"]
                want = [m.group(3) for m in SPEC.finditer(entry["source"]) if m.group(3) != "%"]
                if order != want:
                    errors.append(f"ORDER {label}: reordered arguments need positional specifiers (%1$@)")
            if ("\n" in entry["source"]) != ("\n" in text):
                errors.append(f"NEWLINE {label}")
            if text != text.strip():
                warnings.append(f"WHITESPACE {label}: leading or trailing space")
            for token in KEEP:
                if has_token(token, entry["source"]) and not has_token(token, text) and token not in EXEMPT.get(code, set()):
                    errors.append(f"KEEP {label}: \"{token}\" must stay as it is")
            for url in URL.findall(entry["source"]):
                if url not in text:
                    errors.append(f"URL {label}: {url} must stay as it is")
            if code == "ar" and ARABIC_INDIC_DIGITS.search(text):
                errors.append(f"DIGITS {label}: Arabic keeps Latin digits")
            if re.search(r"passkey", " ".join(entry["forms"].values()) if entry.get("plural") else entry["source"], re.I):
                single, plural = PASSKEY[code]
                stems = {t[: max(4, len(t) - 2)].lower() for t in (single, plural)}
                if not any(s in text.lower() for s in stems):
                    warnings.append(f"TERM {label}: Apple's passkey word is \"{single}\" / \"{plural}\"")
    return errors, warnings


def load_source():
    if not SOURCE.exists():
        raise SystemExit(f"{SOURCE} is missing: run `l10n.py prep` first")
    return json.loads(SOURCE.read_text(encoding="utf-8"))


def check(code):
    if code not in CATEGORIES:
        raise SystemExit(f"unknown language {code}: one of {', '.join(LANGUAGES)}")
    source = load_source()
    translations = read_language(code)
    if translations is None:
        print(f"ERROR no file build/l10n-work/{code}.json")
        return 1
    errors, warnings = problems_of(code, translations, source)
    for line in warnings[:40]:
        print("warning: " + line)
    for line in errors[:80]:
        print(line)
    present = sum(1 for e in source if e["key"] in translations)
    if errors:
        print(f"{len(errors)} problems in {code} ({present} of {len(source)} keys present)")
        return 1
    print(f"OK {code}: {present} of {len(source)} keys" + (f", {len(warnings)} warnings" if warnings else ""))
    return 0


# ---------------------------------------------------------------- merge

def unit(value):
    return {"stringUnit": {"state": "translated", "value": value}}


def localization(value):
    if isinstance(value, str):
        return unit(value)
    return {"variations": {"plural": {c: unit(v) for c, v in value.items()}}}


def merge(partial):
    source = load_source()
    catalogues = {t: load(t) for t in tables()}
    merged_codes = []
    for code in LANGUAGES:
        translations = read_language(code)
        if translations is None:
            print(f"skipped {code}: no file")
            continue
        errors, _ = problems_of(code, translations, source)
        if partial:
            errors = [e for e in errors if not e.startswith("MISSING")]
        if errors:
            print(f"{code} fails check ({len(errors)} problems, first: {errors[0]}): nothing merged")
            return 1
        for entry in source:
            if entry["key"] not in translations:
                continue
            table, _, name = entry["key"].partition("/")
            target = catalogues[table]["strings"][name]
            target.setdefault("localizations", {})[code] = localization(translations[entry["key"]])
        merged_codes.append(code)
    for table, catalogue in catalogues.items():
        (RESOURCES / f"{table}.xcstrings").write_text(xcformat.dumps(catalogue), encoding="utf-8")
    print(f"merged {len(merged_codes)} languages ({', '.join(merged_codes)}) into {', '.join(catalogues)}")
    return 0


def main(argv):
    if len(argv) >= 2 and argv[1] == "prep":
        return prep()
    if len(argv) == 3 and argv[1] == "check":
        return check(argv[2])
    if len(argv) >= 2 and argv[1] == "merge":
        return merge("--partial" in argv[2:])
    print(__doc__)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
