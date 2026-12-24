#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

ARCH="arm64"
VERSION="$(node -p 'JSON.parse(require("fs").readFileSync("mygo.json","utf8")).version')"
SIGN_IDENTITY="-"
OUT_DIR="dist"
SKIP_DMG=0
REQUIRE_DMG=0
SKIP_FRONTEND=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch)
      ARCH="$2"
      shift 2
      ;;
    --version)
      VERSION="${2#v}"
      shift 2
      ;;
    --sign)
      SIGN_IDENTITY="$2"
      shift 2
      ;;
    --out-dir)
      OUT_DIR="$2"
      shift 2
      ;;
    --skip-dmg)
      SKIP_DMG=1
      shift
      ;;
    --require-dmg)
      REQUIRE_DMG=1
      shift
      ;;
    --skip-frontend)
      SKIP_FRONTEND=1
      shift
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

if [[ "$ARCH" != "arm64" && "$ARCH" != "amd64" ]]; then
  echo "Unsupported --arch: $ARCH (expected arm64 or amd64)" >&2
  exit 1
fi

COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo dev)"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X vibe-key-studio/internal/app.Version=${VERSION} -X vibe-key-studio/internal/app.Commit=${COMMIT} -X vibe-key-studio/internal/app.BuildDate=${BUILD_DATE}"

echo "==> Packaging Vibe Key Studio v${VERSION} (darwin/${ARCH}, commit ${COMMIT})"

if [[ "$SKIP_FRONTEND" -eq 0 ]]; then
  npm --prefix frontend run build
fi

# 1. Build signed .app bundle via mygo (skipping mygo's internal dmg so we produce clean release names in dist/)
CGO_ENABLED=0 go tool mygo build \
  -platform "darwin/${ARCH}" \
  -version "${VERSION}" \
  -sign "${SIGN_IDENTITY}" \
  -skip-build-command \
  -skip-dmg

APP_PATH="build/darwin-${ARCH}/Vibe Key Studio.app"
BIN_PATH="${APP_PATH}/Contents/MacOS/Vibe Key Studio"
PLIST_PATH="${APP_PATH}/Contents/Info.plist"

if [[ ! -d "$APP_PATH" ]]; then
  echo "Expected app bundle missing: $APP_PATH" >&2
  exit 1
fi

# 2. Re-compile main binary with version/commit ldflags (still embeds frontend/dist via main.go //go:embed)
CGO_ENABLED=0 GOOS=darwin GOARCH="${ARCH}" go build -ldflags "${LDFLAGS}" -o "${BIN_PATH}" .

# Ensure CFBundleShortVersionString and icon are present
/usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString ${VERSION}" "${PLIST_PATH}" 2>/dev/null || true
if [[ -f "assets/icon.icns" && ! -f "${APP_PATH}/Contents/Resources/AppIcon.icns" && ! -f "${APP_PATH}/Contents/Resources/icon.icns" ]]; then
  mkdir -p "${APP_PATH}/Contents/Resources"
  cp "assets/icon.icns" "${APP_PATH}/Contents/Resources/AppIcon.icns"
  /usr/libexec/PlistBuddy -c "Set :CFBundleIconFile AppIcon" "${PLIST_PATH}" 2>/dev/null || \
    /usr/libexec/PlistBuddy -c "Add :CFBundleIconFile string AppIcon" "${PLIST_PATH}"
fi

# Re-sign the bundle after stamping binary/plist
if [[ "$SIGN_IDENTITY" == "-" ]]; then
  codesign --force --deep --sign - "${APP_PATH}"
else
  codesign --force --deep --options runtime --timestamp --sign "${SIGN_IDENTITY}" "${APP_PATH}"
fi

# 3. Verify bundle metadata & binary architecture
echo "==> Verifying ${APP_PATH}"
file "${BIN_PATH}"
codesign -dv "${APP_PATH}" 2>&1 | head -n 6
/usr/libexec/PlistBuddy -c "Print :CFBundleIdentifier" "${PLIST_PATH}"
/usr/libexec/PlistBuddy -c "Print :CFBundleShortVersionString" "${PLIST_PATH}"
/usr/libexec/PlistBuddy -c "Print :CFBundleIconFile" "${PLIST_PATH}"
/usr/libexec/PlistBuddy -c "Print :LSUIElement" "${PLIST_PATH}"

# 4. Prepare release artifacts in OUT_DIR
mkdir -p "${OUT_DIR}"

ZIP_NAME="Vibe-Key-Studio-${VERSION}-darwin-${ARCH}.zip"
ZIP_PATH="${OUT_DIR}/${ZIP_NAME}"
rm -f "${ZIP_PATH}"
ditto -c -k --sequesterRsrc --keepParent "${APP_PATH}" "${ZIP_PATH}"
echo "==> Created ${ZIP_PATH}"

PROBE_NAME="au05-probe-${VERSION}-darwin-${ARCH}"
PROBE_PATH="${OUT_DIR}/${PROBE_NAME}"
CGO_ENABLED=0 GOOS=darwin GOARCH="${ARCH}" go build -ldflags "-s -w" -o "${PROBE_PATH}" ./cmd/au05-probe
echo "==> Created ${PROBE_PATH}"

# 5. Optional DMG with /Applications symlink
DMG_NAME="Vibe-Key-Studio-${VERSION}-darwin-${ARCH}.dmg"
DMG_PATH="${OUT_DIR}/${DMG_NAME}"
if [[ "$SKIP_DMG" -eq 0 ]]; then
  STAGE_DIR="$(mktemp -d)"
  trap 'rm -rf "$STAGE_DIR"' EXIT
  cp -R "${APP_PATH}" "${STAGE_DIR}/Vibe Key Studio.app"
  ln -s /Applications "${STAGE_DIR}/Applications"
  rm -f "${DMG_PATH}"
  if hdiutil create -volname "Vibe Key Studio" -srcfolder "${STAGE_DIR}" -ov -format UDZO "${DMG_PATH}" >/dev/null 2>&1; then
    if [[ "$SIGN_IDENTITY" != "-" ]]; then
      codesign --force --timestamp --sign "${SIGN_IDENTITY}" "${DMG_PATH}"
    fi
    echo "==> Created ${DMG_PATH}"
  else
    rm -f "${DMG_PATH}"
    if [[ "$REQUIRE_DMG" -eq 1 ]]; then
      echo "ERROR: hdiutil failed to create ${DMG_PATH}" >&2
      exit 1
    fi
    echo "WARN: hdiutil unavailable in this environment; skipped ${DMG_NAME} (zip artifact still created)."
  fi
fi

# 6. Write/refresh SHA256SUMS.txt
(
  cd "${OUT_DIR}"
  rm -f SHA256SUMS.txt
  shasum -a 256 Vibe-Key-Studio-* au05-probe-* > SHA256SUMS.txt
)
echo "==> Updated ${OUT_DIR}/SHA256SUMS.txt"
cat "${OUT_DIR}/SHA256SUMS.txt"
