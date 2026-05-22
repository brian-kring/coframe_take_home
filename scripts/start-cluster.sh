#!/usr/bin/env bash
set -euo pipefail

# Idempotent script to start a local k3d cluster.
# Safe to run multiple times.

CLUSTER_NAME="${CLUSTER_NAME:-platform}"
KUBECONFIG_PATH="${KUBECONFIG:-$HOME/.kube/config}"
STORAGE_DIR="${STORAGE_DIR:-$HOME/.local/share/k3d-storage/platform}"

info() {
    echo "[start-cluster] $*"
}

warn() {
    echo "[start-cluster] WARNING: $*" >&2
}

error() {
    echo "[start-cluster] ERROR: $*" >&2
    exit 1
}

detect_os() {
    case "$(uname -s)" in
        Darwin)
            echo "macos"
            ;;
        Linux)
            if [ -f /etc/os-release ]; then
                # shellcheck source=/dev/null
                . /etc/os-release
                case "$ID" in
                    ubuntu|debian)
                        echo "ubuntu"
                        ;;
                    fedora|rhel|centos)
                        echo "fedora"
                        ;;
                    *)
                        error "Unsupported Linux distribution: $ID"
                        ;;
                esac
            else
                error "Cannot detect Linux distribution"
            fi
            ;;
        *)
            error "Unsupported OS: $(uname -s)"
            ;;
    esac
}

wait_for_k3d_node() {
    info "Waiting for k3d node to be Ready..."
    local retries=30
    local i=0
    while [ "$i" -lt "$retries" ]; do
        if kubectl get nodes 2>/dev/null | grep -q " Ready "; then
            info "k3d node is Ready."
            return 0
        fi
        i=$((i + 1))
        sleep 2
    done
    error "Timed out waiting for k3d node to become Ready."
}

start_k3d() {
    if ! command -v k3d >/dev/null 2>&1; then
        error "k3d not found. Run scripts/install-deps.sh first."
    fi

    info "Ensuring k3d cluster '$CLUSTER_NAME' exists..."

    if k3d cluster list 2>/dev/null | grep -q "^${CLUSTER_NAME}"; then
        if k3d cluster list 2>/dev/null | grep "^${CLUSTER_NAME}" | grep -q "running"; then
            info "k3d cluster '$CLUSTER_NAME' is already running."
        else
            info "k3d cluster '$CLUSTER_NAME' exists but is not running. Starting it..."
            k3d cluster start "$CLUSTER_NAME"
        fi
    else
        info "Creating k3d cluster '$CLUSTER_NAME'..."
        mkdir -p "$STORAGE_DIR"/{postgres,worker,redpanda,victoriametrics}
        chmod -R 777 "$STORAGE_DIR"/redpanda
        k3d cluster create "$CLUSTER_NAME" \
            --agents 1 \
            --no-lb \
            --port "30080:30080@server:0:direct" \
            --k3s-arg '--disable=traefik@server:0' \
            --volume "$STORAGE_DIR:/var/storage@server:0" \
            --volume "$STORAGE_DIR:/var/storage@agent:0"
    fi

    # k3d automatically updates kubeconfig; just ensure it's used
    export KUBECONFIG="$KUBECONFIG_PATH"

    wait_for_k3d_node

    info "k3d cluster '$CLUSTER_NAME' is running and kubectl is configured."
    kubectl cluster-info
}

main() {
    local os
    os="$(detect_os)"
    info "Detected OS: $os"

    case "$os" in
        ubuntu|fedora|macos)
            start_k3d
            ;;
    esac

    info "Done."
}

main "$@"
