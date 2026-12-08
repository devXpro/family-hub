#!/bin/bash
# Builds Family Hub for the App Store, checks the .ipa, uploads it to App Store Connect, waits for the processing and
# checks that the internal TestFlight group has the build. One target, Associated Domains, no App Groups, no Push, the
# internal group only (external testing comes later), and no git (the build number is written into project.yml,
# nothing is committed).
#
#   ios/scripts/testflight.sh [--notes "What to test"] [--dry-run]
#
# Needs: asc signed in (its default profile: an API key with Admin access), jq, xcodegen, Xcode, timeout; the Apple
# Distribution identity of team V79UBK43S9 in the login keychain with its key usable by codesign. Steps:
#  0. the built-in domains (signing/BuiltInDomains.xcconfig): plain hosts; a real run refuses the example ones;
#  1. the build number: the highest App Store Connect has seen + 1 (never below project.yml's), written into project.yml;
#  2. the distribution certificate in App Store Connect whose identity is in this keychain, and a codesign probe;
#  3. the bundle id, registered when missing, with the Associated Domains capability;
#  4. the App Store profile: kept when active, not expiring within 14 days, made for that certificate and carrying
#     Associated Domains; otherwise deleted, created again and installed;
#  5. xcodegen, archive (refused with any warning) and export with ios/signing;
#  6. the .ipa: the distribution signature, the associated domains, no app groups or push, no get-task-allow, no Keychain
#     access group but the app's own, the version and build, the
#     URL scheme, iPhone only, the icon, the languages and the Info.plist keys;
#  7. upload with the notes, wait for VALID, check export compliance, check that the internal group has the build.
# --dry-run stops after step 6: no upload, and project.yml keeps its build number. It works before the App Store
# Connect app record exists (APP_ID empty: the build number comes from project.yml) and with the example domains.
# It stops with "NEEDS A HUMAN:" when only a person can go on (the app record, the TestFlight group, portal-only
# changes, a locked keychain, a missing key).
set -euo pipefail

# The App Store Connect app's id ("Family Hub AI").
APP_ID=6844717481
# The internal TestFlight group: its name and id (access to all builds).
TF_GROUP=Owner
TF_GROUP_ID=5092a6d8-6e2e-4a10-bae8-c0df6ba3b7f4
TEAM=V79UBK43S9
LOCALE=en-US
BUNDLE=com.devxpro.familyhub
TARGET=FamilyHub
DISPLAY_NAME="Family Hub"
URL_SCHEME=familyhub
PROFILE_NAME="FamilyHub AppStore"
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
    *) echo "usage: $0 [--notes TEXT] [--dry-run]" >&2; exit 2 ;;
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

# --- 0. built-in domains ---------------------------------------------------------------------------------------
step "built-in domains"
xcodegen generate --quiet --spec "$PROJECT_YML"
SETTINGS=$(xcodebuild -project "$PROJECT" -target "$TARGET" -configuration Release -xcconfig "$SIGNING" -showBuildSettings 2>/dev/null)
setting() { printf '%s\n' "$SETTINGS" | sed -n "s/^ *$1 = //p" | head -1; }
DOMAIN_1=$(setting FH_BUILTIN_DOMAIN_1); DOMAIN_2=$(setting FH_BUILTIN_DOMAIN_2)
[ -n "$DOMAIN_1" ] || die "FH_BUILTIN_DOMAIN_1 is empty (signing/Domains.xcconfig)"
[ "$DOMAIN_1" != "$DOMAIN_2" ] || die "both built-in domains are $DOMAIN_1"
DOMAINS=("$DOMAIN_1"); [ -z "$DOMAIN_2" ] || DOMAINS+=("$DOMAIN_2")
EXAMPLE=no
for d in "${DOMAINS[@]}"; do
  printf '%s\n' "$d" | grep -Eqx '[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+' \
    || die "built-in domain \"$d\" is not a plain lowercase host (no scheme, port or path)"
  case "$d" in example.*|*.example.*|*.example) EXAMPLE=yes ;; esac
done
[ -f "$IOS_DIR/signing/Domains.xcconfig" ] && SOURCE="signing/Domains.xcconfig" || SOURCE="signing/Domains.example.xcconfig"
echo "${DOMAINS[*]} (from $SOURCE; entitlements $(setting CODE_SIGN_ENTITLEMENTS))"
if [ "$EXAMPLE" = yes ]; then
  [ "$DRY_RUN" = yes ] || human "the built-in domains are the examples (${DOMAINS[*]}). Put the real hosts into ios/signing/Domains.xcconfig (see ios/README.md)."
  echo "DRY RUN with the example domains: this .ipa is for checking the build only."
fi
EXPECTED_AD=$(for d in "${DOMAINS[@]}"; do printf 'webcredentials:%s\napplinks:%s\n' "$d" "$d"; done | jq -R . | jq -sc 'sort')
EXPECTED_HOSTS=$(printf '%s\n' "${DOMAINS[@]}" | jq -R . | jq -sc .)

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

# --- 3. bundle id and capability -------------------------------------------------------------------------------
step "bundle id"
BUNDLE_RES=$(asc bundle-ids list --paginate --output json | jq -r --arg b "$BUNDLE" '.data[] | select(.attributes.identifier == $b) | .id' | head -1)
if [ -z "$BUNDLE_RES" ]; then
  BUNDLE_RES=$(asc bundle-ids create --identifier "$BUNDLE" --name "XC ${BUNDLE//./ }" --platform IOS --output json | jq -r '.data.id')
  echo "registered $BUNDLE ($BUNDLE_RES)"
fi
has_associated_domains() {
  asc bundle-ids capabilities list --bundle "$BUNDLE_RES" --paginate --output json \
    | jq -e '.data[] | select(.attributes.capabilityType == "ASSOCIATED_DOMAINS")' >/dev/null
}
# Added only when missing: Apple takes a repeated add as a change of the bundle id and invalidates EVERY profile made
# for it, other projects' profiles of the same bundle included.
if ! has_associated_domains; then
  asc bundle-ids capabilities add --bundle "$BUNDLE_RES" --capability ASSOCIATED_DOMAINS --if-exists skip --output json > "$WORK/capability.json" \
    || die "adding Associated Domains to $BUNDLE failed, see $WORK/capability.json"
  echo "added Associated Domains to $BUNDLE (every existing profile of the bundle is invalid now)"
  has_associated_domains || human "$BUNDLE ($BUNDLE_RES) has no Associated Domains capability; enable it in the developer portal (Identifiers)."
fi
echo "$BUNDLE ($BUNDLE_RES): ok, Associated Domains on"

# --- 4. profile ------------------------------------------------------------------------------------------------
step "App Store profile"
LIMIT=$(date -u -v+14d +%Y-%m-%dT%H:%M:%S)
mkdir -p "$PROFILES_DIR"

# Prints why a downloaded profile does not fit, nothing when it does.
profile_problem() { # file
  local plist="$WORK/profile.plist" i=0 found=no
  security cms -D -i "$1" > "$plist" 2>/dev/null || { echo "unreadable"; return; }
  while plutil -extract "DeveloperCertificates.$i" raw -o - "$plist" > "$WORK/cert.b64" 2>/dev/null; do
    if [ "$(base64 -D -i "$WORK/cert.b64" | shasum -a 1 | awk '{print toupper($1)}')" = "$CERT_SHA1" ]; then found=yes; fi
    i=$((i + 1))
  done
  [ $found = yes ] || { echo "made for another certificate"; return; }
  [ "$(plutil -extract Entitlements.application-identifier raw -o - "$plist" 2>/dev/null)" = "$TEAM.$BUNDLE" ] \
    || { echo "made for another app id"; return; }
  plutil -extract "Entitlements.com\.apple\.developer\.associated-domains" raw -o - "$plist" >/dev/null 2>&1 \
    || echo "made before Associated Domains was on"
}

install_profile() { # file
  local uuid; uuid=$(security cms -D -i "$1" | plutil -extract UUID raw -o - -)
  # Xcode picks a profile by name: other local copies with the same name go.
  for f in "$PROFILES_DIR"/*.mobileprovision; do
    [ -e "$f" ] || continue
    if [ "$(basename "$f")" != "$uuid.mobileprovision" ] && [ "$(security cms -D -i "$f" 2>/dev/null | plutil -extract Name raw -o - - 2>/dev/null)" = "$PROFILE_NAME" ]; then
      rm -f "$f"
    fi
  done
  cp "$1" "$PROFILES_DIR/$uuid.mobileprovision"
}

PROFILES_JSON=$(asc profiles list --profile-type IOS_APP_STORE --paginate --output json)
FILE="$WORK/$TARGET.mobileprovision"; WHY="none"
PROFILE_ID=$(printf '%s' "$PROFILES_JSON" | jq -r --arg n "$PROFILE_NAME" --arg l "$LIMIT" \
  '.data[] | select(.attributes.name == $n and .attributes.profileState == "ACTIVE" and .attributes.expirationDate > $l) | .id' | head -1)
if [ -n "$PROFILE_ID" ]; then
  rm -f "$FILE"; asc profiles download --id "$PROFILE_ID" --output "$FILE" >/dev/null
  WHY=$(profile_problem "$FILE")
fi
if [ -n "$WHY" ]; then
  echo "$PROFILE_NAME: creating ($WHY)"
  # Only profiles with exactly this name go; other profiles of the same bundle are left alone.
  for old in $(printf '%s' "$PROFILES_JSON" | jq -r --arg n "$PROFILE_NAME" '.data[] | select(.attributes.name == $n) | .id'); do
    asc profiles delete --id "$old" --confirm >/dev/null
  done
  PROFILE_ID=$(asc profiles create --name "$PROFILE_NAME" --profile-type IOS_APP_STORE --bundle "$BUNDLE_RES" --certificate "$CERT_ID" --output json | jq -r '.data.id')
  rm -f "$FILE"; asc profiles download --id "$PROFILE_ID" --output "$FILE" >/dev/null
  WHY=$(profile_problem "$FILE")
  [ -z "$WHY" ] || human "the new profile \"$PROFILE_NAME\" is $WHY."
fi
install_profile "$FILE"
echo "$PROFILE_NAME ($PROFILE_ID): ok"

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
AD=$(printf '%s' "$ENT" | plutil -extract "com\.apple\.developer\.associated-domains" json -o - - 2>/dev/null | jq -c 'sort') \
  || die "no associated domains entitlement"
[ "$AD" = "$EXPECTED_AD" ] || die "associated domains are $AD, expected $EXPECTED_AD"
if printf '%s' "$ENT" | plutil -extract "com\.apple\.security\.application-groups" json -o - - >/dev/null 2>&1; then die "unexpected app groups entitlement"; fi
if printf '%s' "$ENT" | plutil -extract aps-environment raw -o - - >/dev/null 2>&1; then die "unexpected push entitlement"; fi
# A debuggable build would let a debugger read the synced keys and the session tokens: get-task-allow is absent or false.
GTA=$(printf '%s' "$ENT" | plutil -extract get-task-allow raw -o - - 2>/dev/null || true)
{ [ -z "$GTA" ] || [ "$GTA" = false ]; } || die "get-task-allow is $GTA, expected absent or false (a debuggable build)"
# Keychain access groups: only the app's own default group (or none). A shared group would let other code read the keys.
if KAG=$(printf '%s' "$ENT" | plutil -extract keychain-access-groups json -o - - 2>/dev/null); then
  [ "$(jq -c 'sort' <<<"$KAG")" = "[\"$TEAM.$BUNDLE\"]" ] || die "keychain-access-groups is $KAG, expected only [\"$TEAM.$BUNDLE\"] or none"
else
  KAG="none"
fi
echo "entitlements checked: get-task-allow ${GTA:-absent}, keychain-access-groups $KAG, no app groups, no push"
HOSTS=$(plutil -extract FHBuiltInDomains json -o - "$INFO" | jq -c '[.[] | select(. != "")]') \
  || die "no FHBuiltInDomains in the Info.plist"
[ "$HOSTS" = "$EXPECTED_HOSTS" ] || die "FHBuiltInDomains is $HOSTS, expected $EXPECTED_HOSTS"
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
echo "$BUNDLE: Apple Distribution ($TEAM), associated domains ${DOMAINS[*]}, no groups or push, $URL_SCHEME://, iPhone only, icon, $(wc -w <<<"$LANGUAGES" | tr -d ' ') languages, $V ($N)"

if [ "$DRY_RUN" = yes ]; then
  echo; echo "DRY RUN DONE: $IPA ($V ($N)) is ready; nothing uploaded."
  [ "$EXAMPLE" = no ] || echo "It carries the example domains (${DOMAINS[*]}): never upload it."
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
echo
echo "DONE: $VERSION ($BUILD), build $BUILD_RES, $STATE, in group $TF_GROUP, internal TestFlight $INTERNAL. No testers were added."
