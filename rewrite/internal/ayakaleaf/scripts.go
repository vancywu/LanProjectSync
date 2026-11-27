package ayakaleaf

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func probeScript() string {
	return `set +e
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
command -v git >/dev/null 2>&1 && echo git=1 || echo git=0
command -v docker >/dev/null 2>&1 && echo docker_installed=1 || echo docker_installed=0
docker compose version >/dev/null 2>&1 && echo compose=1 || echo compose=0
docker info >/dev/null 2>&1 && echo daemon=1 || echo daemon=0
[ -d "$ROOT/.git" ] && echo toolkit=1 || echo toolkit=0
[ -f "$ROOT/config/version" ] && echo installed=1 || echo installed=0
if [ -f "$ROOT/config/version" ]; then printf 'version='; tr -d '\r\n' < "$ROOT/config/version"; printf '\n'; fi
if [ -f "$ROOT/config/overleaf.rc" ]; then
  sed -n 's/^OVERLEAF_PORT=//p' "$ROOT/config/overleaf.rc" | head -n1 | sed 's/^/port=/'
  sed -n 's/^OVERLEAF_LISTEN_IP=//p' "$ROOT/config/overleaf.rc" | head -n1 | grep -q '^0\.0\.0\.0$' && echo lan=1 || echo lan=0
fi
if [ -f "$ROOT/bin/docker-compose" ] && docker info >/dev/null 2>&1; then
  cd "$ROOT" && running=$(bash ./bin/docker-compose ps -q 2>/dev/null | wc -l | tr -d ' ')
  [ "${running:-0}" -gt 0 ] && echo running=1 || echo running=0
else echo running=0; fi
if [ -d "$BASE/backups" ]; then find "$BASE/backups" -maxdepth 1 -type f -name 'ayakaleaf-*.tar.gz' -printf 'backup=%f\n' 2>/dev/null; fi`
}

func installScript(version string, port int, lan bool) string {
	listen := "127.0.0.1"
	if lan {
		listen = "0.0.0.0"
	}
	return `set -euo pipefail
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$BASE/toolkit"
RETAINED="$BASE/retained"
STAGE=""
[ ! -L "$BASE" ] || { echo 'Ayakaleaf data directory is a symlink; refusing to continue.' >&2; exit 1; }
mkdir -p "$BASE"
if [ -L "$ROOT" ]; then echo 'Toolkit directory is a symlink; refusing to continue.' >&2; exit 1; fi
if [ -d "$ROOT/.git" ]; then
  TOOLKIT="$ROOT"
elif [ -e "$ROOT" ]; then
  echo 'Toolkit directory already exists but is not a Git checkout; refusing to overwrite it.' >&2
  exit 1
else
  STAGE=$(mktemp -d "$BASE/.toolkit-install.XXXXXX")
  trap 'if [ -n "${STAGE:-}" ] && [ -d "$STAGE" ]; then rm -rf -- "$STAGE"; fi' EXIT
  git clone --depth 1 ` + shellQuote(ToolkitURL) + ` "$STAGE"
  TOOLKIT="$STAGE"
fi
if [ -L "$RETAINED" ] || [ -L "$RETAINED/data" ] || [ -L "$RETAINED/config" ]; then
  echo 'Retained Ayakaleaf data contains a symlink; refusing to continue.' >&2
  exit 1
fi
for name in data config; do
  if [ -e "$RETAINED/$name" ] && [ ! -d "$RETAINED/$name" ]; then echo "Retained $name path is not a directory; refusing to continue." >&2; exit 1; fi
done
if [ -d "$RETAINED/data" ]; then
  if [ "$TOOLKIT" = "$ROOT" ] || [ -L "$TOOLKIT/data" ]; then echo 'Both retained and Toolkit data exist; refusing to merge them.' >&2; exit 1; fi
  rm -rf -- "$TOOLKIT/data"
  cp -a "$RETAINED/data" "$TOOLKIT/data"
fi
if [ -d "$RETAINED/config" ]; then
  if [ "$TOOLKIT" = "$ROOT" ]; then echo 'Retained configuration cannot be restored into an existing Toolkit checkout.' >&2; exit 1; fi
  [ ! -L "$TOOLKIT/config" ] || { echo 'Toolkit config directory is a symlink; refusing to continue.' >&2; exit 1; }
  rm -rf -- "$TOOLKIT/config"
  mkdir -p "$TOOLKIT/config"
  cp -a "$RETAINED/config/." "$TOOLKIT/config/"
fi
cd "$TOOLKIT"
if [ ! -f config/version ] && [ ! -f config/overleaf.rc ] && [ ! -f config/variables.env ]; then
  bash ./bin/init
elif [ ! -f config/version ] || [ ! -f config/overleaf.rc ] || [ ! -f config/variables.env ]; then
  echo 'Toolkit configuration is incomplete; refusing to overwrite it.' >&2
  exit 1
fi
set_kv() {
  file="$1"; key="$2"; value="$3"
  if grep -q "^${key}=" "$file"; then awk -v key="$key" '$0 !~ "^" key "=" { print }' "$file" > "$file.tmp" && mv "$file.tmp" "$file"; fi
  printf -v escaped '%q' "$value"
  printf '%s=%s\n' "$key" "$escaped" >> "$file"
}
set_env_kv() {
  file="$1"; key="$2"; value="${3//[$'\r\n']/}"
  if grep -q "^${key}=" "$file"; then awk -v key="$key" '$0 !~ "^" key "=" { print }' "$file" > "$file.tmp" && mv "$file.tmp" "$file"; fi
  printf '%s=%s\n' "$key" "$value" >> "$file"
}
set_kv config/overleaf.rc SERVER_PRO true
set_kv config/overleaf.rc OVERLEAF_LISTEN_IP ` + shellQuote(listen) + `
set_kv config/overleaf.rc OVERLEAF_PORT ` + strconv.Itoa(port) + `
set_kv config/overleaf.rc GIT_BRIDGE_ENABLED true
set_kv config/overleaf.rc SIBLING_CONTAINERS_ENABLED true
mkdir -p "$BASE/persistent/overleaf" "$BASE/persistent/mongo" "$BASE/persistent/redis" "$BASE/persistent/git-bridge"
set_kv config/overleaf.rc OVERLEAF_DATA_PATH "$BASE/persistent/overleaf"
set_kv config/overleaf.rc MONGO_DATA_PATH "$BASE/persistent/mongo"
set_kv config/overleaf.rc REDIS_DATA_PATH "$BASE/persistent/redis"
set_kv config/overleaf.rc GIT_BRIDGE_DATA_PATH "$BASE/persistent/git-bridge"
mkdir -p "$BASE/persistent/logs"
set_kv config/overleaf.rc OVERLEAF_LOG_PATH "$BASE/persistent/logs"
images=$(sed -En 's/^#?[[:space:]]*ALL_TEX_LIVE_DOCKER_IMAGES=//p' lib/config-seed/variables.env | head -n1 | tr -d '"' | tr -d '\r')
if [ -z "$images" ]; then echo 'Toolkit seed does not define sandbox TeX Live images.' >&2; exit 1; fi
image_names=$(printf '%s\n' "$images" | sed -E 's|ghcr\.io/ayaka-notes/texlive-full:([0-9]+)\.[0-9]+|TeX Live \1|g')
set_env_kv config/variables.env ALL_TEX_LIVE_DOCKER_IMAGES "$images"
set_env_kv config/variables.env ALL_TEX_LIVE_DOCKER_IMAGE_NAMES "$image_names"
first_image=${images%%,*}
set_env_kv config/variables.env TEX_LIVE_DOCKER_IMAGE "$first_image"
printf '%s\n' ` + shellQuote(version) + ` > config/version
mkdir -p "$BASE/backups"
if [ "$TOOLKIT" != "$ROOT" ]; then mv "$TOOLKIT" "$ROOT"; STAGE=""; fi
if [ -d "$RETAINED" ]; then
  rm -rf -- "$RETAINED/data" "$RETAINED/config"
  rmdir "$RETAINED" 2>/dev/null || true
fi
`
}

func cleanCacheScript() string {
	return `set -euo pipefail
systemctl enable --now docker.service docker.socket
docker info >/dev/null
docker builder prune --all --force --filter 'until=24h'`
}

func uninstallDockerScript() string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
for path in /var/lib/docker /var/lib/containerd /etc/docker; do
  [ ! -L "$path" ] || { echo "Docker data path is a symlink; refusing to remove it: $path" >&2; exit 1; }
done
if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1 && [ -f "$ROOT/bin/docker-compose" ]; then
  (cd "$ROOT" && bash ./bin/docker-compose down --remove-orphans)
fi
systemctl disable docker.socket docker.service containerd.service >/dev/null 2>&1 || true
systemctl stop docker.socket docker.service containerd.service >/dev/null 2>&1 || true
export DEBIAN_FRONTEND=noninteractive
apt-get purge -y docker.io docker-compose-v2 containerd runc
rm -rf -- /var/lib/docker /var/lib/containerd /etc/docker
rm -f -- /run/docker.sock
echo 'Docker Engine, Compose, containers, images, and Docker-managed volumes removed; Ayakaleaf project data, configuration, and backups were preserved.'`
}

func clearDependenciesScript() string {
	return `set -euo pipefail
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
PERSISTENT="$BASE/toolkit"
RETAINED="$BASE/retained"
systemctl enable --now docker.service docker.socket
[ "$PERSISTENT" = "$BASE/toolkit" ] || { echo 'Unexpected Toolkit path.' >&2; exit 1; }
[ ! -L "$BASE" ] && [ ! -L "$ROOT" ] && [ ! -L "$RETAINED" ] || { echo 'A managed directory is a symlink; refusing to continue.' >&2; exit 1; }
[ -d "$PERSISTENT/.git" ] || { echo 'Ayakaleaf Toolkit checkout was not found.' >&2; exit 1; }
[ -f "$ROOT/bin/docker-compose" ] || { echo 'Toolkit Docker Compose command was not found; refusing to remove dependencies.' >&2; exit 1; }
docker info >/dev/null
for name in data config; do
  [ ! -L "$PERSISTENT/$name" ] || { echo "Toolkit $name directory is a symlink; refusing to continue." >&2; exit 1; }
  if [ -e "$PERSISTENT/$name" ] && [ ! -d "$PERSISTENT/$name" ]; then echo "Toolkit $name path is not a directory; refusing to continue." >&2; exit 1; fi
  if [ -e "$RETAINED/$name" ] || [ -L "$RETAINED/$name" ]; then echo "Retained $name already exists; refusing to overwrite it." >&2; exit 1; fi
done
mkdir -p "$RETAINED"
(cd "$ROOT" && bash ./bin/docker-compose down --remove-orphans)
if [ -d "$PERSISTENT/data" ]; then mv "$PERSISTENT/data" "$RETAINED/data"; fi
if [ -d "$PERSISTENT/config" ]; then mv "$PERSISTENT/config" "$RETAINED/config"; fi
rm -rf -- "$PERSISTENT"
rmdir "$RETAINED" 2>/dev/null || true
echo 'Ayakaleaf Toolkit dependencies cleared; project data, configuration, and backups were preserved.'`
}

func clearImagesScript() string {
	stop := `if [ -e "$ROOT" ]; then
  [ ! -L "$ROOT" ] || { echo 'Toolkit directory is a symlink; refusing to continue.' >&2; exit 1; }
fi
if [ -d "$ROOT/.git" ] && [ -f "$ROOT/bin/docker-compose" ]; then
  (cd "$ROOT" && bash ./bin/docker-compose down --remove-orphans)
fi
`
	return `set -euo pipefail
set -f
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
systemctl enable --now docker.service docker.socket
[ ! -L "$BASE" ] || { echo 'Ayakaleaf data directory is a symlink; refusing to continue.' >&2; exit 1; }
docker info >/dev/null
` + stop + `images=$(docker image ls --format '{{.Repository}}:{{.Tag}}' | while IFS= read -r ref; do
  repo=${ref%:*}
  case "$repo" in
    "` + ImageName + `"|"` + GitBridgeImage + `"|ayaka-notes/texlive-full|*/ayaka-notes/texlive-full) printf '%s\n' "$ref" ;;
    *)
      for file in "$ROOT/config/variables.env" "$BASE/retained/config/variables.env"; do
        [ -f "$file" ] || continue
        while IFS= read -r line; do
          line=${line%$'\r'}
          case "$line" in
            ALL_TEX_LIVE_DOCKER_IMAGES=*|TEX_LIVE_DOCKER_IMAGE=*)
              value=$(printf '%s' "${line#*=}" | tr -d '"' | tr -d "'")
              value=${value//,/ }
              for configured in $value; do
                if [ "$configured" = "$ref" ]; then printf '%s\n' "$ref"; break 3; fi
              done
              ;;
          esac
        done < "$file"
      done
      ;;
  esac
done)
if [ -z "$images" ]; then echo 'No Ayakaleaf Pro, Git Bridge, or configured Ayakaleaf TeX Live images were found.'; exit 0; fi
failed=0
while IFS= read -r image; do
  [ -n "$image" ] || continue
  if ! docker image rm "$image"; then failed=1; fi
done <<< "$images"
if [ "$failed" -ne 0 ]; then echo 'Some images remain because Docker could not safely remove them, for example because another container still uses them.' >&2; exit 1; fi
echo 'Ayakaleaf Pro, Git Bridge, and Ayakaleaf TeX Live images cleared; shared MongoDB and Redis images were preserved.'`
}

func startScript() string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
systemctl enable --now docker.service docker.socket
cd "$ROOT"
SIBLING_CONTAINERS_PULL=false bash ./bin/up -d`
}

func pullCompileImagesScript() string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
systemctl enable --now docker.service docker.socket
cd "$ROOT"
SIBLING_CONTAINERS_PULL=true bash ./bin/up -d`
}

func stopScript() string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
  if [ -x "$ROOT/bin/stop" ] && [ -f "$ROOT/config/overleaf.rc" ]; then
    (cd "$ROOT" && bash ./bin/stop)
  fi
fi
systemctl disable --now docker.service docker.socket >/dev/null 2>&1 || true`
}

func setLANScript(listen string) string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
cd "$ROOT"
file=config/overleaf.rc
key=OVERLEAF_LISTEN_IP
if grep -q "^${key}=" "$file"; then sed -i "s|^${key}=.*|${key}=` + listen + `|" "$file"; else printf '\n%s=%s\n' "$key" ` + listen + ` >> "$file"; fi`
}

func pullScript(version string) string {
	return `set -euo pipefail
systemctl enable --now docker.service docker.socket
docker pull ` + ImageName + `:` + version + `
docker pull ` + GitBridgeImage + `:` + version
}

func setVersionScript(version string) string {
	return `set -euo pipefail
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
printf '%s\n' ` + shellQuote(version) + ` > "$ROOT/config/version"`
}

func backupStoppedScript(id string) string {
	if !backupPattern.MatchString(id) {
		return "false"
	}
	return `set -euo pipefail
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$BASE/toolkit"
[ ! -L "$BASE" ] && [ ! -L "$ROOT" ] && [ ! -L "$ROOT/data" ] && [ ! -L "$ROOT/config" ] && [ ! -L "$BASE/persistent" ] || { echo 'A backup source path is a symlink; refusing to continue.' >&2; exit 1; }
set --
for rel in persistent/overleaf persistent/mongo persistent/redis persistent/git-bridge; do
  [ ! -L "$BASE/$rel" ] || { echo "Ayakaleaf persistent path is a symlink: $rel" >&2; exit 1; }
  if [ -d "$BASE/$rel" ]; then set -- "$@" "$rel"; fi
done
mkdir -p "$BASE/backups"
TMP_ARCHIVE="$BASE/backups/.` + id + `.tmp"
trap 'rm -f -- "$TMP_ARCHIVE"' EXIT
if [ "$#" -gt 0 ]; then
  tar -czf "$TMP_ARCHIVE" -C "$ROOT" data config -C "$BASE" "$@"
else
  tar -czf "$TMP_ARCHIVE" -C "$ROOT" data config
fi
mv "$TMP_ARCHIVE" "$BASE/backups/` + id + `"
trap - EXIT
printf '%s\n' ` + shellQuote(id)
}

func restoreScript(id string) string {
	if !backupPattern.MatchString(id) {
		return "false"
	}
	return `set -euo pipefail
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$BASE/toolkit"
ARCHIVE="$BASE/backups/` + id + `"
[ ! -L "$BASE" ] && [ ! -L "$ROOT" ] && [ ! -L "$BASE/persistent" ] || { echo 'A restore target path is a symlink; refusing to continue.' >&2; exit 1; }
for sub in overleaf mongo redis git-bridge; do
  [ ! -L "$BASE/persistent/$sub" ] || { echo "Ayakaleaf persistent path is a symlink: $sub" >&2; exit 1; }
done
[ -f "$ARCHIVE" ]
tar -tzf "$ARCHIVE" | awk '($0 !~ /^(data|config|persistent)(\/|$)/ || $0 ~ /^\// || $0 ~ /(^|\/)\.\.(\/|$)/) { bad=1 } END { exit bad }'
tar -tzf "$ARCHIVE" | grep -Eq '^data/?$'
tar -tzf "$ARCHIVE" | grep -Eq '^config/?$'
rm -rf "$ROOT/data" "$ROOT/config"
tar -xzf "$ARCHIVE" -C "$ROOT" data config
if tar -tzf "$ARCHIVE" | grep -Eq '^persistent/'; then
  mkdir -p "$BASE/persistent"
  rm -rf "$BASE/persistent/overleaf" "$BASE/persistent/mongo" "$BASE/persistent/redis" "$BASE/persistent/git-bridge"
  tar -xzf "$ARCHIVE" -C "$BASE" persistent
fi
`
}

func logsScript() string {
	return `set -euo pipefail
BASE="$GENERALSTORE_AYAKALEAF_BASE"
ROOT="$GENERALSTORE_AYAKALEAF_TOOLKIT"
if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1 && [ -f "$ROOT/bin/docker-compose" ]; then
  cd "$ROOT"
  bash ./bin/docker-compose logs --tail=200
elif [ -d "$BASE/persistent/logs" ] && [ -n "$(find "$BASE/persistent/logs" -maxdepth 2 -type f -print -quit 2>/dev/null)" ]; then
  find "$BASE/persistent/logs" -maxdepth 2 -type f -print0 | xargs -0 tail -n 200
else
  echo '服务未运行，暂无日志'
fi`
}

func runWSLTimeout(ctx context.Context, distro, script string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return runWSL(ctx, distro, script)
}

func (m *Manager) runWSLTimeout(ctx context.Context, distro, script string, timeout time.Duration) (string, error) {
	return m.runWSLWithMode(ctx, distro, script, timeout, true)
}

func (m *Manager) runWSLProbe(ctx context.Context, distro, script string, timeout time.Duration) (string, error) {
	return m.runWSLWithMode(ctx, distro, script, timeout, false)
}

func wslToolkitBootstrap(dataPath string, stageToolkit bool) string {
	stageBlock := `if [ -d "$BASE/toolkit/.git" ]; then
  [ ! -L "$BASE/toolkit" ] || { echo 'Toolkit directory is a symlink; refusing to continue.' >&2; exit 1; }
  export GENERALSTORE_AYAKALEAF_TOOLKIT="$BASE/toolkit"
else
  export GENERALSTORE_AYAKALEAF_TOOLKIT="$BASE/toolkit"
fi`
	if stageToolkit {
		stageBlock = `if [ -d "$BASE/toolkit/.git" ]; then
  [ ! -L "$BASE/toolkit" ] || { echo 'Toolkit directory is a symlink; refusing to continue.' >&2; exit 1; }
  if [ -f "$BASE/toolkit/config/overleaf.rc" ]; then
    set_kv() {
      file="$1"; key="$2"; value="$3"
      if grep -q "^${key}=" "$file"; then awk -v key="$key" '$0 !~ "^" key "=" { print }' "$file" > "$file.tmp" && mv "$file.tmp" "$file"; fi
      printf -v escaped '%q' "$value"
      printf '%s=%s\n' "$key" "$escaped" >> "$file"
    }
    set_kv "$BASE/toolkit/config/overleaf.rc" OVERLEAF_DATA_PATH "$BASE/persistent/overleaf"
    set_kv "$BASE/toolkit/config/overleaf.rc" MONGO_DATA_PATH "$BASE/persistent/mongo"
    set_kv "$BASE/toolkit/config/overleaf.rc" REDIS_DATA_PATH "$BASE/persistent/redis"
    set_kv "$BASE/toolkit/config/overleaf.rc" GIT_BRIDGE_DATA_PATH "$BASE/persistent/git-bridge"
    set_kv "$BASE/toolkit/config/overleaf.rc" OVERLEAF_LOG_PATH "$BASE/persistent/logs"
  fi
  RUNTIME="$(mktemp -d /tmp/generalstore-ayakaleaf.XXXXXX)"
  cp -a "$BASE/toolkit/." "$RUNTIME/"
  rm -rf -- "$RUNTIME/config" "$RUNTIME/data"
  mkdir -p "$BASE/toolkit/config" "$BASE/toolkit/data"
  ln -s "$BASE/toolkit/config" "$RUNTIME/config"
  ln -s "$BASE/toolkit/data" "$RUNTIME/data"
  chmod -R u+x "$RUNTIME/bin"
  trap 'rm -rf -- "$RUNTIME"' EXIT
  export GENERALSTORE_AYAKALEAF_TOOLKIT="$RUNTIME"
else
  export GENERALSTORE_AYAKALEAF_TOOLKIT="$BASE/toolkit"
fi`
	}
	return `set -euo pipefail
WIN_DATA=` + shellQuote(dataPath) + `
WINDOWS_DATA="$(wslpath -a "$WIN_DATA")"
BASE="$HOME/.local/share/generalstore/ayakaleaf-pro"
[ -n "$WINDOWS_DATA" ] || { echo 'Cannot locate the previous Ayakaleaf data folder.' >&2; exit 1; }
[ ! -L "$WINDOWS_DATA" ] || { echo 'Previous Ayakaleaf data directory is a symlink; refusing migration.' >&2; exit 1; }
[ ! -L "$BASE" ] || { echo 'Ayakaleaf private data directory is a symlink; refusing to continue.' >&2; exit 1; }
mkdir -p "$BASE"
for name in toolkit backups persistent; do
  if [ -e "$WINDOWS_DATA/$name" ] && [ ! -e "$BASE/$name" ]; then cp -a -- "$WINDOWS_DATA/$name" "$BASE/$name"; fi
done
mkdir -p "$BASE/persistent/overleaf" "$BASE/persistent/mongo" "$BASE/persistent/redis" "$BASE/persistent/git-bridge" "$BASE/persistent/logs" "$BASE/backups"
export GENERALSTORE_AYAKALEAF_BASE="$BASE"
` + stageBlock + "\n"
}

func (m *Manager) runWSLWithMode(ctx context.Context, distro, script string, timeout time.Duration, stageToolkit bool) (string, error) {
	if distro != "" && !strings.EqualFold(distro, appDistroName) {
		return "", errors.New("Ayakaleaf 操作被限制在 GeneralStore 独立 WSL 环境")
	}
	dataPath, err := filepath.Abs(m.dataDir)
	if err != nil {
		return "", err
	}
	bootstrap := wslToolkitBootstrap(dataPath, stageToolkit)
	return runWSLTimeout(ctx, appDistroName, bootstrap+script, timeout)
}
