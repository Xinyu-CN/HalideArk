#!/usr/bin/env zsh
set -euo pipefail

# Build, sign, install, and launch HalideArkApp directly on a connected physical iPhone
# using Apple's official xcodebuild + CoreDevice devicectl toolchain.
# This also works when the connected iPhone runs a newer iOS version (for example iOS 27.3)
# than the installed Xcode GUI debugger disk image (for example Xcode 26.6).

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
IOS_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
export DEVELOPER_DIR="${DEVELOPER_DIR:-/Applications/Xcode.app/Contents/Developer}"

TEAM_ID="${DEVELOPMENT_TEAM:-}"
BUNDLE_ID="${PRODUCT_BUNDLE_IDENTIFIER:-com.halideark.app}"
DEVICE_ID="${IPHONE_DEVICE_ID:-}"
CONFIG="Release"

usage() {
  cat <<'EOF'
Usage: ./ios/scripts/install_to_iphone.sh --team <APPLE_TEAM_ID> [--bundle-id <id>] [--device <udid-or-name>] [--debug]

Options:
  --team <id>       10-character Apple Developer Team ID (or set DEVELOPMENT_TEAM env var).
  --bundle-id <id>  Bundle identifier (default: com.halideark.app; override for Personal Team if needed).
  --device <id>     Target iPhone CoreDevice identifier, UDID, or name (auto-detected if omitted).
  --debug           Build Debug configuration instead of Release.
  -h, --help        Show this help message.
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

if [[ -z "$TEAM_ID" ]]; then
  echo "Error: Apple Development Team ID is required (--team <TEAM_ID> or DEVELOPMENT_TEAM)." >&2
  echo "Tip: Open Xcode -> Settings -> Accounts to sign in with your Apple ID, then find your Team ID via:" >&2
  echo "  security find-identity -v -p codesigning" >&2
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
        state = conn.get("tunnelState") or conn.get("pairingState") or ""
        score = 2 if conn.get("pairingState") == "paired" else 1
        candidates.append((score, d.get("identifier", ""), props.get("name", ""), props.get("osVersionNumber", ""), state))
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

SYMROOT_DIR="$IOS_DIR/.derivedData/DeviceProducts"
OBJROOT_DIR="$IOS_DIR/.derivedData/DeviceIntermediates"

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
  echo "App installed. If launch was blocked on first install with a free Personal Team:"
  echo "  On iPhone open Settings -> General -> VPN & Device Management -> Trust your Apple ID, then open HalideArk."
}
