#!/bin/sh
# POSIX sh installer for submarine-server (Debian/Ubuntu/systemd & OpenWrt/procd).
# Usage:
#   sh install.sh install   [--dir /opt/submarine-sync-server] [--yes]
#   sh install.sh update    [--dir /opt/submarine-sync-server]
#   sh install.sh uninstall [--dir /opt/submarine-sync-server] [--yes]

set -eu

APP_NAME="submarine-server"
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
BIN_SRC="$SCRIPT_DIR/$APP_NAME"
CONF_EXAMPLE="$SCRIPT_DIR/submarine.conf.example"

ACTION=""
CUSTOM_DIR=""
ASSUME_YES=0

usage() {
    cat <<'EOF'
Usage: sh install.sh <install|update|uninstall> [options]

Options:
  --dir <path>   Install everything into a single directory (e.g. /opt/submarine-sync-server)
                 Default: binary in /usr/local/bin, config in /etc/submarine-server, data in /var/lib/submarine-server
  -y, --yes      Non-interactive mode (accept defaults)
  -h, --help     Show this help
EOF
}

while [ "$#" -gt 0 ]; do
    case "$1" in
        install|update|uninstall)
            ACTION="$1"
            shift
            ;;
        --dir)
            [ "$#" -ge 2 ] || { echo "error: --dir requires a path" >&2; exit 2; }
            CUSTOM_DIR="${2%/}"
            shift 2
            ;;
        --dir=*)
            CUSTOM_DIR="${1#--dir=}"
            CUSTOM_DIR="${CUSTOM_DIR%/}"
            shift
            ;;
        -y|--yes)
            ASSUME_YES=1
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            echo "error: unknown argument: $1" >&2
            usage >&2
            exit 2
            ;;
    esac
done

if [ -z "$ACTION" ]; then
    usage >&2
    exit 2
fi

if [ "$(id -u)" -ne 0 ]; then
    echo "error: please run as root (e.g. sudo sh $0 $ACTION)" >&2
    exit 1
fi

detect_init() {
    if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
        echo "systemd"
    elif [ -f /etc/rc.common ]; then
        echo "procd"
    else
        echo "none"
    fi
}

resolve_paths() {
    if [ -n "$CUSTOM_DIR" ]; then
        BIN_DST="$CUSTOM_DIR/$APP_NAME"
        CONF_DIR="$CUSTOM_DIR"
        CONF_DST="$CUSTOM_DIR/submarine.conf"
        DATA_DIR="$CUSTOM_DIR/data"
    else
        BIN_DST="/usr/local/bin/$APP_NAME"
        CONF_DIR="/etc/submarine-server"
        CONF_DST="$CONF_DIR/submarine.conf"
        DATA_DIR="/var/lib/submarine-server"
    fi
}

stop_service() {
    INIT_SYS=$(detect_init)
    case "$INIT_SYS" in
        systemd)
            if systemctl is-active --quiet "$APP_NAME" 2>/dev/null; then
                systemctl stop "$APP_NAME"
            fi
            ;;
        procd)
            if [ -x "/etc/init.d/$APP_NAME" ]; then
                "/etc/init.d/$APP_NAME" stop >/dev/null 2>&1 || true
            fi
            ;;
    esac
}

start_service() {
    INIT_SYS=$(detect_init)
    case "$INIT_SYS" in
        systemd)
            systemctl daemon-reload
            systemctl enable "$APP_NAME" >/dev/null 2>&1 || true
            systemctl restart "$APP_NAME"
            ;;
        procd)
            "/etc/init.d/$APP_NAME" enable >/dev/null 2>&1 || true
            "/etc/init.d/$APP_NAME" restart
            ;;
        none)
            echo "No systemd or OpenWrt procd detected. Start manually with:"
            echo "  $BIN_DST -c $CONF_DST"
            ;;
    esac
}

ensure_service_user() {
    if id submarine >/dev/null 2>&1; then
        return 0
    fi
    if command -v useradd >/dev/null 2>&1; then
        useradd --system --no-create-home --shell /usr/sbin/nologin submarine 2>/dev/null || \
        useradd -r -s /bin/false submarine 2>/dev/null || true
    elif command -v adduser >/dev/null 2>&1; then
        # BusyBox / Alpine / Debian adduser
        adduser -S -D -H -s /sbin/nologin submarine 2>/dev/null || \
        adduser --system --no-create-home --group submarine 2>/dev/null || true
    fi
}

write_systemd_unit() {
    SVC_USER="root"
    if id submarine >/dev/null 2>&1; then
        SVC_USER="submarine"
        chown -R submarine:submarine "$DATA_DIR" "$CONF_DIR" 2>/dev/null || chown -R submarine "$DATA_DIR" "$CONF_DIR"
    fi
    cat > "/etc/systemd/system/$APP_NAME.service" <<EOF
[Unit]
Description=Submarine SSH Sync Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=$SVC_USER
ExecStart=$BIN_DST -c $CONF_DST
Restart=on-failure
RestartSec=5
AmbientCapabilities=CAP_NET_BIND_SERVICE
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
EOF
}

write_procd_init() {
    cat > "/etc/init.d/$APP_NAME" <<EOF
#!/bin/sh /etc/rc.common

USE_PROCD=1
START=95
STOP=10

start_service() {
	procd_open_instance
	procd_set_param command "$BIN_DST" -c "$CONF_DST"
	procd_set_param respawn
	procd_set_param stdout 1
	procd_set_param stderr 1
	procd_close_instance
}
EOF
    chmod 0755 "/etc/init.d/$APP_NAME"
}

check_binary() {
    if [ ! -f "$BIN_SRC" ]; then
        echo "error: $BIN_SRC not found next to install.sh" >&2
        exit 1
    fi
    chmod 0755 "$BIN_SRC"
    if ! VER=$("$BIN_SRC" version 2>/dev/null); then
        echo "error: $BIN_SRC cannot execute on this machine ($(uname -m))" >&2
        exit 1
    fi
    echo "Verified binary: $APP_NAME $VER ($(uname -m))"
}

do_install() {
    if [ -z "$CUSTOM_DIR" ] && [ "$ASSUME_YES" -eq 0 ] && [ -t 0 ]; then
        printf "Install layout:\n"
        printf "  1) Standard FHS (/usr/local/bin + /etc/submarine-server + /var/lib/submarine-server)\n"
        printf "  2) Custom directory (e.g. /opt/submarine-sync-server)\n"
        printf "Choose [1/2] (default 1): "
        read -r choice
        case "$choice" in
            2)
                printf "Enter install directory [/opt/submarine-sync-server]: "
                read -r dir_in
                CUSTOM_DIR="${dir_in:-/opt/submarine-sync-server}"
                CUSTOM_DIR="${CUSTOM_DIR%/}"
                ;;
        esac
    fi

    resolve_paths
    check_binary
    stop_service

    mkdir -p "$(dirname "$BIN_DST")" "$CONF_DIR" "$DATA_DIR"
    chmod 0700 "$DATA_DIR"
    cp "$BIN_SRC" "$BIN_DST"
    chmod 0755 "$BIN_DST"

    if [ ! -f "$CONF_DST" ]; then
        if [ -f "$CONF_EXAMPLE" ]; then
            sed "s|^DB_PATH=.*|DB_PATH=$DATA_DIR/submarine.db|" "$CONF_EXAMPLE" > "$CONF_DST"
        else
            cat > "$CONF_DST" <<EOF
LISTEN_ADDR=127.0.0.1:8080
DB_PATH=$DATA_DIR/submarine.db
SIGNUP=allowlist
EOF
        fi
        chmod 0640 "$CONF_DST"
        echo "Created config: $CONF_DST"
    else
        echo "Keeping existing config: $CONF_DST"
    fi

    INIT_SYS=$(detect_init)
    if [ "$INIT_SYS" = "systemd" ]; then
        ensure_service_user
        write_systemd_unit
    elif [ "$INIT_SYS" = "procd" ]; then
        write_procd_init
    fi

    start_service
    echo "Installed $APP_NAME ($VER)."
    echo "  Binary : $BIN_DST"
    echo "  Config : $CONF_DST"
    echo "  Data   : $DATA_DIR"
}

do_update() {
    if [ -z "$CUSTOM_DIR" ]; then
        if [ -x "/opt/submarine-sync-server/$APP_NAME" ] && [ ! -x "/usr/local/bin/$APP_NAME" ]; then
            CUSTOM_DIR="/opt/submarine-sync-server"
        fi
    fi
    resolve_paths
    if [ ! -f "$BIN_DST" ]; then
        echo "error: no existing installation found at $BIN_DST (use 'install' or pass --dir)" >&2
        exit 1
    fi
    check_binary
    stop_service
    cp "$BIN_SRC" "$BIN_DST.new"
    chmod 0755 "$BIN_DST.new"
    mv "$BIN_DST.new" "$BIN_DST"
    start_service
    echo "Updated $BIN_DST to $VER (config and database preserved)."
}

do_uninstall() {
    if [ -z "$CUSTOM_DIR" ]; then
        if [ -x "/opt/submarine-sync-server/$APP_NAME" ] && [ ! -x "/usr/local/bin/$APP_NAME" ]; then
            CUSTOM_DIR="/opt/submarine-sync-server"
        fi
    fi
    resolve_paths
    stop_service

    INIT_SYS=$(detect_init)
    case "$INIT_SYS" in
        systemd)
            systemctl disable "$APP_NAME" >/dev/null 2>&1 || true
            rm -f "/etc/systemd/system/$APP_NAME.service"
            systemctl daemon-reload
            ;;
        procd)
            if [ -x "/etc/init.d/$APP_NAME" ]; then
                "/etc/init.d/$APP_NAME" disable >/dev/null 2>&1 || true
                rm -f "/etc/init.d/$APP_NAME"
            fi
            ;;
    esac

    rm -f "$BIN_DST"
    echo "Removed binary and service."

    REMOVE_DATA=0
    if [ "$ASSUME_YES" -eq 0 ] && [ -t 0 ]; then
        printf "Delete config (%s) and database/certs (%s)? [y/N]: " "$CONF_DST" "$DATA_DIR"
        read -r ans
        case "$ans" in
            y|Y|yes|YES) REMOVE_DATA=1 ;;
        esac
    fi
    if [ "$REMOVE_DATA" -eq 1 ]; then
        rm -rf "$DATA_DIR" "$CONF_DST"
        [ -n "$CUSTOM_DIR" ] && rmdir "$CUSTOM_DIR" 2>/dev/null || true
        [ -z "$CUSTOM_DIR" ] && rmdir "$CONF_DIR" 2>/dev/null || true
        echo "Removed config and data."
    else
        echo "Preserved config ($CONF_DST) and data ($DATA_DIR)."
    fi
}

case "$ACTION" in
    install) do_install ;;
    update) do_update ;;
    uninstall) do_uninstall ;;
esac
