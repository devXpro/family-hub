#!/bin/bash
# Builds Family Hub for the App Store, checks the .ipa, uploads it to App Store Connect, waits for the processing,
# checks that the internal TestFlight group has the build, then adds it to the external group with the public link,
# which submits it for Beta App Review (the owner's order, 2026-12-11; --internal-only skips that). The app, its Notification Service Extension
# (FamilyHubNotifications), its credential provider extension (FamilyHubCredentials, which Credential Exchange needs),
# its watch app (FamilyHubWatch) and the watch's Notification Service Extension (FamilyHubWatchNotifications), each with
# its own App Store profile; the AutoFill Credential Provider entitlement on the app and on FamilyHubCredentials; push (APNs, time-sensitive alerts on the iPhone and
# on the watch) and the Keychain group the app shares with the extension (the watch and its extension: the same group's
# name, the watch's own Keychain); no Associated Domains, no App Groups; and no git (the build number is written
# into project.yml, nothing is committed).
#
#   ios/scripts/testflight.sh [--notes "What to test"] [--dry-run] [--internal-only]
#
# Needs: asc signed in (its default profile: an API key with Admin access), jq, xcodegen, Xcode, timeout; the Apple
# Distribution identity of team V79UBK43S9 in the login keychain with its key usable by codesign. Steps:
#  0. the Xcode project, generated from project.yml;
#  1. the build number: the highest App Store Connect has seen + 1 (never below project.yml's), written into project.yml;
#  2. the distribution certificate in App Store Connect whose identity is in this keychain, and a codesign probe;
#  3. each target's bundle id, registered when missing (its capabilities are never changed here: any change invalidates
#     every profile of the bundle; push and time-sensitive notifications are switched on in the portal);
#  4. each target's App Store profile: kept when active, not expiring within 14 days, made for that certificate and
#     carrying the target's entitlements (the app's and the watch app's: push and time-sensitive); otherwise deleted,
#     created again (it then takes the bundle id's current capabilities) and installed;
#  5. xcodegen, archive (refused with any warning) and export with ios/signing;
#  6. the .ipa: the distribution signature of the app and of its extension, NO associated domains, no app groups, push
#     in production and time-sensitive alerts on the app, no get-task-allow, the Keychain groups (the app's own and the
#     shared one; the extension only the shared one), the version and build, the URL scheme, the VoIP background mode,
#     iPhone only, the icon, the languages and the Info.plist keys; the watch app inside it (Watch/FamilyHubWatch.app):
#     its signature, push in production, time-sensitive alerts, the shared group only, standalone, the VoIP background
#     mode, the app's version; and the watch's extension inside the watch app (PlugIns/FamilyHubWatchNotifications.appex):
#     its signature, bundle id, application-identifier, the shared group only, the app's version; and the credential
#     provider extension (PlugIns/FamilyHubCredentials.appex): its signature, bundle id, application-identifier, the
#     AutoFill entitlement, the exchange's version, no app groups, no Keychain group, the app's version;
#  7. upload with the notes, wait for VALID, check export compliance, check that the internal group has the build;
#  8. add to the external group and submit for Beta App Review. The first build of a version waits for Apple's review
#     (hours to a day or two); later builds of the same version usually pass at once. The review notes, the contacts
#     and the testers' description are the app's, kept in App Store Connect (asc testflight review view/edit,
#     asc testflight app-localizations).
# --dry-run stops after step 6: no upload, and project.yml keeps its build number. It works before the App Store
# Connect app record exists (APP_ID empty: the build number comes from project.yml).
# It stops with "NEEDS A HUMAN:" when only a person can go on (the app record, the TestFlight group, portal-only
# changes, a locked keychain, a missing key).
set -euo pipefail

# The App Store Connect app's id ("Family Hub AI").
APP_ID=6844717481
# The internal TestFlight group: its name and id (access to all builds).
TF_GROUP=Owner
TF_GROUP_ID=5092a6d8-6e2e-4a10-bae8-c0df6ba3b7f4
# The external TestFlight group, with the public link https://testflight.apple.com/join/fbMzXFw8 (at most 100 testers).
EXT_GROUP=Public
TEAM=V79UBK43S9
LOCALE=en-US
BUNDLE=com.devxpro.familyhub
TARGET=FamilyHub
DISPLAY_NAME="Family Hub"
URL_SCHEME=familyhub
PROFILE_NAME="FamilyHub AppStore"
# The Notification Service Extension: its bundle and profile (signing/AppStore.xcconfig and ExportOptions.plist name
# the same profiles).
NSE_TARGET=FamilyHubNotifications
NSE_BUNDLE=com.devxpro.familyhub.notify
NSE_PROFILE_NAME="FamilyHubNotifications AppStore"
# The watch app: its bundle and profile (calls and alerts on the wrist; signing/AppStore.xcconfig and ExportOptions.plist
# name it).
WATCH_TARGET=FamilyHubWatch
WATCH_BUNDLE=com.devxpro.familyhub.watchkitapp
WATCH_PROFILE_NAME="FamilyHubWatch AppStore"
# The watch's Notification Service Extension, inside the watch app: its bundle and profile.
WNSE_TARGET=FamilyHubWatchNotifications
WNSE_BUNDLE=com.devxpro.familyhub.watchkitapp.notify
WNSE_PROFILE_NAME="FamilyHubWatchNotifications AppStore"
# The credential provider extension (Credential Exchange): its bundle and profile.
CRED_TARGET=FamilyHubCredentials
CRED_BUNDLE=com.devxpro.familyhub.credentials
CRED_PROFILE_NAME="FamilyHubCredentials AppStore"
AUTOFILL_KEY="com\.apple\.developer\.authentication-services\.autofill-credential-provider"
# The Keychain group the app shares with the extension (the push device entries).
SHARED_GROUP="$TEAM.com.devxpro.familyhub.shared"
# Every target that is signed: target, bundle id, profile name.
TARGETS=("$TARGET|$BUNDLE|$PROFILE_NAME" "$NSE_TARGET|$NSE_BUNDLE|$NSE_PROFILE_NAME" "$WATCH_TARGET|$WATCH_BUNDLE|$WATCH_PROFILE_NAME"
         "$WNSE_TARGET|$WNSE_BUNDLE|$WNSE_PROFILE_NAME" "$CRED_TARGET|$CRED_BUNDLE|$CRED_PROFILE_NAME")
LANGUAGES="en ru uk de pl es fr it pt-BR nl tr ar zh-Hans zh-Hant"

IOS_DIR=$(cd "$(dirname "$0")/.." && pwd)
PROJECT_YML="$IOS_DIR/project.yml"
PROJECT="$IOS_DIR/$TARGET.xcodeproj"
SIGNING="$IOS_DIR/signing/AppStore.xcconfig"
PROFILES_DIR="$HOME/Library/Developer/Xcode/UserData/Provisioning Profiles"
NOTES=""
DRY_RUN=no

while [ $# -gt 0 ]; do
  case "$1" in
    --notes) NOTES="$2"; shift 2 ;;
    --dry-run) DRY_RUN=yes; shift ;;
    --internal-only) EXT_GROUP=""; shift ;;
    *) echo "usage: $0 [--notes TEXT] [--dry-run] [--internal-only]" >&2; exit 2 ;;
  esac
done

step() { printf '\n==> %s\n' "$*"; }
die() { printf '\nERROR: %s\n' "$*" >&2; exit 1; }
human() { printf '\nNEEDS A HUMAN: %s\n' "$*" >&2; exit 3; }

for tool in asc jq xcodegen xcodebuild codesign security plutil timeout unzip; do
  command -v "$tool" >/dev/null || die "$tool is not installed"
done

if [ "$DRY_RUN" = no ]; then
  [ -n "$APP_ID" ] || human "the App Store Connect app record for $BUNDLE does not exist yet (or APP_ID is not set at the top of $0). Create the app in App Store Connect, then set APP_ID. --dry-run works without it."
  [ -n "$TF_GROUP" ] && [ -n "$TF_GROUP_ID" ] || human "the internal TestFlight group is not set (TF_GROUP and TF_GROUP_ID at the top of $0). Create it in App Store Connect > TestFlight, then set both."
fi

WORK=$(mktemp -d /tmp/familyhub-testflight.XXXXXX)
echo "work dir: $WORK (archive, ipa, logs; kept for inspection)"

# --- 0. project ------------------------------------------------------------------------------------------------
# No domain is built into the app (app connect works with every hub through its own page): nothing to set up here.
step "project"
xcodegen generate --quiet --spec "$PROJECT_YML"

# --- 1. build number -------------------------------------------------------------------------------------------
step "build number"
VERSION=$(sed -n 's/^ *MARKETING_VERSION: "\(.*\)"$/\1/p' "$PROJECT_YML")
CURRENT=$(sed -n 's/^ *CURRENT_PROJECT_VERSION: "\(.*\)"$/\1/p' "$PROJECT_YML")
[ -n "$VERSION" ] && [ -n "$CURRENT" ] || die "MARKETING_VERSION / CURRENT_PROJECT_VERSION not found in $PROJECT_YML"
if [ -n "$APP_ID" ]; then
  HIGHEST=$(asc builds list --app "$APP_ID" --processing-state all --paginate --output json | jq '[.data[].attributes.version | tonumber] | max // 0')
else
  HIGHEST=0; echo "no App Store Connect app yet (APP_ID is empty): the build number comes from project.yml"
fi
BUILD=$(( HIGHEST + 1 > CURRENT ? HIGHEST + 1 : CURRENT ))
echo "version $VERSION, highest build in App Store Connect $HIGHEST, project.yml $CURRENT -> build $BUILD"
if [ "$BUILD" != "$CURRENT" ] && [ "$DRY_RUN" = no ]; then
  sed -i '' "s/^\( *CURRENT_PROJECT_VERSION: \)\"$CURRENT\"$/\1\"$BUILD\"/" "$PROJECT_YML"
  echo "project.yml: CURRENT_PROJECT_VERSION $BUILD"
fi
[ "$NOTES" ] || NOTES="$DISPLAY_NAME $VERSION ($BUILD)."

# --- 2. certificate and keychain -------------------------------------------------------------------------------
step "distribution certificate"
LOCAL_IDS=$(security find-identity -v -p codesigning | awk '/Apple Distribution: .*\('"$TEAM"'\)/ {print $2}')
CERT_ID=""; CERT_SHA1=""
while IFS=$'\t' read -r id content; do
  sha=$(printf '%s' "$content" | base64 -D | shasum -a 1 | awk '{print toupper($1)}')
  if printf '%s\n' "$LOCAL_IDS" | grep -qx "$sha"; then CERT_ID=$id; CERT_SHA1=$sha; break; fi
done < <(asc certificates list --paginate --output json | jq -r '.data[] | select(.attributes.certificateType == "DISTRIBUTION") | [.id, .attributes.certificateContent] | @tsv')
[ -n "$CERT_ID" ] || human "no Apple Distribution certificate of team $TEAM has its private key in this keychain."
echo "certificate $CERT_ID, identity $CERT_SHA1"

PROBE="$WORK/codesign-probe"; cp /usr/bin/true "$PROBE"
timeout 30 codesign -f -s "$CERT_SHA1" "$PROBE" >/dev/null 2>&1 \
  || human "codesign cannot use the distribution key without asking (locked keychain or a key access dialog). Run: security unlock-keychain ~/Library/Keychains/login.keychain-db; security set-key-partition-list -S apple-tool:,apple:,codesign: -s ~/Library/Keychains/login.keychain-db"
rm -f "$PROBE"

# --- 3. bundle ids ----------------------------------------------------------------------------------------------
step "bundle ids"
BUNDLE_IDS_JSON=$(asc bundle-ids list --paginate --output json)
bundle_resource() { # bundle id -> its App Store Connect resource id, registered when missing
  local res
  res=$(printf '%s' "$BUNDLE_IDS_JSON" | jq -r --arg b "$1" '.data[] | select(.attributes.identifier == $b) | .id' | head -1)
  if [ -z "$res" ]; then
    res=$(asc bundle-ids create --identifier "$1" --name "XC ${1//./ }" --platform IOS --output json | jq -r '.data.id')
    echo "registered $1 ($res)" >&2
  fi
  printf '%s' "$res"
}
for entry in "${TARGETS[@]}"; do
  IFS='|' read -r t b _ <<<"$entry"
  echo "$b ($(bundle_resource "$b")): ok (capabilities left as they are)"
done
# A bundle id registered just now is not in the list read above (each lookup runs in a subshell): read the list again,
# or the profiles' step would try to register it a second time ("not available") and get no id.
BUNDLE_IDS_JSON=$(asc bundle-ids list --paginate --output json)

# --- 4. profiles -----------------------------------------------------------------------------------------------
step "App Store profiles"
LIMIT=$(date -u -v+14d +%Y-%m-%dT%H:%M:%S)
mkdir -p "$PROFILES_DIR"

# Prints why a downloaded profile does not fit its bundle id, nothing when it does. The app's and the watch app's
# profiles must carry push (production) and time-sensitive notifications: one made before those capabilities were
# switched on does not.
profile_problem() { # file bundle
  local plist="$WORK/profile.plist" i=0 found=no
  security cms -D -i "$1" > "$plist" 2>/dev/null || { echo "unreadable"; return; }
  while plutil -extract "DeveloperCertificates.$i" raw -o - "$plist" > "$WORK/cert.b64" 2>/dev/null; do
    if [ "$(base64 -D -i "$WORK/cert.b64" | shasum -a 1 | awk '{print toupper($1)}')" = "$CERT_SHA1" ]; then found=yes; fi
    i=$((i + 1))
  done
  [ $found = yes ] || { echo "made for another certificate"; return; }
  [ "$(plutil -extract Entitlements.application-identifier raw -o - "$plist" 2>/dev/null)" = "$TEAM.$2" ] \
    || { echo "made for another app id"; return; }
  if [ "$2" = "$BUNDLE" ]; then
    [ "$(plutil -extract Entitlements.aps-environment raw -o - "$plist" 2>/dev/null)" = production ] \
      || { echo "without push (aps-environment production)"; return; }
    [ "$(plutil -extract "Entitlements.com\.apple\.developer\.usernotifications\.time-sensitive" raw -o - "$plist" 2>/dev/null)" = true ] \
      || { echo "without time-sensitive notifications"; return; }
  fi
  # Exporting logins (Credential Exchange): the AutoFill Credential Provider capability on the app and its extension.
  if [ "$2" = "$BUNDLE" ] || [ "$2" = "$CRED_BUNDLE" ]; then
    [ "$(plutil -extract "Entitlements.$AUTOFILL_KEY" raw -o - "$plist" 2>/dev/null)" = true ] \
      || { echo "without AutoFill Credential Provider"; return; }
  fi
  if [ "$2" = "$WATCH_BUNDLE" ]; then
    [ "$(plutil -extract Entitlements.aps-environment raw -o - "$plist" 2>/dev/null)" = production ] \
      || { echo "without push (aps-environment production)"; return; }
    [ "$(plutil -extract "Entitlements.com\.apple\.developer\.usernotifications\.time-sensitive" raw -o - "$plist" 2>/dev/null)" = true ] \
      || { echo "without time-sensitive notifications"; return; }
  fi
}

install_profile() { # file name
  local uuid; uuid=$(security cms -D -i "$1" | plutil -extract UUID raw -o - -)
  # Xcode picks a profile by name: other local copies with the same name go.
  for f in "$PROFILES_DIR"/*.mobileprovision; do
    [ -e "$f" ] || continue
    if [ "$(basename "$f")" != "$uuid.mobileprovision" ] && [ "$(security cms -D -i "$f" 2>/dev/null | plutil -extract Name raw -o - - 2>/dev/null)" = "$2" ]; then
      rm -f "$f"
    fi
  done
  cp "$1" "$PROFILES_DIR/$uuid.mobileprovision"
}

PROFILES_JSON=$(asc profiles list --profile-type IOS_APP_STORE --paginate --output json)
for entry in "${TARGETS[@]}"; do
  IFS='|' read -r t b name <<<"$entry"
  FILE="$WORK/$t.mobileprovision"; WHY="none"
  PROFILE_ID=$(printf '%s' "$PROFILES_JSON" | jq -r --arg n "$name" --arg l "$LIMIT" \
    '.data[] | select(.attributes.name == $n and .attributes.profileState == "ACTIVE" and .attributes.expirationDate > $l) | .id' | head -1)
  if [ -n "$PROFILE_ID" ]; then
    rm -f "$FILE"; asc profiles download --id "$PROFILE_ID" --output "$FILE" >/dev/null
    WHY=$(profile_problem "$FILE" "$b")
  fi
  if [ -n "$WHY" ]; then
    echo "$name: creating ($WHY)"
    # Only profiles with exactly this name go; other profiles of the same bundle are left alone.
    for old in $(printf '%s' "$PROFILES_JSON" | jq -r --arg n "$name" '.data[] | select(.attributes.name == $n) | .id'); do
      asc profiles delete --id "$old" --confirm >/dev/null
    done
    PROFILE_ID=$(asc profiles create --name "$name" --profile-type IOS_APP_STORE --bundle "$(bundle_resource "$b")" --certificate "$CERT_ID" --output json | jq -r '.data.id')
    rm -f "$FILE"; asc profiles download --id "$PROFILE_ID" --output "$FILE" >/dev/null
    WHY=$(profile_problem "$FILE" "$b")
    [ -z "$WHY" ] || human "the new profile \"$name\" is $WHY: switch the capability on for $b in the developer portal (Identifiers), then run again."
  fi
  install_profile "$FILE" "$name"
  echo "$name ($PROFILE_ID): ok"
done

# --- 5. archive and export -------------------------------------------------------------------------------------
step "archive (log: $WORK/archive.log)"
# Generate again: step 1 may have just written a new build number into project.yml.
xcodegen generate --quiet --spec "$PROJECT_YML"
ARCHIVE_BUILD=()
[ "$DRY_RUN" = yes ] && ARCHIVE_BUILD=(CURRENT_PROJECT_VERSION="$BUILD")
xcodebuild archive -project "$PROJECT" -scheme "$TARGET" -configuration Release \
  -destination generic/platform=iOS -archivePath "$WORK/$TARGET.xcarchive" -derivedDataPath "$WORK/dd" \
  -xcconfig "$SIGNING" ${ARCHIVE_BUILD[@]+"${ARCHIVE_BUILD[@]}"} > "$WORK/archive.log" 2>&1 \
  || { grep -E 'error:' "$WORK/archive.log" | sort -u | head -20 >&2; die "archive failed, see $WORK/archive.log"; }
WARNINGS=$(grep -E '(\.swift|\.plist|\.xcassets|\.icon|\.xcstrings|\.entitlements|\.xcconfig):[0-9]*:?[0-9]*:? warning:' "$WORK/archive.log" | sort -u || true)
[ -z "$WARNINGS" ] || { printf '%s\n' "$WARNINGS" >&2; die "the archive has warnings (a release has none)"; }
step "export (log: $WORK/export.log)"
xcodebuild -exportArchive -archivePath "$WORK/$TARGET.xcarchive" -exportOptionsPlist "$IOS_DIR/signing/ExportOptions.plist" \
  -exportPath "$WORK/export" > "$WORK/export.log" 2>&1 \
  || { grep -E 'error' "$WORK/export.log" | sort -u | head -20 >&2; die "export failed, see $WORK/export.log"; }
IPA=$(ls "$WORK"/export/*.ipa)

# --- 6. check the ipa ------------------------------------------------------------------------------------------
step "check $IPA"
mkdir "$WORK/ipa"; unzip -q "$IPA" -d "$WORK/ipa"
APP=$(find "$WORK/ipa/Payload" -maxdepth 1 -name '*.app' | head -1)
[ -n "$APP" ] || die "no .app in the ipa"
INFO="$APP/Info.plist"
[ "$(plutil -extract CFBundleIdentifier raw -o - "$INFO")" = "$BUNDLE" ] || die "bundle id is not $BUNDLE"
codesign --verify --strict "$APP" || die "signature does not verify"
AUTH=$(codesign -dvv "$APP" 2>&1); grep -q "^Authority=Apple Distribution: .*($TEAM)" <<<"$AUTH" || die "not signed with Apple Distribution ($TEAM)"
ENT=$(codesign -d --entitlements - --xml "$APP" 2>/dev/null)
[ "$(printf '%s' "$ENT" | plutil -extract application-identifier raw -o - -)" = "$TEAM.$BUNDLE" ] || die "application-identifier is not $TEAM.$BUNDLE"
# No domain is built into the app: no associated domains (no webcredentials:, no applinks:).
if AD=$(printf '%s' "$ENT" | plutil -extract "com\.apple\.developer\.associated-domains" json -o - - 2>/dev/null); then
  die "unexpected associated domains entitlement: $AD"
fi
if printf '%s' "$ENT" | plutil -extract "com\.apple\.security\.application-groups" json -o - - >/dev/null 2>&1; then die "unexpected app groups entitlement"; fi
APS=$(printf '%s' "$ENT" | plutil -extract aps-environment raw -o - - 2>/dev/null || true)
[ "$APS" = production ] || die "aps-environment is \"$APS\", expected production (pushes and calls)"
[ "$(printf '%s' "$ENT" | plutil -extract "com\.apple\.developer\.usernotifications\.time-sensitive" raw -o - - 2>/dev/null)" = true ] \
  || die "no time-sensitive notifications entitlement"
[ "$(printf '%s' "$ENT" | plutil -extract "$AUTOFILL_KEY" raw -o - - 2>/dev/null)" = true ] \
  || die "no AutoFill Credential Provider entitlement (exporting logins)"
# A debuggable build would let a debugger read the synced keys and the session tokens: get-task-allow is absent or false.
GTA=$(printf '%s' "$ENT" | plutil -extract get-task-allow raw -o - - 2>/dev/null || true)
{ [ -z "$GTA" ] || [ "$GTA" = false ]; } || die "get-task-allow is $GTA, expected absent or false (a debuggable build)"
# Keychain access groups: the app's own (first: the default of its items) and the one it shares with its extension, no
# other. Another group would let other code read the keys.
KAG=$(printf '%s' "$ENT" | plutil -extract keychain-access-groups json -o - - 2>/dev/null) || die "no keychain-access-groups"
[ "$(jq -c '.' <<<"$KAG")" = "[\"$TEAM.$BUNDLE\",\"$SHARED_GROUP\"]" ] \
  || die "keychain-access-groups is $KAG, expected [\"$TEAM.$BUNDLE\",\"$SHARED_GROUP\"]"
[ "$(plutil -extract UIBackgroundModes json -o - "$INFO" 2>/dev/null)" = '["voip"]' ] || die "UIBackgroundModes is not [voip]"
echo "entitlements checked: no associated domains, get-task-allow ${GTA:-absent}, keychain-access-groups $KAG, no app groups, push $APS, time-sensitive"

# The Notification Service Extension: signed for the App Store too, the shared Keychain group only, nothing else.
APPEX="$APP/PlugIns/$NSE_TARGET.appex"
[ -d "$APPEX" ] || die "no $NSE_TARGET.appex in the app"
[ "$(plutil -extract CFBundleIdentifier raw -o - "$APPEX/Info.plist")" = "$NSE_BUNDLE" ] || die "the extension's bundle id is not $NSE_BUNDLE"
[ "$(plutil -extract NSExtension.NSExtensionPointIdentifier raw -o - "$APPEX/Info.plist")" = com.apple.usernotifications.service ] \
  || die "the extension is not a notification service extension"
codesign --verify --strict "$APPEX" || die "the extension's signature does not verify"
grep -q "^Authority=Apple Distribution: .*($TEAM)" <<<"$(codesign -dvv "$APPEX" 2>&1)" || die "the extension is not signed with Apple Distribution ($TEAM)"
XENT=$(codesign -d --entitlements - --xml "$APPEX" 2>/dev/null)
[ "$(printf '%s' "$XENT" | plutil -extract application-identifier raw -o - -)" = "$TEAM.$NSE_BUNDLE" ] || die "the extension's application-identifier is not $TEAM.$NSE_BUNDLE"
if printf '%s' "$XENT" | plutil -extract "com\.apple\.developer\.associated-domains" json -o - - >/dev/null 2>&1; then die "the extension has associated domains"; fi
if printf '%s' "$XENT" | plutil -extract "com\.apple\.security\.application-groups" json -o - - >/dev/null 2>&1; then die "the extension has app groups"; fi
XGTA=$(printf '%s' "$XENT" | plutil -extract get-task-allow raw -o - - 2>/dev/null || true)
{ [ -z "$XGTA" ] || [ "$XGTA" = false ]; } || die "the extension's get-task-allow is $XGTA"
XKAG=$(printf '%s' "$XENT" | plutil -extract keychain-access-groups json -o - - 2>/dev/null) || die "the extension has no keychain-access-groups"
[ "$(jq -c '.' <<<"$XKAG")" = "[\"$SHARED_GROUP\"]" ] || die "the extension's keychain-access-groups is $XKAG, expected [\"$SHARED_GROUP\"]"
for key in CFBundleShortVersionString CFBundleVersion; do
  [ "$(plutil -extract $key raw -o - "$APPEX/Info.plist")" = "$(plutil -extract $key raw -o - "$INFO")" ] || die "the extension's $key differs from the app's"
done
echo "$NSE_BUNDLE: Apple Distribution ($TEAM), no app groups, keychain-access-groups $XKAG, the app's version"

# The credential provider extension: signed for the App Store, an AutoFill extension that declares Credential Exchange
# 1.0, the AutoFill entitlement, no app groups and no Keychain group (it holds nothing), the app's version.
CAPPEX="$APP/PlugIns/$CRED_TARGET.appex"
[ -d "$CAPPEX" ] || die "no $CRED_TARGET.appex in the app"
[ "$(plutil -extract CFBundleIdentifier raw -o - "$CAPPEX/Info.plist")" = "$CRED_BUNDLE" ] || die "the credentials extension's bundle id is not $CRED_BUNDLE"
[ "$(plutil -extract NSExtension.NSExtensionPointIdentifier raw -o - "$CAPPEX/Info.plist")" = com.apple.authentication-services-credential-provider-ui ] \
  || die "the credentials extension is not a credential provider extension"
[ "$(plutil -extract NSExtension.NSExtensionAttributes.ASCredentialProviderExtensionCapabilities.SupportsCredentialExchange raw -o - "$CAPPEX/Info.plist")" = true ] \
  || die "the credentials extension does not declare SupportsCredentialExchange"
[ "$(plutil -extract NSExtension.NSExtensionAttributes.ASCredentialProviderExtensionCapabilities.SupportedCredentialExchangeVersions json -o - "$CAPPEX/Info.plist")" = '["1.0"]' ] \
  || die "the credentials extension's SupportedCredentialExchangeVersions is not [1.0]"
codesign --verify --strict "$CAPPEX" || die "the credentials extension's signature does not verify"
grep -q "^Authority=Apple Distribution: .*($TEAM)" <<<"$(codesign -dvv "$CAPPEX" 2>&1)" || die "the credentials extension is not signed with Apple Distribution ($TEAM)"
CENT=$(codesign -d --entitlements - --xml "$CAPPEX" 2>/dev/null)
[ "$(printf '%s' "$CENT" | plutil -extract application-identifier raw -o - -)" = "$TEAM.$CRED_BUNDLE" ] || die "the credentials extension's application-identifier is not $TEAM.$CRED_BUNDLE"
[ "$(printf '%s' "$CENT" | plutil -extract "$AUTOFILL_KEY" raw -o - - 2>/dev/null)" = true ] || die "the credentials extension has no AutoFill Credential Provider entitlement"
if printf '%s' "$CENT" | plutil -extract "com\.apple\.security\.application-groups" json -o - - >/dev/null 2>&1; then die "the credentials extension has app groups"; fi
if printf '%s' "$CENT" | plutil -extract keychain-access-groups json -o - - >/dev/null 2>&1; then die "the credentials extension has a Keychain group"; fi
CGTA=$(printf '%s' "$CENT" | plutil -extract get-task-allow raw -o - - 2>/dev/null || true)
{ [ -z "$CGTA" ] || [ "$CGTA" = false ]; } || die "the credentials extension's get-task-allow is $CGTA"
for key in CFBundleShortVersionString CFBundleVersion; do
  [ "$(plutil -extract $key raw -o - "$CAPPEX/Info.plist")" = "$(plutil -extract $key raw -o - "$INFO")" ] || die "the credentials extension's $key differs from the app's"
done
echo "$CRED_BUNDLE: Apple Distribution ($TEAM), AutoFill, Credential Exchange 1.0, no app groups, no Keychain group, the app's version"

# The watch app: inside the app, signed for the App Store, push in production on its own tokens, time-sensitive alerts,
# the shared group's name only (its own Keychain), standalone, PushKit's background mode, the app's version, its icon and
# words, the alerts' fallback words.
WATCH="$APP/Watch/$WATCH_TARGET.app"
[ -d "$WATCH" ] || die "no $WATCH_TARGET.app in the app's Watch folder"
WINFO="$WATCH/Info.plist"
[ "$(plutil -extract CFBundleIdentifier raw -o - "$WINFO")" = "$WATCH_BUNDLE" ] || die "the watch app's bundle id is not $WATCH_BUNDLE"
codesign --verify --strict "$WATCH" || die "the watch app's signature does not verify"
grep -q "^Authority=Apple Distribution: .*($TEAM)" <<<"$(codesign -dvv "$WATCH" 2>&1)" || die "the watch app is not signed with Apple Distribution ($TEAM)"
WENT=$(codesign -d --entitlements - --xml "$WATCH" 2>/dev/null)
[ "$(printf '%s' "$WENT" | plutil -extract application-identifier raw -o - -)" = "$TEAM.$WATCH_BUNDLE" ] || die "the watch app's application-identifier is not $TEAM.$WATCH_BUNDLE"
if printf '%s' "$WENT" | plutil -extract "com\.apple\.developer\.associated-domains" json -o - - >/dev/null 2>&1; then die "the watch app has associated domains"; fi
if printf '%s' "$WENT" | plutil -extract "com\.apple\.security\.application-groups" json -o - - >/dev/null 2>&1; then die "the watch app has app groups"; fi
WAPS=$(printf '%s' "$WENT" | plutil -extract aps-environment raw -o - - 2>/dev/null || true)
[ "$WAPS" = production ] || die "the watch app's aps-environment is \"$WAPS\", expected production (calls and alerts on the wrist)"
[ "$(printf '%s' "$WENT" | plutil -extract "com\.apple\.developer\.usernotifications\.time-sensitive" raw -o - - 2>/dev/null)" = true ] \
  || die "the watch app has no time-sensitive notifications entitlement"
WGTA=$(printf '%s' "$WENT" | plutil -extract get-task-allow raw -o - - 2>/dev/null || true)
{ [ -z "$WGTA" ] || [ "$WGTA" = false ]; } || die "the watch app's get-task-allow is $WGTA"
WKAG=$(printf '%s' "$WENT" | plutil -extract keychain-access-groups json -o - - 2>/dev/null) || die "the watch app has no keychain-access-groups"
[ "$(jq -c '.' <<<"$WKAG")" = "[\"$SHARED_GROUP\"]" ] || die "the watch app's keychain-access-groups is $WKAG, expected [\"$SHARED_GROUP\"]"
[ "$(plutil -extract WKApplication raw -o - "$WINFO" 2>/dev/null)" = true ] || die "the watch app is not a WKApplication"
[ "$(plutil -extract WKCompanionAppBundleIdentifier raw -o - "$WINFO" 2>/dev/null)" = "$BUNDLE" ] || die "the watch app's companion is not $BUNDLE"
[ "$(plutil -extract WKRunsIndependentlyOfCompanionApp raw -o - "$WINFO" 2>/dev/null)" = true ] || die "the watch app does not run without the iPhone"
[ "$(plutil -extract UIBackgroundModes json -o - "$WINFO" 2>/dev/null)" = '["audio","voip"]' ] || die "the watch app's UIBackgroundModes is not [audio, voip]"
[ "$(plutil -extract FamilyHubSharedKeychainGroup raw -o - "$WINFO" 2>/dev/null)" = "$SHARED_GROUP" ] || die "the watch app's FamilyHubSharedKeychainGroup is not $SHARED_GROUP"
for key in CFBundleShortVersionString CFBundleVersion; do
  [ "$(plutil -extract $key raw -o - "$WINFO")" = "$(plutil -extract $key raw -o - "$INFO")" ] || die "the watch app's $key differs from the app's"
done
[ "$(plutil -extract CFBundleIcons.CFBundlePrimaryIcon.CFBundleIconName raw -o - "$WINFO" 2>/dev/null)" = "AppIcon" ] || die "no icon in the watch app's Info.plist"
[ -f "$WATCH/Assets.car" ] || die "no compiled asset catalog (icon) in the watch app"
for language in $LANGUAGES; do
  [ "$language" = en ] && continue # the source: its words are in the code
  [ -f "$WATCH/$language.lproj/Watch.strings" ] || die "the watch app has no $language.lproj/Watch.strings"
done
# The alerts' fallback words (PUSH_TITLE, PUSH_BODY): the system looks them up in the watch app's bundle.
for language in $LANGUAGES; do
  for key in PUSH_TITLE PUSH_BODY; do
    [ -n "$(plutil -extract "$key" raw -o - "$WATCH/$language.lproj/Localizable.strings" 2>/dev/null)" ] \
      || die "the watch app has no $key in $language.lproj/Localizable.strings"
  done
done
echo "$WATCH_BUNDLE: Apple Distribution ($TEAM), push $WAPS, time-sensitive, keychain-access-groups $WKAG, standalone, voip, the app's version"

# The watch's Notification Service Extension: inside the watch app, signed for the App Store, the shared group's name
# only (the watch's Keychain), the app's version.
WAPPEX="$WATCH/PlugIns/$WNSE_TARGET.appex"
[ -d "$WAPPEX" ] || die "no $WNSE_TARGET.appex in the watch app"
[ "$(plutil -extract CFBundleIdentifier raw -o - "$WAPPEX/Info.plist")" = "$WNSE_BUNDLE" ] || die "the watch's extension's bundle id is not $WNSE_BUNDLE"
[ "$(plutil -extract NSExtension.NSExtensionPointIdentifier raw -o - "$WAPPEX/Info.plist")" = com.apple.usernotifications.service ] \
  || die "the watch's extension is not a notification service extension"
codesign --verify --strict "$WAPPEX" || die "the watch's extension's signature does not verify"
grep -q "^Authority=Apple Distribution: .*($TEAM)" <<<"$(codesign -dvv "$WAPPEX" 2>&1)" || die "the watch's extension is not signed with Apple Distribution ($TEAM)"
WXENT=$(codesign -d --entitlements - --xml "$WAPPEX" 2>/dev/null)
[ "$(printf '%s' "$WXENT" | plutil -extract application-identifier raw -o - -)" = "$TEAM.$WNSE_BUNDLE" ] || die "the watch's extension's application-identifier is not $TEAM.$WNSE_BUNDLE"
if printf '%s' "$WXENT" | plutil -extract "com\.apple\.developer\.associated-domains" json -o - - >/dev/null 2>&1; then die "the watch's extension has associated domains"; fi
if printf '%s' "$WXENT" | plutil -extract "com\.apple\.security\.application-groups" json -o - - >/dev/null 2>&1; then die "the watch's extension has app groups"; fi
WXGTA=$(printf '%s' "$WXENT" | plutil -extract get-task-allow raw -o - - 2>/dev/null || true)
{ [ -z "$WXGTA" ] || [ "$WXGTA" = false ]; } || die "the watch's extension's get-task-allow is $WXGTA"
WXKAG=$(printf '%s' "$WXENT" | plutil -extract keychain-access-groups json -o - - 2>/dev/null) || die "the watch's extension has no keychain-access-groups"
[ "$(jq -c '.' <<<"$WXKAG")" = "[\"$SHARED_GROUP\"]" ] || die "the watch's extension's keychain-access-groups is $WXKAG, expected [\"$SHARED_GROUP\"]"
[ "$(plutil -extract FamilyHubSharedKeychainGroup raw -o - "$WAPPEX/Info.plist" 2>/dev/null)" = "$SHARED_GROUP" ] || die "the watch's extension's FamilyHubSharedKeychainGroup is not $SHARED_GROUP"
for key in CFBundleShortVersionString CFBundleVersion; do
  [ "$(plutil -extract $key raw -o - "$WAPPEX/Info.plist")" = "$(plutil -extract $key raw -o - "$INFO")" ] || die "the watch's extension's $key differs from the app's"
done
echo "$WNSE_BUNDLE: Apple Distribution ($TEAM), no app groups, keychain-access-groups $WXKAG, the app's version"
if plutil -extract FHBuiltInDomains raw -o - "$INFO" >/dev/null 2>&1; then die "unexpected FHBuiltInDomains in the Info.plist"; fi
V=$(plutil -extract CFBundleShortVersionString raw -o - "$INFO"); N=$(plutil -extract CFBundleVersion raw -o - "$INFO")
[ "$V" = "$VERSION" ] && [ "$N" = "$BUILD" ] || die "version $V ($N), expected $VERSION ($BUILD)"
[ "$(plutil -extract CFBundleDisplayName raw -o - "$INFO")" = "$DISPLAY_NAME" ] || die "display name is not $DISPLAY_NAME"
SCHEMES=$(plutil -extract CFBundleURLTypes json -o - "$INFO" | jq -c '[.[].CFBundleURLSchemes[]]')
[ "$SCHEMES" = "[\"$URL_SCHEME\"]" ] || die "URL schemes are $SCHEMES, expected [\"$URL_SCHEME\"]"
[ "$(plutil -extract ITSAppUsesNonExemptEncryption raw -o - "$INFO")" = "false" ] || die "ITSAppUsesNonExemptEncryption is not NO"
for key in NSFaceIDUsageDescription NSCameraUsageDescription; do
  [ -n "$(plutil -extract "$key" raw -o - "$INFO" 2>/dev/null)" ] || die "no $key"
done
if plutil -extract NSAppTransportSecurity json -o - "$INFO" >/dev/null 2>&1; then die "unexpected ATS exceptions (NSAppTransportSecurity)"; fi
[ "$(plutil -extract CFBundleIcons.CFBundlePrimaryIcon.CFBundleIconName raw -o - "$INFO" 2>/dev/null)" = "AppIcon" ] || die "no app icon in the Info.plist"
[ -f "$APP/Assets.car" ] || die "no compiled asset catalog (icon)"
FAMILY=$(plutil -extract UIDeviceFamily json -o - "$INFO"); [ "$FAMILY" = "[1]" ] || die "UIDeviceFamily is $FAMILY, expected iPhone only"
for language in $LANGUAGES; do
  STRINGS="$APP/$language.lproj/InfoPlist.strings"
  [ "$(plutil -extract CFBundleDisplayName raw -o - "$STRINGS" 2>/dev/null)" = "$DISPLAY_NAME" ] \
    || die "$language: no $language.lproj/InfoPlist.strings with the display name $DISPLAY_NAME"
done
echo "$BUNDLE: Apple Distribution ($TEAM), no associated domains, no app groups, push, $URL_SCHEME://, iPhone only, icon, $(wc -w <<<"$LANGUAGES" | tr -d ' ') languages, $V ($N)"

if [ "$DRY_RUN" = yes ]; then
  echo; echo "DRY RUN DONE: $IPA ($V ($N)) is ready; nothing uploaded."
  exit 0
fi

# --- 7. upload, processing, group ------------------------------------------------------------------------------
step "upload $VERSION ($BUILD)"
asc builds upload --app "$APP_ID" --ipa "$IPA" --test-notes "$NOTES" --locale "$LOCALE" --wait --poll-interval 30s --output json > "$WORK/upload.json" \
  || die "upload failed, see $WORK/upload.json"
BUILD_JSON=$(asc builds list --app "$APP_ID" --version "$VERSION" --build-number "$BUILD" --processing-state all --output json)
BUILD_RES=$(printf '%s' "$BUILD_JSON" | jq -r '.data[0].id')
STATE=$(printf '%s' "$BUILD_JSON" | jq -r '.data[0].attributes.processingState')
[ "$STATE" = VALID ] || die "build $BUILD_RES is $STATE after processing"
ENC=$(printf '%s' "$BUILD_JSON" | jq -r '.data[0].attributes.usesNonExemptEncryption')
[ "$ENC" = false ] || human "build $BUILD_RES: export compliance is \"$ENC\" (expected false from ITSAppUsesNonExemptEncryption = NO); answer it in App Store Connect > TestFlight"

step "TestFlight group $TF_GROUP"
# An internal group with access to all builds gets every build by itself; App Store Connect refuses to add one (422).
ALL=$(asc testflight groups list --app "$APP_ID" --output json | jq -r --arg n "$TF_GROUP" '.data[] | select(.attributes.name == $n) | .attributes.hasAccessToAllBuilds')
if [ "$ALL" = true ]; then
  echo "$TF_GROUP gets every build by itself (access to all builds)"
else
  asc builds add-groups --build-id "$BUILD_RES" --group "$TF_GROUP" --output json > "$WORK/groups.json" || die "adding to $TF_GROUP failed, see $WORK/groups.json"
fi
IN_GROUP=no
for _ in 1 2 3 4 5 6 7 8 9 10; do
  if asc testflight groups builds list --group-id "$TF_GROUP_ID" --output json | jq -e --arg b "$BUILD_RES" '.data[]? | select(.id == $b)' >/dev/null; then
    IN_GROUP=yes; break
  fi
  sleep 15
done
[ "$IN_GROUP" = yes ] || die "build $BUILD_RES is not listed in group $TF_GROUP"
INTERNAL=$(asc builds list --app "$APP_ID" --version "$VERSION" --build-number "$BUILD" --include buildBetaDetail --output json \
  | jq -r '.included[]? | select(.type == "buildBetaDetails") | .attributes.internalBuildState')
case "$INTERNAL" in
  IN_BETA_TESTING|READY_FOR_BETA_TESTING) ;;
  *) die "build $BUILD_RES: internal TestFlight state is \"$INTERNAL\"" ;;
esac

# --- 8. external group, Beta App Review ---------------------------------------------------------------------------
EXTERNAL="skipped (--internal-only)"
if [ -n "$EXT_GROUP" ]; then
  step "TestFlight group $EXT_GROUP (external): Beta App Review"
  asc builds add-groups --build-id "$BUILD_RES" --group "$EXT_GROUP" --submit --confirm --output json > "$WORK/external.json" \
    || die "adding to $EXT_GROUP and submitting for Beta App Review failed, see $WORK/external.json (the build is in $TF_GROUP)"
  EXTERNAL=$(asc builds list --app "$APP_ID" --version "$VERSION" --build-number "$BUILD" --include buildBetaDetail --output json \
    | jq -r '.included[]? | select(.type == "buildBetaDetails") | .attributes.externalBuildState')
  case "$EXTERNAL" in
    WAITING_FOR_BETA_REVIEW|IN_BETA_REVIEW|BETA_APPROVED|IN_BETA_TESTING) ;;
    *) die "build $BUILD_RES: external TestFlight state is \"$EXTERNAL\" after the submission (the build is in $TF_GROUP)" ;;
  esac
fi
echo
echo "DONE: $VERSION ($BUILD), build $BUILD_RES, $STATE, in group $TF_GROUP, internal TestFlight $INTERNAL, external $EXTERNAL${EXT_GROUP:+ (group $EXT_GROUP)}. No testers were added."
