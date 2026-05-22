#!/usr/bin/env bash
set -euo pipefail

# Idempotent script to start a local k3s (Linux) or k3d (macOS) cluster.
# Safe to run multiple times.

CLUSTER_NAME="${CLUSTER_NAME:-platform}"
KUBECONFIG_PATH="${KUBECONFIG:-$HOME/.kube/config}"
K3S_KUBECONFIG="/etc/rancher/k3s/k3s.yaml"

info() {
    echo "[start-k3s] $*"
}

warn() {
    echo "[start-k3s] WARNING: $*" >&2
}

error() {
    echo "[start-k3s] ERROR: $*" >&2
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

wait_for_k3s_node() {
    info "Waiting for k3s node to be Ready..."
    local retries=30
    local i=0
    while [ "$i" -lt "$retries" ]; do
        if kubectl get nodes 2>/dev/null | grep -q " Ready "; then
            info "k3s node is Ready."
            return 0
        fi
        i=$((i + 1))
        sleep 2
    done
    error "Timed out waiting for k3s node to become Ready."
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

start_k3s_linux() {
    info "Ensuring k3s is running..."

    if systemctl is-active --quiet k3s 2>/dev/null; then
        info "k3s service is already active."
    else
        info "Starting k3s service..."
        sudo systemctl start k3s
    fi

    # Ensure kubeconfig exists and is accessible
    if [ ! -f "$K3S_KUBECONFIG" ]; then
        error "k3s kubeconfig not found at $K3S_KUBECONFIG. Is k3s installed?"
    fi

    mkdir -p "$(dirname "$KUBECONFIG_PATH")"

    if [ -f "$KUBECONFIG_PATH" ]; then
        # If current config doesn't reference k3s, back up and replace
        if ! grep -q "k3s" "$KUBECONFIG_PATH" 2>/dev/null; then
            warn "Backing up existing kubeconfig to ${KUBECONFIG_PATH}.bak"
            cp "$KUBECONFIG_PATH" "${KUBECONFIG_PATH}.bak"
        fi
    fi

    sudo cp "$K3S_KUBECONFIG" "$KUBECONFIG_PATH"
    sudo chown "$(id -u):$(id -g)" "$KUBECONFIG_PATH"
    chmod 600 "$KUBECONFIG_PATH"

    export KUBECONFIG="$KUBECONFIG_PATH"

    wait_for_k3s_node

    info "k3s is running and kubectl is configured."
    kubectl cluster-info
}

start_k3d_macos() {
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
        k3d cluster create "$CLUSTER_NAME" \
            --agents 1 \
            --no-lb \
            --k3s-arg '--disable=traefik@server:0'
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
        ubuntu|fedora)
            start_k3s_linux
            ;;
        macos)
            start_k3d_macos
            ;;
    esac

    info "Done."
}

main "$@"
