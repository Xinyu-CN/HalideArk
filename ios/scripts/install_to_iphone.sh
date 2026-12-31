#!/usr/bin/env zsh
set -euo pipefail

# Build, sign, install, and launch HalideArkApp directly on a connected physical iPhone
# using Apple's official xcodebuild + CoreDevice devicectl toolchain.
# Works on macOS 26 + Xcode 26.6 targeting iOS 27.3 without upgrading macOS or Xcode.

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
IOS_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
export DEVELOPER_DIR="${DEVELOPER_DIR:-/Applications/Xcode.app/Contents/Developer}"

TEAM_ID="${DEVELOPMENT_TEAM:-}"
BUNDLE_ID="${PRODUCT_BUNDLE_IDENTIFIER:-com.halideark.app}"
DEVICE_ID="${IPHONE_DEVICE_ID:-}"
CONFIG="Release"
EXPORT_UNSIGNED_IPA="false"

usage() {
  cat <<'EOF'
Usage: ./ios/scripts/install_to_iphone.sh [options]

Options:
  --team <id>             10-character Apple Developer Team ID (auto-detected if signed in to Xcode).
  --bundle-id <id>        Bundle identifier (default: com.halideark.app; override for Personal Team if needed).
  --device <id>           Target iPhone CoreDevice identifier, UDID, or name (auto-detected if omitted).
  --debug                 Build Debug configuration instead of Release.
  --export-unsigned-ipa   Build unsigned arm64 Release HalideArk.ipa into ios/build/HalideArk.ipa (for Sideloadly/AltStore).
  -h, --help              Show this help message.
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --team)
      TEAM_ID="${2:-}"
      shift 2
      ;;
    --bundle-id)
      BUNDLE_ID="${2:-}"
      shift 2
      ;;
    --device)
      DEVICE_ID="${2:-}"
      shift 2
      ;;
    --debug)
      CONFIG="Debug"
      shift
      ;;
    --export-unsigned-ipa)
      EXPORT_UNSIGNED_IPA="true"
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      usage
      exit 1
      ;;
  esac
done

SYMROOT_DIR="$IOS_DIR/.derivedData/DeviceProducts"
OBJROOT_DIR="$IOS_DIR/.derivedData/DeviceIntermediates"

if [[ "$EXPORT_UNSIGNED_IPA" == "true" ]]; then
  echo "Building unsigned arm64 Release HalideArkApp.app..."
  xcodebuild \
    -project "$IOS_DIR/HalideArkApp.xcodeproj" \
    -target HalideArkApp \
    -sdk iphoneos \
    -configuration "$CONFIG" \
    CODE_SIGNING_ALLOWED=NO \
    PRODUCT_BUNDLE_IDENTIFIER="$BUNDLE_ID" \
    SYMROOT="$SYMROOT_DIR" \
    OBJROOT="$OBJROOT_DIR" \
    build

  APP_PATH="$SYMROOT_DIR/${CONFIG}-iphoneos/HalideArkApp.app"
  if [[ ! -d "$APP_PATH" ]]; then
    echo "Error: Built app bundle not found at $APP_PATH" >&2
    exit 1
  fi

  OUT_DIR="$IOS_DIR/build"
  STAGE_DIR="$(mktemp -d /tmp/halideark-ipa.XXXXXX)"
  trap 'rm -rf "$STAGE_DIR"' EXIT
  mkdir -p "$OUT_DIR" "$STAGE_DIR/Payload"
  cp -R "$APP_PATH" "$STAGE_DIR/Payload/HalideArkApp.app"
  rm -f "$OUT_DIR/HalideArk.ipa"
  (cd "$STAGE_DIR" && /usr/bin/zip -qry "$OUT_DIR/HalideArk.ipa" Payload)
  echo "Exported unsigned IPA: $OUT_DIR/HalideArk.ipa"
  exit 0
fi

if [[ -z "$TEAM_ID" ]]; then
  TEAM_ID="$(security find-identity -v -p codesigning 2>/dev/null | python3 -c '
import re, sys
text = sys.stdin.read()
for pat in (r"Apple Development:.*?\(([A-Z0-9]{10})\)", r"iPhone Developer:.*?\(([A-Z0-9]{10})\)"):
    m = re.search(pat, text)
    if m:
        print(m.group(1))
        break
' || true)"
fi

if [[ -z "$TEAM_ID" ]]; then
  TEAM_ID="$(defaults read com.apple.dt.Xcode IDEProvisioningTeamManagerLastSelectedTeamID 2>/dev/null || true)"
fi

if [[ -z "$TEAM_ID" ]]; then
  echo "Error: No Apple Development Team ID detected on this Mac." >&2
  echo "Open Xcode -> Settings -> Accounts -> + -> sign in with your Apple ID, then re-run this script." >&2
  echo "Or pass --export-unsigned-ipa to build ios/build/HalideArk.ipa for Sideloadly / AltStore." >&2
  exit 1
fi

if [[ -z "$DEVICE_ID" ]]; then
  JSON_TMP="$(mktemp /tmp/halideark-devices.XXXXXX.json)"
  trap 'rm -f "$JSON_TMP"' EXIT
  xcrun devicectl list devices --json-output "$JSON_TMP" >/dev/null
  DEVICE_ID="$(python3 - "$JSON_TMP" <<'PY'
import json, sys
data = json.load(open(sys.argv[1], "r", encoding="utf-8"))
devices = data.get("result", {}).get("devices", [])
candidates = []
for d in devices:
    hw = d.get("hardwareProperties", {})
    props = d.get("deviceProperties", {})
    conn = d.get("connectionProperties", {})
    if hw.get("platform") == "iOS" and hw.get("deviceType") == "iPhone":
        paired = 10 if conn.get("pairingState") == "paired" else 0
        tunnel = 5 if conn.get("tunnelState") == "connected" else 0
        wired = 3 if conn.get("transportType") == "wired" else 0
        available = 2 if conn.get("potentialHostnames") or conn.get("tunnelState") in ("connected", "disconnected") else 0
        score = paired + tunnel + wired + available
        candidates.append((score, d.get("identifier", ""), props.get("name", "")))
candidates.sort(reverse=True)
if candidates:
    print(candidates[0][1])
PY
)"
fi

if [[ -z "$DEVICE_ID" ]]; then
  echo "Error: No connected iPhone detected by xcrun devicectl list devices." >&2
  echo "Unlock your iPhone, tap Trust This Computer, and enable Settings -> Privacy & Security -> Developer Mode." >&2
  exit 1
fi

echo "Target iPhone identifier: $DEVICE_ID"
echo "Bundle ID: $BUNDLE_ID"
echo "Team ID: $TEAM_ID"
echo "Configuration: $CONFIG"

xcodebuild \
  -project "$IOS_DIR/HalideArkApp.xcodeproj" \
  -target HalideArkApp \
  -sdk iphoneos \
  -configuration "$CONFIG" \
  -allowProvisioningUpdates \
  CODE_SIGN_STYLE=Automatic \
  DEVELOPMENT_TEAM="$TEAM_ID" \
  PRODUCT_BUNDLE_IDENTIFIER="$BUNDLE_ID" \
  SYMROOT="$SYMROOT_DIR" \
  OBJROOT="$OBJROOT_DIR" \
  build

APP_PATH="$SYMROOT_DIR/${CONFIG}-iphoneos/HalideArkApp.app"
if [[ ! -d "$APP_PATH" ]]; then
  echo "Error: Built app bundle not found at $APP_PATH" >&2
  exit 1
fi

echo "Installing $APP_PATH onto iPhone..."
xcrun devicectl device install app --device "$DEVICE_ID" "$APP_PATH"

echo "Launching $BUNDLE_ID on iPhone..."
xcrun devicectl device process launch --device "$DEVICE_ID" "$BUNDLE_ID" || {
  echo "App installed. On first install with a free Personal Team:"
  echo "  On iPhone open Settings -> General -> VPN & Device Management -> Trust your Apple ID, then open HalideArk."
}
