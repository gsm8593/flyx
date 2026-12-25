#!/bin/sh
# shellcheck shell=bash

# Do not change the package database before the Bash preflight can run.
if [ -z "${BASH_VERSION:-}" ]; then
  if command -v bash >/dev/null 2>&1; then
    exec bash "$0" "$@"
  fi

  echo "❌ 此安装脚本需要 Bash；请人工检查现有服务及路径后自行安装 Bash。脚本不会自动安装依赖。" >&2
  exit 1
fi

# GitHub repo used for release downloads
REPO="gsm8593/flyx"

# 固定版本号（Release 构建时自动填充，留空则获取最新版）
PINNED_VERSION=""

# 获取系统架构
get_architecture() {
    ARCH=$(uname -m)
    case $ARCH in
        x86_64)
            echo "amd64"
            ;;
        aarch64|arm64)
            echo "arm64"
            ;;
        *)
            echo "amd64"  # 默认使用 amd64
            ;;
    esac
}

# 安装目录
INSTALL_DIR="/etc/flyx-agent"
AGENT_NAME="flyx-agent"
AGENT_SYSTEMD_SERVICE_FILE="/etc/systemd/system/flyx-agent.service"
AGENT_OPENRC_SERVICE_FILE="/etc/init.d/flyx-agent"

# flux-panel, FLVX and FLYX before 3.4.0 all install to /etc/flux_agent.
# Only a FLYX agent of this panel (same addr in config.json) is kept in place,
# so it upgrades and rolls back from its old path; any other agent there
# belongs to another panel and is left alone.
legacy_agent_matches_panel() {
  local config="$1/config.json" addr
  [[ -n "$SERVER_ADDR" && -f "$config" ]] || return 1
  addr=$(grep -o '"addr"[[:space:]]*:[[:space:]]*"[^"]*"' "$config" | head -n 1 | sed 's/.*"\([^"]*\)"$/\1/')
  [[ -n "$addr" && "$addr" == "$(json_escape "$SERVER_ADDR")" ]]
}

# The menu has no panel address to compare, so let the user decide.
confirm_legacy_agent() {
  local etc_root="${AGENT_ETC_ROOT:-/etc}" confirm
  [[ ! -e "$INSTALL_DIR/config.json" && ! -e "$INSTALL_DIR/$AGENT_NAME" ]] || return 0
  [[ -e "$etc_root/flux_agent/config.json" || -e "$etc_root/flux_agent/flux_agent" ]] || return 0
  echo "⚠️ 未找到 $INSTALL_DIR，但发现 $etc_root/flux_agent。"
  echo "   它可能是 3.4.0 之前的 FLYX agent，也可能属于 flux-panel / FLVX 等其他面板。"
  read -p "确认 $etc_root/flux_agent 是本面板的 FLYX agent 吗？(y/N): " confirm
  [[ "$confirm" == "y" || "$confirm" == "Y" ]] || return 0
  AGENT_NAME="flux_agent"
  INSTALL_DIR="$etc_root/flux_agent"
  AGENT_SYSTEMD_SERVICE_FILE="$etc_root/systemd/system/$AGENT_NAME.service"
  AGENT_OPENRC_SERVICE_FILE="$etc_root/init.d/$AGENT_NAME"
}

resolve_agent_installation() {
  local etc_root="${AGENT_ETC_ROOT:-/etc}"
  local current="$etc_root/flyx-agent" legacy="$etc_root/flux_agent"
  AGENT_NAME="flyx-agent"
  INSTALL_DIR="$current"
  if [[ ! -e "$current/config.json" && ! -e "$current/flyx-agent" ]] && legacy_agent_matches_panel "$legacy"; then
    AGENT_NAME="flux_agent"
    INSTALL_DIR="$legacy"
  fi
  AGENT_SYSTEMD_SERVICE_FILE="$etc_root/systemd/system/$AGENT_NAME.service"
  AGENT_OPENRC_SERVICE_FILE="$etc_root/init.d/$AGENT_NAME"
}
SERVICE_MANAGER="${SERVICE_MANAGER:-}"

# 镜像加速配置（可由面板传入或交互式询问）
PROXY_ENABLED="${PROXY_ENABLED:-}"
PROXY_URL="${PROXY_URL:-}"

is_alpine_runtime() { [[ -f /etc/alpine-release ]]; }
alpine_ca_bundle_available() { [[ -f /etc/ssl/certs/ca-certificates.crt ]]; }

ensure_alpine_runtime_dependencies() {
  is_alpine_runtime || return 0

  local missing_packages=()
  local privileged_command=""

  command -v curl >/dev/null 2>&1 || missing_packages+=(curl)
  alpine_ca_bundle_available || missing_packages+=(ca-certificates)

  if [[ ${#missing_packages[@]} -eq 0 ]]; then
    return 0
  fi

  if [[ $EUID -ne 0 ]]; then
    if command -v sudo >/dev/null 2>&1; then
      privileged_command="sudo"
    elif command -v doas >/dev/null 2>&1; then
      privileged_command="doas"
    else
      echo "❌ Alpine 安装需要 root 权限，或已配置 sudo/doas 来安装依赖: ${missing_packages[*]}。" >&2
      return 1
    fi
  fi

  echo "📦 Alpine 缺少运行依赖，正在安装: ${missing_packages[*]}"
  if [[ -n "$privileged_command" ]]; then
    "$privileged_command" apk add --no-cache "${missing_packages[@]}"
  else
    apk add --no-cache "${missing_packages[@]}"
  fi
}

# 镜像加速
maybe_proxy_url() {
  local url="$1"

  if [[ "$PROXY_ENABLED" == "false" || -z "${PROXY_URL:-}" ]]; then
    echo "$url"
    return
  fi

  local proxy="${PROXY_URL:-}"

  if [[ "$proxy" == https://* || "$proxy" == http://* ]]; then
    proxy="${proxy%/}"
  else
    proxy="https://${proxy%/}"
  fi

  echo "${proxy}/${url}"
}

ask_proxy_config() {
  if [[ -n "$PROXY_ENABLED" ]]; then
    return
  fi

  if [[ -n "$PROXY_URL" ]]; then
    PROXY_ENABLED="true"
    return
  fi

  echo ""
  echo "==============================================="
  echo "           GitHub 加速配置"
  echo "==============================================="
  if ! read -r -p "是否开启 GitHub 加速? (y/N): " proxy_choice; then
    proxy_choice=""
  fi
  case "$proxy_choice" in
    y|Y)
      read -r -p "自定义加速地址 (留空直连 GitHub): " input_url || input_url=""
      PROXY_URL="$input_url"
      if [[ -n "$PROXY_URL" ]]; then PROXY_ENABLED=true; else PROXY_ENABLED=false; fi
      ;;
    *) PROXY_ENABLED=false ;;
  esac
  echo "==============================================="
}

# Conservative URL subset: ASCII DNS/IPv4 host, optional numeric port, path
# and query. IPv6 literals, userinfo and fragments are intentionally unsupported;
# credentials and query strings must never be printed. Nested proxy URLs in the
# path are supported. curl must support --proto and --proto-redir (fail closed).
validate_http_url() {
  local LC_ALL=C url="$1" authority host port label rest
  [[ "$url" =~ ^https?://[a-zA-Z0-9.:-]+([/\?][a-zA-Z0-9._~:/?@!\$\&\'\(\)*+,\;=%-]*)?$ ]] || return 1
  rest=${url#*://}; authority=${rest%%[/?]*}
  host=${authority%%:*}; port=${authority#"$host"}
  [[ -n "$host" && ${#host} -le 253 && "$host" != .* && "$host" != *. && "$host" != *..* ]] || return 1
  while [[ -n "$host" ]]; do
    label=${host%%.*}; [[ ${#label} -le 63 && "$label" =~ ^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$ ]] || return 1
    [[ "$host" == *.* ]] || break
    host=${host#*.}
  done
  if [[ -n "$port" ]]; then
    [[ "$port" =~ ^:[0-9]{1,5}$ ]] || return 1
    port=${port#:}; (( 10#$port > 0 && 10#$port <= 65535 )) || return 1
  fi
  rest="$url"
  while [[ "$rest" == *%* ]]; do
    rest=${rest#*%}; [[ "$rest" =~ ^[0-9A-Fa-f]{2} ]] || return 1
    rest=${rest:2}
  done
}

validate_version_segment() {
  local LC_ALL=C value="$1"
  [[ ${#value} -le 128 && "$value" =~ ^[A-Za-z0-9][A-Za-z0-9._+-]*$ && "$value" != *..* ]]
}

validate_proxy_config() {
  [[ "$PROXY_ENABLED" != false && -n "${PROXY_URL:-}" ]] || return 0
  local proxy="${PROXY_URL:-}"
  [[ "$proxy" != *\?* && "$proxy" != *\#* && "$proxy" != *@* ]] || return 1
  case "$proxy" in
    http://*|https://*) ;;
    *://*) return 1 ;;
    *) proxy="https://$proxy" ;;
  esac
  validate_http_url "$proxy"
}

resolve_latest_release_tag() {
  local effective_url tag api_tag latest_url api_url

  latest_url="https://github.com/${REPO}/releases/latest"
  api_url="https://api.github.com/repos/${REPO}/releases/latest"

  effective_url=$(curl -q -fsSL --globoff --proto '=http,https' --proto-redir '=http,https' --connect-timeout 15 --max-time 120 --max-redirs 10 --max-filesize 1048576 -o >(head -c 1048577 >/dev/null) -w '%{url_effective}' "$(maybe_proxy_url "$latest_url")" 2>/dev/null) || effective_url=""
  tag="${effective_url##*/}"
  if [[ -n "$tag" && "$tag" != "latest" ]]; then
    echo "$tag"
    return 0
  fi

  api_tag=$(set -o pipefail; curl -q -fsSL --globoff --proto '=http,https' --proto-redir '=http,https' --connect-timeout 15 --max-time 120 --max-redirs 10 --max-filesize 1048576 "$(maybe_proxy_url "$api_url")" 2>/dev/null | head -c 1048577 | sed -nE 's/.*"tag_name"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p') || api_tag=""
  api_tag="${api_tag%%$'\n'*}"
  if [[ -n "$api_tag" ]]; then
    echo "$api_tag"
    return 0
  fi

  return 1
}

resolve_version() {
  if [[ -n "${VERSION:-}" ]]; then
    echo "$VERSION"
    return 0
  fi
  if [[ -n "${FLYX_VERSION:-}" ]]; then
    echo "$FLYX_VERSION"
    return 0
  fi
  if [[ -n "${FLUX_VERSION:-}" ]]; then
    echo "$FLUX_VERSION"
    return 0
  fi
  if [[ -n "${PINNED_VERSION:-}" ]]; then
    echo "$PINNED_VERSION"
    return 0
  fi

  if resolve_latest_release_tag; then
    return 0
  fi

  echo "❌ 无法获取最新版本号。你可以手动指定版本，例如：VERSION=<版本号> ./install.sh" >&2
  return 1
}

# 构建下载地址
build_download_url() {
    local ARCH=$(get_architecture)
    echo "https://github.com/${REPO}/releases/download/${RESOLVED_VERSION}/gost-${ARCH}"
}

ensure_download_url_initialized() {
  validate_proxy_config || { echo "❌ 加速地址无效。" >&2; return 1; }
  if [[ -z "${DOWNLOAD_URL:-}" ]]; then
    local requested_version="${VERSION:-${FLYX_VERSION:-${FLUX_VERSION:-${PINNED_VERSION:-}}}}"
    if [[ -n "$requested_version" ]] && ! validate_version_segment "$requested_version"; then
      echo "❌ 版本号不是安全的路径段。" >&2; return 1
    fi
    # Lookup is read-only. If curl is absent, do not install packages before
    # validating the resolved version and final URL; require manual setup.
    RESOLVED_VERSION=$(resolve_version) || return 1
    validate_version_segment "$RESOLVED_VERSION" || { echo "❌ 版本号不是安全的路径段。" >&2; return 1; }
    DOWNLOAD_URL=$(maybe_proxy_url "$(build_download_url)") || return 1
  fi
  validate_http_url "$DOWNLOAD_URL" || { echo "❌ 下载地址无效或不受支持。" >&2; return 1; }
  if [[ "${1:-install}" == update ]]; then
    if is_alpine_runtime; then
      local missing_packages=()
      command -v curl >/dev/null 2>&1 || missing_packages+=(curl)
      alpine_ca_bundle_available || missing_packages+=(ca-certificates)
      if (( ${#missing_packages[@]} )); then
        echo "❌ 更新需要依赖: ${missing_packages[*]}；请先手动安装，更新不会自动安装依赖。" >&2
        return 1
      fi
    fi
  fi

}



# 显示菜单
show_menu() {
  echo "==============================================="
  echo "              管理脚本"
  echo "==============================================="
  echo "请选择操作："
  echo "1. 安装"
  echo "2. 更新"  
  echo "3. 卸载"
  echo "4. 退出"
  echo "==============================================="
}

# 删除脚本自身
delete_self() {
  echo ""
  echo "🗑️ 操作已完成，正在清理脚本文件..."
  SCRIPT_PATH="$(readlink -f "$0" 2>/dev/null || realpath "$0" 2>/dev/null || echo "$0")"
  sleep 1
  rm -f "$SCRIPT_PATH" && echo "✅ 脚本文件已删除" || echo "❌ 删除脚本文件失败"
}

# 检查并安装 tcpkill
check_and_install_tcpkill() {
  # 检查 tcpkill 是否已安装
  if command -v tcpkill &> /dev/null; then
    return 0
  fi
  
  # 检测操作系统类型
  OS_TYPE=$(uname -s)
  
  # 检查是否需要 sudo
  if [[ $EUID -ne 0 ]]; then
    SUDO_CMD="sudo"
  else
    SUDO_CMD=""
  fi
  
  if [[ "$OS_TYPE" == "Darwin" ]]; then
    if command -v brew &> /dev/null; then
      brew install dsniff &> /dev/null
    fi
    return 0
  fi
  
  # 检测 Linux 发行版并安装对应的包
  if [ -f /etc/os-release ]; then
    . /etc/os-release
    DISTRO=$ID
  elif [ -f /etc/redhat-release ]; then
    DISTRO="rhel"
  elif [ -f /etc/debian_version ]; then
    DISTRO="debian"
  else
    return 0
  fi
  
  case $DISTRO in
    ubuntu|debian)
      $SUDO_CMD apt update &> /dev/null
      $SUDO_CMD apt install -y dsniff &> /dev/null
      ;;
    centos|rhel|fedora)
      if command -v dnf &> /dev/null; then
        $SUDO_CMD dnf install -y dsniff &> /dev/null
      elif command -v yum &> /dev/null; then
        $SUDO_CMD yum install -y dsniff &> /dev/null
      fi
      ;;
    alpine)
      $SUDO_CMD apk add --no-cache dsniff &> /dev/null
      ;;
    arch|manjaro)
      $SUDO_CMD pacman -S --noconfirm dsniff &> /dev/null
      ;;
    opensuse*|sles)
      $SUDO_CMD zypper install -y dsniff &> /dev/null
      ;;
    gentoo)
      $SUDO_CMD emerge --ask=n net-analyzer/dsniff &> /dev/null
      ;;
    void)
      $SUDO_CMD xbps-install -Sy dsniff &> /dev/null
      ;;
  esac
  
  return 0
}

# Bash cannot represent NUL. Reject C0, DEL and UTF-8 C1 controls.
validate_config_value() {
  local LC_ALL=C value="$1" byte next i
  [[ -n "$value" ]] || return 1
  for ((i=0; i<${#value}; i++)); do
    printf -v byte '%d' "'${value:i:1}"
    # musl Bash maps non-ASCII bytes in the C locale to U+DF80..U+DFFF.
    (( byte < 57216 || byte > 57343 )) || ((byte -= 57088))
    (( byte <= 255 )) || return 1
    (( byte >= 32 && byte != 127 )) || return 1
    if (( byte == 194 && i+1 < ${#value} )); then
      printf -v next '%d' "'${value:i+1:1}"
      (( next < 57216 || next > 57343 )) || ((next -= 57088))
      (( next <= 255 )) || return 1
      (( next < 128 || next > 159 )) || return 1
    fi
  done
  command -v iconv >/dev/null 2>&1 || return 1
  # BusyBox/musl iconv can silently discard malformed bytes with status 0.
  # Require a lossless round trip, and check both conversion exit statuses.
  # iconv with UTF-32BE support is required; unavailable implementations fail closed.
  local roundtrip
  roundtrip=$(set -o pipefail; printf '%s' "$value" | iconv -f UTF-8 -t UTF-32BE 2>/dev/null | iconv -f UTF-32BE -t UTF-8 2>/dev/null) || return 1
  [[ "$roundtrip" == "$value" ]]
}

validate_config_params() {
  if ! validate_config_value "$SERVER_ADDR" || ! validate_config_value "$SECRET"; then
    echo "❌ 地址或密钥无效：必须为无控制字符的有效 UTF-8，且需要 iconv。" >&2
    return 1
  fi
}

json_escape() {
  local value="$1"
  value=${value//\\/\\\\}
  value=${value//\"/\\\"}
  value=${value//$'\n'/\\n}
  value=${value//$'\r'/\\r}
  value=${value//$'\t'/\\t}
  printf '%s' "$value"
}

write_agent_config() {
  local path="$1"
  printf '{\n  "addr": "%s",\n  "secret": "%s"\n}\n' \
    "$(json_escape "$SERVER_ADDR")" \
    "$(json_escape "$SECRET")" > "$path"
}

ensure_service_manager() {
  if [[ -n "$SERVICE_MANAGER" ]]; then
    case "$SERVICE_MANAGER" in
      systemd|openrc)
        return 0
        ;;
      *)
        echo "❌ 不支持的服务管理器: $SERVICE_MANAGER" >&2
        return 1
        ;;
    esac
  fi

  # Alpine uses OpenRC even if a systemctl compatibility command happens to be installed.
  if [[ -f /etc/alpine-release ]]; then
    if command -v rc-service >/dev/null 2>&1 && command -v rc-update >/dev/null 2>&1; then
      SERVICE_MANAGER="openrc"
      return 0
    fi
  elif command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then
    SERVICE_MANAGER="systemd"
    return 0
  elif command -v rc-service >/dev/null 2>&1 && command -v rc-update >/dev/null 2>&1; then
    SERVICE_MANAGER="openrc"
    return 0
  fi

  echo "❌ 未检测到受支持的服务管理器（systemd 或 OpenRC）。" >&2
  return 1
}

agent_service_exists() {
  ensure_service_manager || return 1

  case "$SERVICE_MANAGER" in
    systemd)
      [[ -f "$AGENT_SYSTEMD_SERVICE_FILE" ]] || \
        systemctl list-units --full -all 2>/dev/null | grep -Fq "$AGENT_NAME.service"
      ;;
    openrc)
      [[ -f "$AGENT_OPENRC_SERVICE_FILE" ]]
      ;;
  esac
}

stop_agent_service() {
  ensure_service_manager || return 1

  case "$SERVICE_MANAGER" in
    systemd)
      systemctl stop "$AGENT_NAME" 2>/dev/null || true
      ;;
    openrc)
      rc-service "$AGENT_NAME" stop 2>/dev/null || true
      ;;
  esac
}

disable_agent_service() {
  ensure_service_manager || return 1

  case "$SERVICE_MANAGER" in
    systemd)
      systemctl disable "$AGENT_NAME" 2>/dev/null || true
      ;;
    openrc)
      rc-update del "$AGENT_NAME" default 2>/dev/null || true
      ;;
  esac
}

# Publish without opening the destination, including FIFOs or dangling links.
publish_new_service() {
  local target="$1" mode="$2" temp
  temp=$(umask 077; mktemp "${target}.tmp.XXXXXXXX") || return 1
  if ! cat > "$temp" || ! chmod "$mode" "$temp" || ! ln -T -- "$temp" "$target"; then
    rm -f -- "$temp"
    return 1
  fi
  rm -f -- "$temp"
}

write_agent_service() {
  ensure_service_manager || return 1

  case "$SERVICE_MANAGER" in
    systemd)
      mkdir -p "$(dirname "$AGENT_SYSTEMD_SERVICE_FILE")"
      publish_new_service "$AGENT_SYSTEMD_SERVICE_FILE" 644 <<EOF
[Unit]
Description=FLYX Agent Proxy Service
After=network.target

[Service]
WorkingDirectory=$INSTALL_DIR
ExecStart=$INSTALL_DIR/$AGENT_NAME
Environment=GODEBUG=disablethp=1
Restart=on-failure
StandardOutput=null
StandardError=null

[Install]
WantedBy=multi-user.target
EOF
      [[ $? -eq 0 ]] || return 1
      ;;
    openrc)
      mkdir -p "$(dirname "$AGENT_OPENRC_SERVICE_FILE")"
      publish_new_service "$AGENT_OPENRC_SERVICE_FILE" 755 <<EOF
#!/sbin/openrc-run

name="$AGENT_NAME"
description="FLYX Agent Proxy Service"
command="$INSTALL_DIR/$AGENT_NAME"
directory="$INSTALL_DIR"
command_background="yes"
pidfile="/run/\${RC_SVCNAME}.pid"
output_log="/dev/null"
error_log="/dev/null"

depend() {
  need net
}
EOF
      [[ $? -eq 0 ]] || return 1
      ;;
  esac
}

# Reject even empty or dangling drop-in directories: systemd's type-wide
# service.d and unit-specific directories can both affect this service.
check_fresh_systemd_dropins() {
  local paths path dir seen=0
  paths=$(systemd-analyze unit-paths) || return 1
  while IFS= read -r path; do
    [[ "$path" == /* ]] || return 1
    seen=1
    for dir in "$path/service.d" "$path/${AGENT_NAME%%-*}-.service.d" "$path/$AGENT_NAME.service.d"; do
      if [[ -e "$dir" || -L "$dir" ]]; then
        echo "❌ systemd drop-in 路径已存在: $dir" >&2
        return 1
      fi
    done
  done <<< "$paths"
  [[ $seen -eq 1 ]]
}

verify_fresh_systemd_unit() {
  local state fragment dropins names reload
  check_fresh_systemd_dropins || return 1
  state=$(systemctl show "$AGENT_NAME.service" --property=LoadState --value) || return 1
  fragment=$(systemctl show "$AGENT_NAME.service" --property=FragmentPath --value) || return 1
  dropins=$(systemctl show "$AGENT_NAME.service" --property=DropInPaths --value) || return 1
  names=$(systemctl show "$AGENT_NAME.service" --property=Names --value) || return 1
  reload=$(systemctl show "$AGENT_NAME.service" --property=NeedDaemonReload --value) || return 1
  [[ "$state" == loaded && "$fragment" == "$AGENT_SYSTEMD_SERVICE_FILE" && -z "$dropins" && \
     "$names" == "$AGENT_NAME.service" && "$reload" == no ]]
}

enable_and_start_agent_service() {
  ensure_service_manager || return 1

  case "$SERVICE_MANAGER" in
    systemd)
      systemctl daemon-reload || { echo "❌ systemd daemon-reload 失败。" >&2; return 1; }
      verify_fresh_systemd_unit || { echo "❌ systemd 生效服务配置无法确认。" >&2; return 1; }
      systemctl enable "$AGENT_NAME" || { echo "❌ systemd enable 失败。" >&2; return 1; }
      systemctl start "$AGENT_NAME" || { echo "❌ systemd start 失败。" >&2; return 1; }
      ;;
    openrc)
      rc-update add "$AGENT_NAME" default || return 1
      rc-service "$AGENT_NAME" start || return 1
      ;;
  esac
}

start_agent_service() {
  ensure_service_manager || return 1

  case "$SERVICE_MANAGER" in
    systemd)
      systemctl start "$AGENT_NAME"
      ;;
    openrc)
      rc-service "$AGENT_NAME" start
      ;;
  esac
}

agent_service_is_active() {
  ensure_service_manager || return 1

  case "$SERVICE_MANAGER" in
    systemd)
      systemctl is-active --quiet "$AGENT_NAME"
      ;;
    openrc)
      rc-service "$AGENT_NAME" status >/dev/null 2>&1
      ;;
  esac
}

agent_service_status() {
  ensure_service_manager || return 1

  case "$SERVICE_MANAGER" in
    systemd)
      systemctl is-active "$AGENT_NAME" 2>/dev/null || true
      ;;
    openrc)
      rc-service "$AGENT_NAME" status 2>/dev/null || true
      ;;
  esac
}

remove_agent_service() {
  ensure_service_manager || return 1

  case "$SERVICE_MANAGER" in
    systemd)
      rm -f "$AGENT_SYSTEMD_SERVICE_FILE"
      systemctl daemon-reload 2>/dev/null || true
      ;;
    openrc)
      rm -f "$AGENT_OPENRC_SERVICE_FILE"
      ;;
  esac
}

agent_service_status_hint() {
  ensure_service_manager || return 1

  case "$SERVICE_MANAGER" in
    systemd)
      echo "systemctl status $AGENT_NAME --no-pager"
      ;;
    openrc)
      echo "rc-service $AGENT_NAME status"
      ;;
  esac
}



# 获取用户输入的配置参数
get_config_params() {
  if [[ -z "$SERVER_ADDR" || -z "$SECRET" ]]; then
    echo "请输入配置参数："
    
    if [[ -z "$SERVER_ADDR" ]]; then
      IFS= read -r -p "服务器地址: " SERVER_ADDR || { echo "❌ 无法读取完整地址，操作取消。" >&2; return 1; }
    fi
    
    if [[ -z "$SECRET" ]]; then
      IFS= read -r -s -p "密钥: " SECRET || { echo "❌ 无法读取完整密钥，操作取消。" >&2; return 1; }
      [[ ! -t 0 ]] || echo
    fi
    
    if [[ -z "$SERVER_ADDR" || -z "$SECRET" ]]; then
      echo "❌ 参数不完整，操作取消。"
      exit 1
    fi
  fi
}

# 解析命令行参数
while getopts "a:s:" opt; do
  case $opt in
    a) SERVER_ADDR="$OPTARG" ;;
    s) SECRET="$OPTARG" ;;
    *) echo "❌ 无效参数"; exit 1 ;;
  esac
done

# Refuse to use the fresh-install path for any existing or uncertain target.
# Do not use agent_service_exists here: it conflates lookup errors with absence.
fresh_install_preflight() {
  local state active fragment dropins
  if [[ -e "$INSTALL_DIR" || -L "$INSTALL_DIR" || \
        -e "$AGENT_SYSTEMD_SERVICE_FILE" || -L "$AGENT_SYSTEMD_SERVICE_FILE" || \
        -e "$AGENT_OPENRC_SERVICE_FILE" || -L "$AGENT_OPENRC_SERVICE_FILE" ]]; then
    echo "❌ 已存在安装目录或服务文件，拒绝重装；请人工检查并使用受支持的更新流程。" >&2
    return 1
  fi
  ensure_service_manager || return 1
  case "$SERVICE_MANAGER" in
    systemd)
      check_fresh_systemd_dropins || { echo "❌ 无法确认 systemd drop-in 路径安全。" >&2; return 1; }
      state=$(systemctl show "$AGENT_NAME.service" --property=LoadState --value) || {
        echo "❌ 无法查询 systemd 服务，取消安装。" >&2; return 1;
      }
      [[ "$state" == not-found ]] || {
        echo "❌ 服务已存在或状态无法确认，拒绝安装。" >&2; return 1;
      }
      active=$(systemctl show "$AGENT_NAME.service" --property=ActiveState --value) || {
        echo "❌ 无法查询 systemd 服务状态，取消安装。" >&2; return 1;
      }
      [[ "$active" == inactive ]] || {
        echo "❌ 服务仍在运行或状态无法确认，拒绝安装。" >&2; return 1;
      }
      fragment=$(systemctl show "$AGENT_NAME.service" --property=FragmentPath --value) || return 1
      dropins=$(systemctl show "$AGENT_NAME.service" --property=DropInPaths --value) || return 1
      [[ -z "$fragment" && -z "$dropins" ]] || {
        echo "❌ 已存在生效的服务片段或 drop-in，拒绝安装。" >&2; return 1;
      }
      ;;
    openrc)
      # Script enumeration does not detect an orphaned running service.
      echo "❌ OpenRC 无法可靠确认历史服务是否仍在运行；拒绝自动全新安装，请人工检查。" >&2
      return 1
      ;;
    *) return 1 ;;
  esac
}

# Probe option parsing locally; this does not prove TLS or transfer semantics.
# --version exits without connecting or writing any file, and -q ignores curlrc.
preflight_curl_options() {
  if ! curl -q -fsSL --globoff --proto '=http,https' --proto-redir '=http,https' \
      --connect-timeout 15 --max-time 120 --max-redirs 10 --max-filesize 134217728 \
      --version >/dev/null 2>&1; then
    echo "❌ curl 缺失或不支持所需选项；请手动安装兼容版本。" >&2
    return 1
  fi
}

# 安装功能
install_agent() {
  echo "🚀 开始安装 FLYX agent..."

  get_config_params || return 1
  validate_config_params || return 1
  ask_proxy_config
  preflight_curl_options || return 1
  ensure_download_url_initialized || return 1
  fresh_install_preflight || return 1
  ensure_alpine_runtime_dependencies || return 1

  # Reserve the target atomically; leave partial installs for manual review.
  if ! (umask 077; mkdir -- "$INSTALL_DIR"); then
    echo "❌ 无法独占创建安装目录；可能已存在，请人工检查。" >&2
    return 1
  fi


  # 检查并安装 tcpkill
  check_and_install_tcpkill
  ensure_service_manager || exit 1

  local tmp_binary="$INSTALL_DIR/$AGENT_NAME.new"


  # 下载 FLYX agent
  echo "⬇️ 下载 FLYX agent 中..."
  local local_download_size
  if ! (ulimit -f 131072 && curl -q -fsSL --globoff --proto '=http,https' --proto-redir '=http,https' --connect-timeout 15 --max-time 120 --max-redirs 10 --max-filesize 134217728 "$DOWNLOAD_URL" -o "$tmp_binary" 2>/dev/null) || \
     [[ -L "$tmp_binary" || ! -f "$tmp_binary" ]] || \
     ! local_download_size=$(wc -c < "$tmp_binary") || \
     [[ ! "$local_download_size" =~ ^[0-9]+$ ]] || \
     (( local_download_size == 0 || local_download_size > 134217728 )); then
    echo "❌ 下载失败，请检查网络或下载链接。"
    return 1
  fi
  mv -n "$tmp_binary" "$INSTALL_DIR/$AGENT_NAME" || return 1
  [[ ! -e "$tmp_binary" ]] || { echo "❌ 程序目标已存在，取消安装。" >&2; return 1; }
  chmod +x "$INSTALL_DIR/$AGENT_NAME" || return 1
  echo "✅ 下载完成"

  # 写入 config.json (安装时总是创建新的)
  CONFIG_FILE="$INSTALL_DIR/config.json"
  echo "📄 创建新配置: config.json"
  write_agent_config "$CONFIG_FILE" || { echo "❌ 配置写入失败；保留安装目录，需要人工检查恢复。" >&2; return 1; }

  # 写入 gost.json
  GOST_CONFIG="$INSTALL_DIR/gost.json"
  if [[ -f "$GOST_CONFIG" ]]; then
    echo "⏭️ 跳过配置文件: gost.json (已存在)"
  else
    echo "📄 创建新配置: gost.json"
    cat > "$GOST_CONFIG" <<EOF || { echo "❌ gost.json 写入失败；保留安装目录，需要人工检查恢复。" >&2; return 1; }
{}
EOF
  fi

  # 加强权限
  chmod 600 "$INSTALL_DIR"/*.json || { echo "❌ 配置权限设置失败；保留安装目录，需要人工检查恢复。" >&2; return 1; }

  # 创建 systemd 或 OpenRC 服务
  write_agent_service || { echo "❌ 无法独占创建服务文件；保留安装目录供检查。" >&2; return 1; }

  # 启动服务
  enable_and_start_agent_service || { echo "❌ 安装未完成，需要人工恢复检查；服务可能已启用或运行，切勿假定已停止。保留文件: $INSTALL_DIR" >&2; agent_service_status_hint >&2; return 1; }

  # 检查状态
  echo "🔄 检查服务状态..."
  if agent_service_is_active; then
    echo "✅ 服务管理器报告 active，启用及启动命令已成功；尚未验证面板连接或服务健康。"
    echo "📁 配置目录: $INSTALL_DIR"
    echo "🔧 服务状态: $(agent_service_status)"
  else
    echo "❌ 服务状态未确认，需要人工恢复检查；服务可能正在运行，请执行以下命令查看状态：" >&2
    agent_service_status_hint
    return 1
  fi
}

# Download into exclusive files in the installation directory. A checksum from
# the same origin detects corruption, but does not authenticate the publisher.
download_verified_update() {
  local binary="$1" checksum="$2" url_path="${DOWNLOAD_URL%%\?*}"
  local query="" asset expected actual content size clean_size
  [[ "$DOWNLOAD_URL" != *\?* ]] || query="?${DOWNLOAD_URL#*\?}"
  asset="${url_path##*/}"
  [[ -n "$asset" ]] || return 1

  # ulimit enforces a write cap even with older curl versions or chunked bodies.
  # Bash's file-size limit is expressed in 1024-byte blocks.
  if ! (ulimit -f 4 && curl -q -fsSL --globoff --proto '=http,https' --proto-redir '=http,https' --connect-timeout 15 --max-time 120 --max-redirs 10 --max-filesize 4096 -o "$checksum" "${url_path}.sha256${query}" 2>/dev/null); then
    echo "❌ 无法下载校验文件。" >&2
    return 1
  fi
  size=$(wc -c < "$checksum") || return 1
  clean_size=$(LC_ALL=C tr -d '\000' < "$checksum" | wc -c) || return 1
  [[ "$size" -gt 0 && "$size" -le 4096 && "$size" -eq "$clean_size" ]] || return 1
  content=$(<"$checksum")
  # Accept sha256sum's single-file format or a bare digest, not a manifest.
  if [[ ! "$content" =~ ^([[:xdigit:]]{64})([[:blank:]]+\*?([^[:space:]]+))?$ ]]; then
    echo "❌ 校验文件格式无效。" >&2
    return 1
  fi
  expected="${BASH_REMATCH[1],,}"
  [[ -z "${BASH_REMATCH[3]}" || "${BASH_REMATCH[3]}" == "$asset" ]] || return 1

  if ! (ulimit -f 131072 && curl -q -fsSL --globoff --proto '=http,https' --proto-redir '=http,https' --connect-timeout 15 --max-time 120 --max-redirs 10 --max-filesize 134217728 -o "$binary" "$DOWNLOAD_URL" 2>/dev/null); then
    echo "❌ 下载失败或文件过大。" >&2
    return 1
  fi
  size=$(wc -c < "$binary") || return 1
  [[ "$size" -gt 0 && "$size" -le 134217728 ]] || return 1
  if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum "$binary") || return 1
  elif command -v shasum >/dev/null 2>&1; then
    actual=$(shasum -a 256 "$binary") || return 1
  else
    echo "❌ 缺少 SHA-256 校验工具。" >&2
    return 1
  fi
  actual="${actual%% *}"
  [[ "${actual,,}" == "$expected" ]] || { echo "❌ SHA-256 校验失败。" >&2; return 1; }
}

# The update workflow uses a strict stop; uninstall has separate checks.
stop_agent_service_for_update() {
  case "$SERVICE_MANAGER" in
    systemd) systemctl stop "$AGENT_NAME" ;;
    openrc) rc-service "$AGENT_NAME" stop ;;
    *) return 1 ;;
  esac
}

# Update only a known installer-generated service. Discovery errors, aliases,
# overrides and custom layouts are not treated as a missing service.
update_service_supported() {
  local state fragment dropins names reload resolved service_file conf
  case "$SERVICE_MANAGER" in
    systemd)
      service_file="$AGENT_SYSTEMD_SERVICE_FILE"
      [[ ! -L "$service_file" && -f "$service_file" ]] || return 1
      state=$(systemctl show "$AGENT_NAME.service" --property=LoadState --value) || return 1
      fragment=$(systemctl show "$AGENT_NAME.service" --property=FragmentPath --value) || return 1
      dropins=$(systemctl show "$AGENT_NAME.service" --property=DropInPaths --value) || return 1
      names=$(systemctl show "$AGENT_NAME.service" --property=Names --value) || return 1
      reload=$(systemctl show "$AGENT_NAME.service" --property=NeedDaemonReload --value) || return 1
      [[ "$state" == loaded && "$fragment" == "$service_file" && -z "$dropins" && "$names" == "$AGENT_NAME.service" && "$reload" == no ]] || return 1
      cmp -s "$service_file" <(cat <<EOF
[Unit]
Description=FLYX Agent Proxy Service
After=network.target

[Service]
WorkingDirectory=$INSTALL_DIR
ExecStart=$INSTALL_DIR/$AGENT_NAME
Environment=GODEBUG=disablethp=1
Restart=on-failure
StandardOutput=null
StandardError=null

[Install]
WantedBy=multi-user.target
EOF
      ) || return 1
      ;;
    openrc)
      service_file="$AGENT_OPENRC_SERVICE_FILE"
      [[ ! -L "$service_file" && -f "$service_file" ]] || return 1
      resolved=$(rc-service --resolve "$AGENT_NAME") || return 1
      [[ "$resolved" == "$service_file" ]] || return 1
      # Per-service configuration can replace command and other settings.
      conf="${service_file%/init.d/*}/conf.d/$AGENT_NAME"
      [[ ! -e "$conf" && ! -L "$conf" ]] || return 1
      cmp -s "$service_file" <(cat <<EOF
#!/sbin/openrc-run

name="$AGENT_NAME"
description="FLYX Agent Proxy Service"
command="$INSTALL_DIR/$AGENT_NAME"
directory="$INSTALL_DIR"
command_background="yes"
pidfile="/run/\${RC_SVCNAME}.pid"
output_log="/dev/null"
error_log="/dev/null"

depend() {
  need net
}
EOF
      ) || return 1
      ;;
    *) return 1 ;;
  esac
}

# Restrict updates to root-owned, non-writable-by-others local paths with
# minimal POSIX ACLs. These checks are snapshots, not protection from root.
update_trusted_path() {
  local path="$1" kind="$2" part current=/ meta uid gid mode links acl fs
  local -a parts
  [[ $EUID == 0 && "$path" == /* && "$path" != *//* && "$path" != */ && "$path" != *$'\n'* ]] || return 1
  command -v getfacl >/dev/null 2>&1 || return 1
  IFS=/ read -r -a parts <<< "${path#/}"
  for part in "${parts[@]}"; do
    [[ -n "$part" && "$part" != . && "$part" != .. ]] || return 1
    [[ ! -L "$current" && -d "$current" ]] || return 1
    meta=$(stat -c '%u %g %a %h' -- "$current") || return 1
    read -r uid gid mode links <<< "$meta"
    [[ "$uid" == 0 && "$mode" =~ ^[0-7]{3,4}$ ]] || return 1
    (( (8#$mode & 07022) == 0 )) || return 1
    fs=$(stat -f -c %T -- "$current") || return 1
    case "$fs" in ext2/ext3|xfs|btrfs|overlayfs) ;; *) return 1 ;; esac
    acl=$(LC_ALL=C getfacl -cp -- "$current") || return 1
    [[ "$acl" =~ ^user::[rwx-]{3}$'\n'group::[rwx-]{3}$'\n'other::[rwx-]{3}$ ]] || return 1
    if [[ "$current" == / ]]; then current="/$part"; else current="$current/$part"; fi
  done
  [[ ! -L "$current" ]] || return 1
  if [[ "$kind" == directory ]]; then [[ -d "$current" ]] || return 1; else [[ -f "$current" ]] || return 1; fi
  meta=$(stat -c '%u %g %a %h' -- "$current") || return 1
  read -r uid gid mode links <<< "$meta"
  [[ "$uid" == 0 && "$mode" =~ ^[0-7]{3,4}$ ]] || return 1
  (( (8#$mode & 07022) == 0 )) || return 1
  if [[ "$kind" == file ]]; then [[ "$links" == 1 ]] && (( (8#$mode & 0100) != 0 )) || return 1; fi
  fs=$(stat -f -c %T -- "$current") || return 1
  case "$fs" in ext2/ext3|xfs|btrfs|overlayfs) ;; *) return 1 ;; esac
  acl=$(LC_ALL=C getfacl -cp -- "$current") || return 1
  [[ "$acl" =~ ^user::[rwx-]{3}$'\n'group::[rwx-]{3}$'\n'other::[rwx-]{3}$ ]]
}

# 更新功能
update_agent() {
  echo "🔄 开始更新 FLYX agent..."
  confirm_legacy_agent
  
  if [[ ! -d "$INSTALL_DIR" ]]; then
    echo "❌ FLYX agent 未安装，请先选择安装。"
    return 1
  fi
  if ! command -v getfacl >/dev/null 2>&1; then
    echo "❌ 更新需要 getfacl 才能检查 ACL；请先手动安装 acl 包（Alpine: apk add --no-cache acl），然后重试。更新不会自动安装此依赖。" >&2
    return 1
  fi
  if [[ "$AGENT_NAME" == */* || -z "$AGENT_NAME" || "$AGENT_NAME" == . || "$AGENT_NAME" == .. ]] || \
     ! update_trusted_path "$INSTALL_DIR" directory || ! update_trusted_path "$INSTALL_DIR/$AGENT_NAME" file; then
    echo "❌ 安装路径不可信：需要 root 所有、安全权限、无扩展或默认 ACL 及支持的本地文件系统。" >&2
    return 1
  fi

  ask_proxy_config
  ensure_download_url_initialized update || return 1
  
  echo "📥 使用已验证的下载地址（不显示）"
  
  ensure_service_manager || return 1
  if ! update_service_supported; then
    echo "❌ 无法确认支持的服务配置，取消更新；请人工检查服务布局。" >&2
    return 1
  fi
  if ! agent_service_is_active; then
    echo "❌ 服务未运行或状态无法确认，取消更新；请人工检查服务。" >&2
    return 1
  fi
  
  # Stage and recovery stay private and on the installation filesystem.
  echo "⬇️ 下载最新版本..."
  local tmp_binary tmp_checksum recovery stage_dir metadata owner group mode links after_metadata
  stage_dir=$(umask 077; mktemp -d "$INSTALL_DIR/.${AGENT_NAME}.update.XXXXXXXX") || return 1
  tmp_binary="$stage_dir/.${AGENT_NAME}.update.binary"
  tmp_checksum="$stage_dir/checksum"
  recovery="$stage_dir/.${AGENT_NAME}.recovery.binary"
  cleanup_update_stage() { rm -f -- "$tmp_binary" "$tmp_checksum" "$recovery"; rmdir -- "$stage_dir"; }
  if ! update_trusted_path "$stage_dir" directory || [[ $(stat -c '%u %a' -- "$stage_dir") != '0 700' ]] || \
     ! download_verified_update "$tmp_binary" "$tmp_checksum"; then
    echo "❌ 无法安全暂存或验证更新。" >&2
    cleanup_update_stage; return 1
  fi
  rm -f -- "$tmp_checksum"
  # Do not run an untrusted candidate as root before replacement: it could
  # modify the verified stage or recovery copy. The checksum is not a signature.
  if ! update_trusted_path "$INSTALL_DIR/$AGENT_NAME" file || \
     ! metadata=$(stat -c '%u %g %a %h' "$INSTALL_DIR/$AGENT_NAME"); then
    echo "❌ 当前程序不可信。" >&2
    cleanup_update_stage; return 1
  fi
  echo "⚠️ 仅保留基本所有者、组和权限；其他扩展属性、安全标签等未保证。" >&2
  read -r owner group mode links <<< "$metadata"
  if ! chown "$owner:$group" "$tmp_binary" || ! chmod "$mode" "$tmp_binary" || \
     ! after_metadata=$(stat -c '%u %g %a %h' "$tmp_binary") || [[ "$after_metadata" != "$metadata" ]] || \
     ! update_trusted_path "$tmp_binary" file; then
    echo "❌ 无法保留安全的基本文件权限。" >&2
    cleanup_update_stage; return 1
  fi
  if ! cp -p -- "$INSTALL_DIR/$AGENT_NAME" "$recovery" || \
     ! after_metadata=$(stat -c '%u %g %a %h' "$recovery") || [[ "$after_metadata" != "$metadata" ]] || \
     ! update_trusted_path "$recovery" file; then
    echo "❌ 无法创建安全的恢复副本。" >&2
    cleanup_update_stage; return 1
  fi
  if ! update_service_supported || ! agent_service_is_active || \
     ! update_trusted_path "$INSTALL_DIR/$AGENT_NAME" file || \
     ! update_trusted_path "$tmp_binary" file || ! update_trusted_path "$recovery" file; then
    echo "❌ 服务或安装路径已变更或无法检查，取消更新。" >&2
    cleanup_update_stage; return 1
  fi
  echo "🛑 停止 FLYX agent 服务..."
  if ! stop_agent_service_for_update; then
    echo "❌ 停止服务失败；尝试恢复启动旧版本。" >&2
    if ! start_agent_service; then echo "❌ 旧版本恢复启动失败，请手动检查服务。" >&2; fi
    cleanup_update_stage; return 1
  fi
  if ! mv -f -- "$tmp_binary" "$INSTALL_DIR/$AGENT_NAME"; then
    echo "❌ 替换失败。" >&2
    if ! start_agent_service; then echo "❌ 旧版本恢复启动失败，请手动检查服务。" >&2; fi
    cleanup_update_stage; return 1
  fi
  echo "🔄 重启服务..."
  if ! start_agent_service; then
    echo "❌ 新版本启动失败，尝试恢复旧版本。" >&2
    if ! mv -f -- "$recovery" "$INSTALL_DIR/$AGENT_NAME"; then
      echo "❌ 恢复旧版本失败；恢复副本保留在: $recovery" >&2
      return 1
    fi
    rmdir -- "$stage_dir" || echo "⚠️ 无法删除空暂存目录: $stage_dir" >&2
    echo "⚠️ 已恢复旧版本，尝试重新启动。" >&2
    if ! start_agent_service; then echo "❌ 旧版本恢复启动失败，请手动检查服务。" >&2; fi
    return 1
  fi
  echo "✅ 新版本启动命令已成功，尚需手动确认服务健康。"
  echo "📁 旧版本恢复副本: $recovery"
}

# Uninstall deliberately supports only the exact, flat installer-created layout.
# Never recursively remove unknown runtime data, symlinks, or mount contents.
validated_uninstall_file() {
  local file="$1" meta uid mode links acl
  [[ ! -L "$file" && -f "$file" ]] || return 1
  meta=$(stat -c '%u %a %h' -- "$file") || return 1
  read -r uid mode links <<< "$meta"
  [[ "$uid" == 0 && "$links" == 1 && "$mode" =~ ^[0-7]{3,4}$ ]] || return 1
  (( (8#$mode & 07022) == 0 )) || return 1
  acl=$(LC_ALL=C getfacl -cp -- "$file") || return 1
  [[ "$acl" =~ ^user::[rwx-]{3}$'\n'group::[rwx-]{3}$'\n'other::[rwx-]{3}$ ]]
}

# systemctl's ExecStart display is one complete record, including runtime
# metadata. Force its locale/timezone, match the executable literally and
# recognise only the known record format; other systemd formats fail closed.
validated_systemd_execstart() {
  local output prefix suffix timestamp suffix_pattern
  # Translate NUL before command substitution, which would otherwise discard it.
  output=$(set -o pipefail; LC_ALL=C TZ=UTC systemctl show "$AGENT_NAME.service" --property=ExecStart --value | LC_ALL=C tr '\000' '\001' && printf '\034') || return 1
  [[ "$output" == *$'\n\034' ]] || return 1
  output=${output%$'\n\034'}
  prefix="{ path=$INSTALL_DIR/$AGENT_NAME ; argv[]=$INSTALL_DIR/$AGENT_NAME ; ignore_errors=no ; "
  [[ "$output" == "$prefix"* ]] || return 1
  suffix=${output#"$prefix"}
  timestamp='(n/a|[A-Za-z]{3} [0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2} UTC)'
  suffix_pattern="^start_time=\\[$timestamp\\] ; stop_time=\\[$timestamp\\] ; pid=[0-9]+ ; code=(\\(null\\)|exited|killed|dumped) ; status=([0-9]+/([0-9]+|[A-Z][A-Z0-9_]*)|0) }$"
  [[ "$suffix" =~ $suffix_pattern ]]
}

uninstall_layout_supported() {
  local file item
  [[ "$AGENT_NAME" == flyx-agent || "$AGENT_NAME" == flux_agent ]] || return 1
  [[ "$INSTALL_DIR" == "${AGENT_ETC_ROOT:-/etc}/$AGENT_NAME" && \
     "$AGENT_SYSTEMD_SERVICE_FILE" == "${AGENT_ETC_ROOT:-/etc}/systemd/system/$AGENT_NAME.service" ]] || return 1
  update_trusted_path "$INSTALL_DIR" directory || return 1
  update_trusted_path "${AGENT_SYSTEMD_SERVICE_FILE%/*}" directory || return 1
  validated_uninstall_file "$AGENT_SYSTEMD_SERVICE_FILE" || return 1
  update_trusted_path "$INSTALL_DIR/$AGENT_NAME" file || return 1
  validated_uninstall_file "$INSTALL_DIR/config.json" || return 1
  validated_uninstall_file "$INSTALL_DIR/gost.json" || return 1
  # Both TLS implementations write this relative to the service working directory.
  # It is optional, and must satisfy the same independent checks as other data.
  if [[ -e "$INSTALL_DIR/device.id" || -L "$INSTALL_DIR/device.id" ]]; then
    validated_uninstall_file "$INSTALL_DIR/device.id" || return 1
  fi
  # glob includes hidden entries, and an unrecognised file aborts without rm.
  for item in "$INSTALL_DIR"/* "$INSTALL_DIR"/.[!.]* "$INSTALL_DIR"/..?*; do
    [[ -e "$item" || -L "$item" ]] || continue
    case "${item##*/}" in "$AGENT_NAME"|config.json|gost.json|device.id) ;; *) return 1 ;; esac
  done
  # A bind mount of a file or of the installation directory is not owned data.
  [[ -r /proc/self/mountinfo ]] || return 1
  while IFS= read -r file; do
    local id parent major root mountpoint rest
    read -r id parent major root mountpoint rest <<< "$file"
    [[ "$id" =~ ^[0-9]+$ && "$parent" =~ ^[0-9]+$ && "$mountpoint" == /* && "$rest" == *' - '* ]] || return 1
    # Kernel mountinfo escapes whitespace and backslashes as octal sequences.
    printf -v mountpoint '%b' "$mountpoint"
    case "$mountpoint" in "$INSTALL_DIR"|"$INSTALL_DIR"/*|"$AGENT_SYSTEMD_SERVICE_FILE") return 1 ;; esac
  done < /proc/self/mountinfo
  check_fresh_systemd_dropins || return 1
  update_service_supported || return 1
  local killmode
  validated_systemd_execstart || return 1
  killmode=$(systemctl show "$AGENT_NAME.service" --property=KillMode --value) || return 1
  [[ "$killmode" == control-group ]]
}

uninstall_service_state() {
  local active sub pid group
  active=$(systemctl show "$AGENT_NAME.service" --property=ActiveState --value) || return 1
  sub=$(systemctl show "$AGENT_NAME.service" --property=SubState --value) || return 1
  pid=$(systemctl show "$AGENT_NAME.service" --property=MainPID --value) || return 1
  group=$(systemctl show "$AGENT_NAME.service" --property=ControlGroup --value) || return 1
  case "$active:$sub:$pid:$group" in
    active:running:[1-9]*:/system.slice/"$AGENT_NAME".service)
      [[ "$pid" =~ ^[1-9][0-9]*$ ]] && UNINSTALL_STATE=active ;;
    inactive:dead:0:) UNINSTALL_STATE=inactive ;;
    *) return 1 ;;
  esac
}

uninstall_agent() {
  echo "🗑️ 开始卸载 FLYX agent..."
  ensure_service_manager || return 1
  confirm_legacy_agent
  if [[ "$SERVICE_MANAGER" != systemd ]]; then
    echo "❌ 无法可靠确认 OpenRC 服务及进程；拒绝自动卸载，请人工检查。" >&2
    return 1
  fi
  read -r -p "确认卸载 FLYX agent 吗？将删除程序、配置及设备 ID（重装将生成新 ID）(y/N): " confirm
  if [[ "$confirm" != y && "$confirm" != Y ]]; then
    echo "❌ 取消卸载" >&2
    return 1
  fi
  if ! uninstall_layout_supported || ! uninstall_service_state; then
    echo "❌ 无法确认受管理服务、目标文件或可靠状态；未停止或删除，请人工检查。" >&2
    return 1
  fi
  if [[ "$UNINSTALL_STATE" == active ]]; then
    if ! systemctl stop "$AGENT_NAME.service"; then
      echo "❌ 停止失败；保留服务及文件，状态可能已改变，请人工检查。" >&2
      return 1
    fi
  fi
  if ! uninstall_service_state || [[ "$UNINSTALL_STATE" != inactive ]] || ! uninstall_layout_supported; then
    echo "❌ 无法确认服务及进程已退出或目标已变化；保留服务及文件，请人工检查。" >&2
    return 1
  fi
  if ! systemctl disable "$AGENT_NAME.service"; then
    echo "❌ 禁用失败；服务可能已停止或部分禁用，保留文件，请人工检查。" >&2
    return 1
  fi
  if ! uninstall_service_state || [[ "$UNINSTALL_STATE" != inactive ]] || ! uninstall_layout_supported; then
    echo "❌ 禁用后无法确认服务或目标；保留文件，可能已部分卸载，请人工检查。" >&2
    return 1
  fi
  if ! rm -- "$AGENT_SYSTEMD_SERVICE_FILE"; then
    echo "❌ 删除服务文件失败；可能已部分卸载，请人工检查。" >&2; return 1
  fi
  if ! systemctl daemon-reload; then
    echo "❌ 服务文件已删除但 daemon-reload 失败；安装目录保留，请人工检查。" >&2; return 1
  fi
  if [[ -e "$INSTALL_DIR/device.id" || -L "$INSTALL_DIR/device.id" ]]; then
    if ! validated_uninstall_file "$INSTALL_DIR/device.id" || ! rm -- "$INSTALL_DIR/device.id"; then
      echo "❌ 删除设备 ID 失败；服务已删除，可能部分卸载，请人工检查。" >&2; return 1
    fi
  fi
  if ! rm -- "$INSTALL_DIR/$AGENT_NAME" "$INSTALL_DIR/config.json" "$INSTALL_DIR/gost.json" || ! rmdir -- "$INSTALL_DIR"; then
    echo "❌ 删除安装文件失败；服务已删除，可能部分卸载，请人工检查。" >&2; return 1
  fi
  echo "✅ 卸载完成"
}

# 主逻辑
main() {
  if [[ -n "${SERVER_ADDR:-}" && -n "${SECRET:-}" ]]; then
    validate_config_params || return 1
  fi
  resolve_agent_installation || return 1
  # 如果提供了命令行参数，直接执行安装
  if [[ -n "$SERVER_ADDR" && -n "$SECRET" ]]; then
    install_agent || exit 1
    delete_self
    exit 0
  fi

  # 显示交互式菜单
  while true; do
    show_menu
    read -p "请输入选项 (1-4): " choice
    
    case $choice in
      1)
        # The panel address decides whether an old flux_agent is ours.
        get_config_params || exit 1
        validate_config_params || exit 1
        resolve_agent_installation || exit 1
        install_agent || exit 1
        delete_self
        exit 0
        ;;
      2)
        update_agent || exit 1
        delete_self
        exit 0
        ;;
      3)
        uninstall_agent || exit 1
        delete_self
        exit 0
        ;;
      4)
        echo "👋 退出脚本"
        delete_self
        exit 0
        ;;
      *)
        echo "❌ 无效选项，请输入 1-4"
        echo ""
        ;;
    esac
  done
}

# 执行主函数
main
