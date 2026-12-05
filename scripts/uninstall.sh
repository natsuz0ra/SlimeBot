#!/usr/bin/env sh
set -eu

INSTALL_DIR="${SLIMEBOT_INSTALL_DIR:-"$HOME/.local/share/slimebot"}"
SHIM_DIR="${SLIMEBOT_BIN_DIR:-"$HOME/.local/bin"}"
DATA_DIR="${SLIMEBOT_HOME:-"$HOME/.slimebot"}"
PATH_BLOCK_START="# >>> SlimeBot PATH >>>"
PATH_BLOCK_END="# <<< SlimeBot PATH <<<"

YES=0
PURGE=0
KEEP_DATA=0

usage() {
  cat <<'EOF'
Usage: ./uninstall.sh [--yes] [--purge] [--keep-data] [--help]
       curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh

Removes the SlimeBot CLI installation and command shims.

Options:
  --yes        Run non-interactively and keep user data.
  --purge      Run non-interactively and delete user data (~/.slimebot by default).
  --keep-data  Keep user data without prompting.
  --help       Show this help.

Environment:
  SLIMEBOT_INSTALL_DIR  Install directory (default: ~/.local/share/slimebot)
  SLIMEBOT_BIN_DIR      Command shim directory (default: ~/.local/bin)
  SLIMEBOT_HOME         User data directory (default: ~/.slimebot)

Remote examples:
  curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh
  curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh -s -- --yes
  curl -fsSL https://github.com/natsuz0ra/SlimeBot/releases/latest/download/uninstall.sh | sh -s -- --purge
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --yes)
      YES=1
      ;;
    --purge)
      PURGE=1
      ;;
    --keep-data)
      KEEP_DATA=1
      ;;
    --help|-h)
      usage
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
  shift
done

if [ "$PURGE" -eq 1 ] && [ "$KEEP_DATA" -eq 1 ]; then
  echo "--purge and --keep-data cannot be used together" >&2
  exit 2
fi

remove_slimebot_path_block() {
  file="$1"
  [ -f "$file" ] || return 0
  tmp_file="$(mktemp)"
  awk -v start="$PATH_BLOCK_START" -v end="$PATH_BLOCK_END" '
    $0 == start { skip = 1; next }
    $0 == end && skip { skip = 0; next }
    !skip { print }
  ' "$file" > "$tmp_file"
  if cmp -s "$file" "$tmp_file"; then
    rm -f "$tmp_file"
    return 0
  fi
  mv "$tmp_file" "$file"
  echo "Removed SlimeBot PATH config from: $file"
}

remove_shell_path_config() {
  remove_slimebot_path_block "$HOME/.zshrc"
  remove_slimebot_path_block "$HOME/.bashrc"
  remove_slimebot_path_block "$HOME/.profile"
}

if [ -x "$INSTALL_DIR/bin/slimebot" ]; then
  "$INSTALL_DIR/bin/slimebot" service stop >/dev/null 2>&1 || true
  "$INSTALL_DIR/bin/slimebot" service uninstall >/dev/null 2>&1 || true
fi
rm -f "$SHIM_DIR/slimebot" "$SHIM_DIR/slimebot-cli"
rm -rf "$INSTALL_DIR"
remove_shell_path_config

delete_data=0
if [ "$PURGE" -eq 1 ]; then
  delete_data=1
elif [ "$KEEP_DATA" -eq 1 ] || [ "$YES" -eq 1 ]; then
  delete_data=0
elif [ -d "$DATA_DIR" ]; then
  printf "Delete SlimeBot user data at %s? This removes config, database, uploads, and skills. [y/N] " "$DATA_DIR"
  read answer || answer=""
  case "$answer" in
    y|Y|yes|YES|Yes)
      delete_data=1
      ;;
    *)
      delete_data=0
      ;;
  esac
fi

if [ "$delete_data" -eq 1 ]; then
  rm -rf "$DATA_DIR"
  echo "Deleted user data: $DATA_DIR"
else
  echo "Kept user data: $DATA_DIR"
fi

echo "Removed install directory: $INSTALL_DIR"
echo "Removed command shims from: $SHIM_DIR"
echo "Open a new terminal to refresh PATH, or run: hash -r"
echo "SlimeBot uninstall complete"
