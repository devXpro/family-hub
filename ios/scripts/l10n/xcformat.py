"""Writes a String Catalog the way Xcode does, so a merge shows only the new translations in a diff.

Xcode's layout: two-space indent, `"key" : value`, keys sorted by code point, except that the plural categories
inside `variations.plural` keep CLDR order (zero, one, two, few, many, other); a newline ends the file.
"""
import json

PLURAL_ORDER = ["zero", "one", "two", "few", "many", "other"]


def _dump(value, indent, in_plural):
    pad = "  " * (indent + 1)
    end = "  " * indent
    if isinstance(value, dict):
        if not value:
            return "{\n" + end + "}"
        keys = list(value)
        if in_plural:
            keys.sort(key=lambda k: PLURAL_ORDER.index(k) if k in PLURAL_ORDER else len(PLURAL_ORDER))
        else:
            keys.sort()
        items = []
        for k in keys:
            child_in_plural = k == "plural" and isinstance(value[k], dict)
            items.append(pad + json.dumps(k, ensure_ascii=False) + " : " + _dump(value[k], indent + 1, child_in_plural))
        return "{\n" + ",\n".join(items) + "\n" + end + "}"
    if isinstance(value, list):
        if not value:
            return "[\n" + end + "]"
        return "[\n" + ",\n".join(pad + _dump(v, indent + 1, False) for v in value) + "\n" + end + "]"
    return json.dumps(value, ensure_ascii=False)


def dumps(catalogue):
    return _dump(catalogue, 0, False) + "\n"
