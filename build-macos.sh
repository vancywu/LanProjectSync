#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REWRITE_ROOT="$SCRIPT_DIR/rewrite"
VERSION_FILE="$REWRITE_ROOT/VERSION"
PLIST_TEMPLATE="$SCRIPT_DIR/macos/Info.plist.tmpl"

resolve_file_abs() {
  local p="$1"
  local dir base
  dir="$(cd "$(dirname "$p")" && pwd)"
  base="$(basename "$p")"
  printf '%s/%s\n' "$dir" "$base"
}

SKIP_TESTS=0
SKIP_FRONTEND_BUILD=0
SKIP_SELFTEST=0
BUILD_DMG=1
BUILD_UPDATE_ZIP=1
KEEP_APP=0
NO_NETBIRD=0
VERSION=""
SEQUENCE=""
DESTINATION=""
UPDATE_PUBLIC_KEY_PATH="${UPDATE_PUBLIC_KEY_PATH:-}"
PRIVATE_KEY_PATH="${UPDATE_PRIVATE_KEY_PATH:-}"
RELEASE_NOTES=""
SIGN_IDENTITY="${APPLE_SIGN_IDENTITY:--}"
NOTARIZE=0
NOTARY_PROFILE="${APPLE_NOTARY_PROFILE:-}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --skip-tests)
      SKIP_TESTS=1
      shift
      ;;
    --skip-frontend-build)
      SKIP_FRONTEND_BUILD=1
      shift
      ;;
    --skip-selftest)
      SKIP_SELFTEST=1
      shift
      ;;
    --dmg)
      BUILD_DMG=1
      shift
      ;;
    --no-dmg)
      BUILD_DMG=0
      shift
      ;;
    --update-zip)
      BUILD_UPDATE_ZIP=1
      shift
      ;;
    --no-update-zip)
      BUILD_UPDATE_ZIP=0
      shift
      ;;
    --keep-app)
      KEEP_APP=1
      shift
      ;;
    --no-netbird)
      NO_NETBIRD=1
      shift
      ;;
    --version)
      if [[ $# -lt 2 ]]; then
        echo "--version 需要版本号参数" >&2
        exit 1
      fi
      VERSION="$2"
      shift 2
      ;;
    --version=*)
      VERSION="${1#*=}"
      shift
      ;;
    --sequence)
      if [[ $# -lt 2 ]]; then
        echo "--sequence 需要发布序号参数" >&2
        exit 1
      fi
      SEQUENCE="$2"
      shift 2
      ;;
    --sequence=*)
      SEQUENCE="${1#*=}"
      shift
      ;;
    --destination)
      if [[ $# -lt 2 ]]; then
        echo "--destination 需要输出目录参数" >&2
        exit 1
      fi
      DESTINATION="$2"
      shift 2
      ;;
    --destination=*)
      DESTINATION="${1#*=}"
      shift
      ;;
    --update-public-key)
      if [[ $# -lt 2 ]]; then
        echo "--update-public-key 需要公钥文件路径参数" >&2
        exit 1
      fi
      UPDATE_PUBLIC_KEY_PATH="$2"
      shift 2
      ;;
    --update-public-key=*)
      UPDATE_PUBLIC_KEY_PATH="${1#*=}"
      shift
      ;;
    --private-key)
      if [[ $# -lt 2 ]]; then
        echo "--private-key 需要私钥文件路径参数" >&2
        exit 1
      fi
      PRIVATE_KEY_PATH="$2"
      shift 2
      ;;
    --private-key=*)
      PRIVATE_KEY_PATH="${1#*=}"
      shift
      ;;
    --notes)
      if [[ $# -lt 2 ]]; then
        echo "--notes 需要更新说明参数" >&2
        exit 1
      fi
      RELEASE_NOTES="$2"
      shift 2
      ;;
    --notes=*)
      RELEASE_NOTES="${1#*=}"
      shift
      ;;
    --sign-identity)
      if [[ $# -lt 2 ]]; then
        echo "--sign-identity 需要证书名称参数" >&2
        exit 1
      fi
      SIGN_IDENTITY="$2"
      shift 2
      ;;
    --sign-identity=*)
      SIGN_IDENTITY="${1#*=}"
      shift
      ;;
    --notarize)
      NOTARIZE=1
      shift
      ;;
    --notary-profile)
      if [[ $# -lt 2 ]]; then
        echo "--notary-profile 需要钥匙串配置名称参数" >&2
        exit 1
      fi
      NOTARY_PROFILE="$2"
      shift 2
      ;;
    --notary-profile=*)
      NOTARY_PROFILE="${1#*=}"
      shift
      ;;
    *)
      echo "未知参数: $1" >&2
      exit 1
      ;;
  esac
done

if [[ "$NOTARIZE" -eq 1 ]]; then
  if [[ -z "$SIGN_IDENTITY" || "$SIGN_IDENTITY" == "-" ]]; then
    echo "公证需要先通过 --sign-identity 或 APPLE_SIGN_IDENTITY 指定 Developer ID 证书" >&2
    exit 1
  fi
  if [[ -z "$NOTARY_PROFILE" ]]; then
    echo "公证需要通过 --notary-profile 或 APPLE_NOTARY_PROFILE 指定 keychain profile" >&2
    exit 1
  fi
fi

if [[ ! -f "$VERSION_FILE" ]]; then
  echo "缺少版本文件: $VERSION_FILE" >&2
  exit 1
fi

if [[ -z "$VERSION" ]]; then
  VERSION="$(awk -F= '/^[[:space:]]*version[[:space:]]*=/{gsub(/^[[:space:]]+|[[:space:]]+$/, "", $2); print $2; exit}' "$VERSION_FILE")"
fi
if [[ -z "$SEQUENCE" ]]; then
  SEQUENCE="$(awk -F= '/^[[:space:]]*sequence[[:space:]]*=/{gsub(/^[[:space:]]+|[[:space:]]+$/, "", $2); print $2; exit}' "$VERSION_FILE")"
fi
if [[ -z "$VERSION" || -z "$SEQUENCE" ]]; then
  echo "无法解析版本或发布序号: $VERSION_FILE" >&2
  exit 1
fi

echo "版本 $VERSION (序号 $SEQUENCE) · 来源 rewrite/VERSION"

if [[ -n "$UPDATE_PUBLIC_KEY_PATH" ]]; then
  if [[ ! -f "$UPDATE_PUBLIC_KEY_PATH" ]]; then
    echo "缺少更新验签公钥文件: $UPDATE_PUBLIC_KEY_PATH" >&2
    exit 1
  fi
  UPDATE_PUBLIC_KEY_PATH="$(resolve_file_abs "$UPDATE_PUBLIC_KEY_PATH")"
fi

if [[ -n "$PRIVATE_KEY_PATH" ]]; then
  if [[ ! -f "$PRIVATE_KEY_PATH" ]]; then
    echo "缺少更新签名私钥文件: $PRIVATE_KEY_PATH" >&2
    exit 1
  fi
  if [[ "$BUILD_UPDATE_ZIP" -eq 0 ]]; then
    echo "指定 --private-key 签发更新清单时不能启用 --no-update-zip" >&2
    exit 1
  fi
  PRIVATE_KEY_PATH="$(resolve_file_abs "$PRIVATE_KEY_PATH")"
fi

if [[ -z "$DESTINATION" ]]; then
  DESTINATION="$SCRIPT_DIR/../releases/$VERSION"
fi
mkdir -p "$DESTINATION"
DEST_DIR="$(cd "$DESTINATION" && pwd)"

for cmd in go npm codesign base64; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "缺少构建工具: $cmd" >&2
    exit 1
  fi
done

if [[ ! -f "$REWRITE_ROOT/build/appicon.png" ]]; then
  if ! command -v sips >/dev/null 2>&1; then
    echo "缺少构建工具: sips（用于生成 appicon.png）" >&2
    exit 1
  fi
  if [[ ! -f "$SCRIPT_DIR/app.ico" ]]; then
    echo "缺少应用图标源文件: $SCRIPT_DIR/app.ico" >&2
    exit 1
  fi
  mkdir -p "$REWRITE_ROOT/build"
  sips -s format png -z 256 256 "$SCRIPT_DIR/app.ico" --out "$REWRITE_ROOT/build/appicon.png" >/dev/null
fi

if [[ "$BUILD_DMG" -eq 1 ]] && ! command -v hdiutil >/dev/null 2>&1; then
  echo "缺少构建工具: hdiutil" >&2
  exit 1
fi
if [[ "$BUILD_UPDATE_ZIP" -eq 1 || "$NOTARIZE" -eq 1 ]] && ! command -v ditto >/dev/null 2>&1; then
  echo "缺少构建工具: ditto" >&2
  exit 1
fi
if [[ "$NOTARIZE" -eq 1 ]] && ! command -v xcrun >/dev/null 2>&1; then
  echo "缺少构建工具: xcrun" >&2
  exit 1
fi

GOPATH_BIN="$(go env GOPATH)/bin"
if [[ ":$PATH:" != *":$GOPATH_BIN:"* ]]; then
  export PATH="$GOPATH_BIN:$PATH"
fi

if ! command -v wails >/dev/null 2>&1; then
  echo "未找到 wails，正在安装 Wails v2.15.0..." >&2
  go install github.com/wailsapp/wails/v2/cmd/wails@v2.15.0
fi

mkdir -p "$REWRITE_ROOT/build/darwin"
sed \
  -e "s/__VERSION__/$VERSION/g" \
  -e "s/__SEQUENCE__/$SEQUENCE/g" \
  "$PLIST_TEMPLATE" > "$REWRITE_ROOT/build/darwin/Info.plist"

LDFLAGS="-s -w -X main.appVersion=$VERSION -X main.releaseSequence=$SEQUENCE"
if [[ -n "$UPDATE_PUBLIC_KEY_PATH" ]]; then
  UPDATE_PUBLIC_KEY_B64="$(base64 < "$UPDATE_PUBLIC_KEY_PATH" | tr -d '\r\n')"
  if [[ -z "$UPDATE_PUBLIC_KEY_B64" ]]; then
    echo "更新验签公钥内容为空: $UPDATE_PUBLIC_KEY_PATH" >&2
    exit 1
  fi
  LDFLAGS="$LDFLAGS -X main.updatePublicKey=$UPDATE_PUBLIC_KEY_B64"
  echo "已加载更新验签公钥: $UPDATE_PUBLIC_KEY_PATH"
fi
WAILS_ARGS=(build -clean -skipbindings -m -platform darwin/arm64 -ldflags "$LDFLAGS")
if [[ "$NO_NETBIRD" -eq 1 ]]; then
  WAILS_ARGS+=(-tags nonetbird)
fi
if [[ "$SKIP_FRONTEND_BUILD" -eq 1 ]]; then
  WAILS_ARGS+=(-s)
fi

VERIFY_DIR=""
DMG_STAGE=""
TEMP_NOTARY_ZIP=""
PUSHED_DIR=0
cleanup_trap() {
  if [[ -n "$VERIFY_DIR" ]]; then rm -rf "$VERIFY_DIR"; fi
  if [[ -n "$DMG_STAGE" ]]; then rm -rf "$DMG_STAGE"; fi
  if [[ -n "$TEMP_NOTARY_ZIP" ]]; then rm -f "$TEMP_NOTARY_ZIP"; fi
  if [[ "$PUSHED_DIR" -eq 1 ]]; then popd >/dev/null || true; fi
}
trap cleanup_trap EXIT

pushd "$REWRITE_ROOT" >/dev/null
PUSHED_DIR=1

wails "${WAILS_ARGS[@]}"

APP_BUNDLE="$REWRITE_ROOT/build/bin/GeneralStore.app"
if [[ ! -d "$APP_BUNDLE" ]]; then
  echo "未生成应用包: $APP_BUNDLE" >&2
  exit 1
fi

RESOURCES_DIST="$APP_BUNDLE/Contents/Resources/frontend/dist"
rm -rf "$RESOURCES_DIST"
mkdir -p "$RESOURCES_DIST"
cp -R "$REWRITE_ROOT/frontend/dist/." "$RESOURCES_DIST/"
cp "$REWRITE_ROOT/THIRD-PARTY-NOTICES.md" "$APP_BUNDLE/Contents/Resources/THIRD-PARTY-NOTICES.md"

CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -ldflags "-s -w" -o "$APP_BUNDLE/Contents/MacOS/GeneralStore-TermHost" ./cmd/termhost

if [[ "$SIGN_IDENTITY" == "-" ]]; then
  codesign --force --deep --sign - "$APP_BUNDLE"
else
  codesign --force --deep --options runtime --timestamp --sign "$SIGN_IDENTITY" "$APP_BUNDLE"
fi
codesign --verify --deep --strict "$APP_BUNDLE"

if [[ "$SKIP_TESTS" -eq 0 ]]; then
  if [[ "$NO_NETBIRD" -eq 1 ]]; then
    go test -tags nonetbird ./internal/engine ./internal/terminal ./internal/papilot ./internal/netbird ./internal/updater ./internal/hostinfo ./internal/app ./internal/agentapi ./internal/mcpserver
    go vet -tags nonetbird . ./internal/...
  else
    go test ./internal/engine ./internal/terminal ./internal/papilot ./internal/netbird ./internal/updater ./internal/hostinfo ./internal/app ./internal/agentapi ./internal/mcpserver
    go vet . ./internal/...
  fi
fi

if [[ "$SKIP_SELFTEST" -eq 0 ]]; then
  VERIFY_DIR="$(mktemp -d /tmp/GeneralStore-selftest.XXXXXX)"
  cp -R "$APP_BUNDLE" "$VERIFY_DIR/GeneralStore.app"
  "$VERIFY_DIR/GeneralStore.app/Contents/MacOS/GeneralStore" --self-test "$VERIFY_DIR/selftest.json"
  if ! grep -q '"ok":[[:space:]]*true' "$VERIFY_DIR/selftest.json"; then
    echo "自检未通过: $(cat "$VERIFY_DIR/selftest.json")" >&2
    exit 1
  fi
fi

UPDATE_ZIP_PATH=""
if [[ "$BUILD_UPDATE_ZIP" -eq 1 ]]; then
  UPDATE_ZIP_PATH="$DEST_DIR/GeneralStore-darwin-arm64.zip"
  rm -f "$UPDATE_ZIP_PATH"
  ditto -c -k --sequesterRsrc --keepParent "$APP_BUNDLE" "$UPDATE_ZIP_PATH"
  echo "更新包构建完成: $UPDATE_ZIP_PATH"
fi

DMG_PATH=""
if [[ "$BUILD_DMG" -eq 1 ]]; then
  DMG_STAGE="$(mktemp -d /tmp/GeneralStore-dmg.XXXXXX)"
  DMG_PATH="$DEST_DIR/GeneralStore-$VERSION-darwin-arm64.dmg"
  rm -f "$DMG_PATH"
  cp -R "$APP_BUNDLE" "$DMG_STAGE/GeneralStore.app"
  ln -s /Applications "$DMG_STAGE/Applications"
  hdiutil create -volname "GeneralStore" -srcfolder "$DMG_STAGE" -ov -format UDZO "$DMG_PATH"
  rm -rf "$DMG_STAGE"
  DMG_STAGE=""
  if [[ "$SIGN_IDENTITY" != "-" ]]; then
    codesign --force --timestamp --sign "$SIGN_IDENTITY" "$DMG_PATH"
  fi
  echo "DMG 构建完成: $DMG_PATH"
fi

if [[ "$NOTARIZE" -eq 1 ]]; then
  NOTARIZE_TARGET=""
  if [[ -n "$DMG_PATH" && -f "$DMG_PATH" ]]; then
    NOTARIZE_TARGET="$DMG_PATH"
  elif [[ -n "$UPDATE_ZIP_PATH" && -f "$UPDATE_ZIP_PATH" ]]; then
    NOTARIZE_TARGET="$UPDATE_ZIP_PATH"
  else
    TEMP_NOTARY_ZIP="$(mktemp -u /tmp/GeneralStore-notary.XXXXXX.zip)"
    ditto -c -k --sequesterRsrc --keepParent "$APP_BUNDLE" "$TEMP_NOTARY_ZIP"
    NOTARIZE_TARGET="$TEMP_NOTARY_ZIP"
  fi
  xcrun notarytool submit "$NOTARIZE_TARGET" --keychain-profile "$NOTARY_PROFILE" --wait
  xcrun stapler staple "$APP_BUNDLE"
  if [[ -n "$DMG_PATH" && -f "$DMG_PATH" ]]; then
    xcrun stapler staple "$DMG_PATH"
  fi
  if [[ "$BUILD_UPDATE_ZIP" -eq 1 && -n "$UPDATE_ZIP_PATH" ]]; then
    rm -f "$UPDATE_ZIP_PATH"
    ditto -c -k --sequesterRsrc --keepParent "$APP_BUNDLE" "$UPDATE_ZIP_PATH"
    echo "公证更新包已刷新: $UPDATE_ZIP_PATH"
  fi
fi

MANIFEST_PATH=""
if [[ -n "$PRIVATE_KEY_PATH" && "$BUILD_UPDATE_ZIP" -eq 1 && -n "$UPDATE_ZIP_PATH" ]]; then
  MANIFEST_PATH="$DEST_DIR/update-manifest-darwin-arm64.json"
  go run ./cmd/release \
    -platform darwin \
    -arch arm64 \
    -asset "$UPDATE_ZIP_PATH" \
    -version "$VERSION" \
    -sequence "$SEQUENCE" \
    -notes "$RELEASE_NOTES" \
    -private "$PRIVATE_KEY_PATH" \
    -out "$MANIFEST_PATH"
  chmod 644 "$MANIFEST_PATH"
  if [[ -n "$UPDATE_PUBLIC_KEY_PATH" ]]; then
    go run ./cmd/release-verifier \
      -exe "$UPDATE_ZIP_PATH" \
      -app-exe "$APP_BUNDLE/Contents/MacOS/GeneralStore" \
      -manifest "$MANIFEST_PATH" \
      -public-key "$UPDATE_PUBLIC_KEY_PATH" \
      -version "$VERSION" \
      -sequence "$SEQUENCE"
  fi
fi

if [[ "$KEEP_APP" -eq 0 ]]; then
  rm -rf "$APP_BUNDLE" "$REWRITE_ROOT/build"
  if [[ "$SKIP_FRONTEND_BUILD" -eq 0 ]]; then
    rm -rf "$REWRITE_ROOT/frontend/dist"
  fi
  echo "已清理松散 .app 与构建中间产物"
else
  echo "已保留应用包: $APP_BUNDLE"
fi

echo "构建完成: $DEST_DIR"
