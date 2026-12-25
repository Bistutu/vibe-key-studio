#!/usr/bin/env bash
set -euo pipefail
shopt -s nullglob

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

ARCH="arm64"
VERSION="$(node -p 'JSON.parse(require("fs").readFileSync("mygo.json","utf8")).version')"
SIGN_IDENTITY="-"
OUT_DIR="dist"
SKIP_DMG=0
REQUIRE_DMG=0
SKIP_FRONTEND=0
NOTARIZE=0
NOTARY_ZIP=""
STAGE_DIR=""

cleanup_temp() {
  if [[ -n "$NOTARY_ZIP" ]]; then
    rm -f "$NOTARY_ZIP"
  fi
  if [[ -n "$STAGE_DIR" ]]; then
    rm -rf "$STAGE_DIR"
  fi
}
trap cleanup_temp EXIT

require_arg() {
  if [[ "$1" -lt 2 ]]; then
    echo "ERROR: Missing value for option $2" >&2
    exit 1
  fi
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch)
      require_arg $# "$1"
      ARCH="$2"
      shift 2
      ;;
    --version)
      require_arg $# "$1"
      VERSION="${2#v}"
      shift 2
      ;;
    --sign)
      require_arg $# "$1"
      SIGN_IDENTITY="$2"
      shift 2
      ;;
    --out-dir)
      require_arg $# "$1"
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
    --notarize)
      NOTARIZE=1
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
ENTITLEMENTS_PATH="${ROOT_DIR}/assets/entitlements.plist"

echo "==> Packaging Vibe Key Studio v${VERSION} (darwin/${ARCH}, commit ${COMMIT})"

if [[ "$SKIP_FRONTEND" -eq 0 ]]; then
  npm --prefix frontend run build
fi

# 1. Build .app bundle via mygo (skipping mygo's internal dmg so we produce clean release names in dist/)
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

# 2. Re-compile main binary with version/commit ldflags (embeds frontend/dist via main.go //go:embed)
CGO_ENABLED=0 GOOS=darwin GOARCH="${ARCH}" go build -ldflags "${LDFLAGS}" -o "${BIN_PATH}" .

# Ensure CFBundleShortVersionString and icon are present
/usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString ${VERSION}" "${PLIST_PATH}" 2>/dev/null || true
if [[ -f "assets/icon.icns" && ! -f "${APP_PATH}/Contents/Resources/AppIcon.icns" && ! -f "${APP_PATH}/Contents/Resources/icon.icns" ]]; then
  mkdir -p "${APP_PATH}/Contents/Resources"
  cp "assets/icon.icns" "${APP_PATH}/Contents/Resources/AppIcon.icns"
  /usr/libexec/PlistBuddy -c "Set :CFBundleIconFile AppIcon" "${PLIST_PATH}" 2>/dev/null || \
    /usr/libexec/PlistBuddy -c "Add :CFBundleIconFile string AppIcon" "${PLIST_PATH}"
fi

# Inside-out code signing (avoid Apple-deprecated --deep; attach Hardened Runtime entitlements for Developer ID)
if [[ "$SIGN_IDENTITY" == "-" ]]; then
  codesign --force --sign - "${BIN_PATH}"
  codesign --force --sign - "${APP_PATH}"
else
  SIGN_ARGS=(--force --options runtime --timestamp --sign "${SIGN_IDENTITY}")
  if [[ -f "${ENTITLEMENTS_PATH}" ]]; then
    SIGN_ARGS+=(--entitlements "${ENTITLEMENTS_PATH}")
  fi
  codesign "${SIGN_ARGS[@]}" "${BIN_PATH}"
  codesign "${SIGN_ARGS[@]}" "${APP_PATH}"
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

# Optional pre-packaging .app notarization + stapling so BOTH .zip and .dmg contain a notarized/stapled .app
if [[ "$NOTARIZE" -eq 1 && "$SIGN_IDENTITY" != "-" && -n "${APPLE_NOTARY_APPLE_ID:-}" && -n "${APPLE_NOTARY_PASSWORD:-}" && -n "${APPLE_TEAM_ID:-}" ]]; then
  NOTARY_ZIP="$(mktemp -u "${TMPDIR:-/tmp}/vibe-key-notary-XXXXXX.zip")"
  ditto -c -k --sequesterRsrc --keepParent "${APP_PATH}" "${NOTARY_ZIP}"
  xcrun notarytool submit "${NOTARY_ZIP}" \
    --apple-id "${APPLE_NOTARY_APPLE_ID}" \
    --password "${APPLE_NOTARY_PASSWORD}" \
    --team-id "${APPLE_TEAM_ID}" \
    --wait
  rm -f "${NOTARY_ZIP}"
  xcrun stapler staple "${APP_PATH}"
  echo "==> Notarized and stapled ${APP_PATH}"
fi

ZIP_NAME="Vibe-Key-Studio-${VERSION}-darwin-${ARCH}.zip"
ZIP_PATH="${OUT_DIR}/${ZIP_NAME}"
rm -f "${ZIP_PATH}"
ditto -c -k --sequesterRsrc --keepParent "${APP_PATH}" "${ZIP_PATH}"
echo "==> Created ${ZIP_PATH}"

PROBE_NAME="au05-probe-${VERSION}-darwin-${ARCH}"
PROBE_PATH="${OUT_DIR}/${PROBE_NAME}"
CGO_ENABLED=0 GOOS=darwin GOARCH="${ARCH}" go build -ldflags "-s -w" -o "${PROBE_PATH}" ./cmd/au05-probe
if [[ "$SIGN_IDENTITY" != "-" ]]; then
  codesign --force --options runtime --timestamp --sign "${SIGN_IDENTITY}" "${PROBE_PATH}"
fi
echo "==> Created ${PROBE_PATH}"

# 5. Optional DMG with /Applications symlink (retry on transient hdiutil resource-busy errors)
DMG_NAME="Vibe-Key-Studio-${VERSION}-darwin-${ARCH}.dmg"
DMG_PATH="${OUT_DIR}/${DMG_NAME}"
if [[ "$SKIP_DMG" -eq 0 ]]; then
  STAGE_DIR="$(mktemp -d)"
  ditto --noclone "${APP_PATH}" "${STAGE_DIR}/Vibe Key Studio.app"
  ln -s /Applications "${STAGE_DIR}/Applications"
  rm -f "${DMG_PATH}"

  DMG_OK=0
  DMG_ERR=""
  for attempt in 1 2 3; do
    if [[ "$attempt" -eq 1 ]]; then
      if DMG_ERR="$(hdiutil create -volname "Vibe Key Studio" -srcfolder "${STAGE_DIR}" -ov -format UDZO "${DMG_PATH}" 2>&1)"; then
        DMG_OK=1
        break
      fi
    else
      if DMG_ERR="$(hdiutil create -volname "Vibe Key Studio" -fs APFS -srcfolder "${STAGE_DIR}" -ov -format UDZO "${DMG_PATH}" 2>&1)"; then
        DMG_OK=1
        break
      fi
    fi
    rm -f "${DMG_PATH}"
    sleep 2
  done

  if [[ "$DMG_OK" -eq 1 ]]; then
    if [[ "$SIGN_IDENTITY" != "-" ]]; then
      codesign --force --timestamp --sign "${SIGN_IDENTITY}" "${DMG_PATH}"
      if [[ "$NOTARIZE" -eq 1 && -n "${APPLE_NOTARY_APPLE_ID:-}" && -n "${APPLE_NOTARY_PASSWORD:-}" && -n "${APPLE_TEAM_ID:-}" ]]; then
        xcrun notarytool submit "${DMG_PATH}" \
          --apple-id "${APPLE_NOTARY_APPLE_ID}" \
          --password "${APPLE_NOTARY_PASSWORD}" \
          --team-id "${APPLE_TEAM_ID}" \
          --wait
        xcrun stapler staple "${DMG_PATH}"
      fi
    fi
    echo "==> Created ${DMG_PATH}"
  else
    rm -f "${DMG_PATH}"
    if [[ "$REQUIRE_DMG" -eq 1 ]]; then
      echo "ERROR: hdiutil failed to create ${DMG_PATH}: ${DMG_ERR}" >&2
      exit 1
    fi
    echo "WARN: hdiutil unavailable in this environment; skipped ${DMG_NAME} (zip artifact still created)."
  fi
fi

# 6. Write/refresh version-scoped SHA256SUMS.txt
(
  cd "${OUT_DIR}"
  rm -f SHA256SUMS.txt
  files=( "Vibe-Key-Studio-${VERSION}-"* "au05-probe-${VERSION}-"* )
  if [[ "${#files[@]}" -gt 0 ]]; then
    shasum -a 256 "${files[@]}" > SHA256SUMS.txt
  fi
)
echo "==> Updated ${OUT_DIR}/SHA256SUMS.txt"
cat "${OUT_DIR}/SHA256SUMS.txt"
