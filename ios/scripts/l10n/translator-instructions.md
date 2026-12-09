# Translating Family Hub: instructions for one language

Family Hub is an iPhone app (iOS 26, SwiftUI, Liquid Glass) for a family's hub: the hub runs services that AI
assistants (ChatGPT and Claude) use on the family's behalf. The app has three tabs: Services (connect and set up
services), Family (people, invitations, passkeys, where you are signed in, recovery) and Admin (families, modules,
system, for owners). Sign-in uses passkeys and Face ID. The bar is an Apple-quality app: you translate every
user-visible string of it into ONE language. English is the source.

Paths below are relative to the `ios/` folder of the repository (call it IOS; your brief gives its absolute path).

## Input

`IOS/build/l10n-work/source.json`: an array of entries.

- `key`: the identifier, namespaced by string table (`Family/account.invite.revoke`, `Admin/admin.families`).
  Never change or translate it.
- `source`: the English text to translate.
- `comment`: the translator note: where the text appears and how much room there is. Several notes joined by a line
  break mean the same text is used in several places: the translation must fit all of them.
- `where`: the app's Swift files that use the key (under `IOS/`). Read them when the context is unclear.
- `plural: true`: a counted string. `forms` holds the English forms (`one`, `other`). Give your language's forms.

## Output

One JSON object `{ "<key>": "<translation>" }` covering every key of source.json. For `plural: true` entries the value
is an object of plural forms, exactly your language's categories:

| Language | Plural categories |
|---|---|
| uk, pl | one, few, many, other |
| ar | zero, one, two, few, many, other |
| de, nl, tr | one, other |
| es, fr, it, pt-BR | one, many, other (many = millions; the same text as other is fine) |
| zh-Hans, zh-Hant | other |

Example (uk): `"Admin/admin.kept.row": {"one": "...%lld...", "few": "...", "many": "...", "other": "..."}`.
A form may spell the number out instead of `%lld` where the language does (Arabic "two": "يومان"), but never adds an
argument of its own.

Write `IOS/build/l10n-work/<code>.json`, or split it into parts `<code>.1.json`, `<code>.2.json`, ... (each a JSON
object; together they cover all keys). `<code>` is one of: uk, de, pl, es, fr, it, pt-BR, nl, tr, ar, zh-Hans,
zh-Hant. UTF-8; escape `"` and write `\n` where the source has a line break. Do not touch the other files in the
folder, the string tables, or any Swift file.

## Check your file

From `IOS` (any venv with Python 3; the tool uses the standard library only):

```sh
python3 scripts/l10n/l10n.py prep            # only if source.json is missing
python3 scripts/l10n/l10n.py check <code>    # fix until it prints OK
```

It checks: every key present, nothing empty, no unknown keys; exactly your plural categories; the placeholders of the
source (`%@`, `%lld`, `%1$@`); line breaks; the names below kept; URLs kept; Arabic uses Latin digits. It prints
`warning:` lines for Apple's passkey word (see below); read them, they are not errors, but each needs a reason.
It cannot check quality: that is your job.

## The bar

What Apple itself would ship in your language.

- Use iOS's wording and tone: Cancel, Done, Edit, Share, Settings, Delete, Sign In, Sign Out, Try Again, On, Off as
  iOS says them. Address the user as iOS does in your language (formal or informal, capitalisation of the pronoun).
- Capitalisation: English Title Case does not carry over. Use your language's iOS convention for titles, buttons and
  rows (sentence case in most languages; German nouns stay capitalised).
- Typography of your language: quotation marks, apostrophes, non-breaking spaces (French before `? ! : ;` and inside
  « »), the single-character ellipsis "…" where the source has it.
- Short places stay short: a button, a badge or a row subtitle marked "Short" in its comment gets the shortest natural
  wording. CJK characters count double (22 Latin characters are about 11 Chinese characters).

## Binding terms

- **Apple's own words win.** `l10n/apple-terms.md` (in the coordinator's folder next to the brief) fixes
  passkey (plural passkeys), Face ID and Touch ID per language. Use Apple's word for "passkey" in every language, for
  example German "Passkey", French "clé d’accès", Polish "klucz", Simplified Chinese "通行密钥".
- **The hub's own terms** (hub, service, module, family, owner, co-owner, member, invite, recovery link, device link,
  connection...) come from `l10n/glossary-<code>.md`: the web interface's glossary of your language, kept the same
  so the app and the website say the same thing. Where Apple has a word for the same concept, Apple's word wins.
- The keys `Family/...`, `Admin/...` and `Services/...` that also exist on the website often carry the web's wording:
  look the term up in the glossary instead of inventing a synonym.

## Never translate

Keep these exactly as written, in Latin letters. Grammar may attach to them as your language does ("Family-Hub-
Konto"), but the token itself stays:

- **Family Hub**, **Family Hub AI** (the App Store name), **ChatGPT**, **Claude**;
- URLs and addresses (`https://...`, `hub.example.org`), and every placeholder (`%@`, `%lld`, `%1$@`).

Face ID and Touch ID stay Latin too, except in Simplified Chinese, where iOS says 面容ID and 触控ID (no space).
`CFBundleDisplayName` (the name under the icon) is not in your file: it is "Family Hub" in every language.

## Format specifiers

Keep every `%@` and `%lld` of the source, no more, no fewer. If your word order needs the arguments in another order,
number them by their order in the source: `%2$@ ... %1$@`. A `%@` may be a person's name, a hub address, a date, a
time ("2 hours ago") or a module name; the comment says which. Numbers, dates and times that arrive through `%@` or
`%lld` are already formatted for the locale. Build sentences that stay grammatical with the inserted value: prefer
forms that need no case ending on it, or put a generic noun before a name.

## Right to left (Arabic)

Translate normally: the app mirrors itself. Use Latin digits (0-9), as iOS does in Arabic; the check rejects
Arabic-Indic digits. Names, addresses and Latin terms stay as they are inside the Arabic sentence.

## When done

Reply in at most 12 lines: the output file names, the `check` result, your decisions (form of address; the words for
hub, service, module, owner, recovery), and anything a native speaker should double-check.
