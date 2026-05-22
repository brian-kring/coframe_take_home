#!/usr/bin/env bash
set -euo pipefail

# Dependency install script for macOS, Fedora, and Ubuntu.
# Installs: uv, Go toolchain, and k3s (or k3d on macOS).
# Assumes a container runtime is already present.

GO_VERSION="1.24.3"

info() {
    echo "[install-deps] $*"
}

warn() {
    echo "[install-deps] WARNING: $*" >&2
}

error() {
    echo "[install-deps] ERROR: $*" >&2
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
                error "Cannot detect Linux distribution (no /etc/os-release)"
            fi
            ;;
        *)
            error "Unsupported OS: $(uname -s)"
            ;;
    esac
}

detect_arch() {
    local arch
    arch="$(uname -m)"
    case "$arch" in
        x86_64)
            echo "amd64"
            ;;
        aarch64|arm64)
            echo "arm64"
            ;;
        *)
            error "Unsupported architecture: $arch"
            ;;
    esac
}

require_sudo() {
    if [ "$(id -u)" -eq 0 ]; then
        return 0
    fi
    if sudo -n true 2>/dev/null; then
        return 0
    fi
    warn "Some operations require root privileges. Please enter your password if prompted."
}

install_uv() {
    if command -v uv >/dev/null 2>&1; then
        info "uv already installed: $(uv --version)"
        return 0
    fi

    info "Installing uv..."
    curl -LsSf https://astral.sh/uv/install.sh | sh

    # Ensure uv is available in the current shell
    if [ -f "$HOME/.local/bin/env" ]; then
        # shellcheck source=/dev/null
        . "$HOME/.local/bin/env"
    elif [ -d "$HOME/.local/bin" ]; then
        export PATH="$HOME/.local/bin:$PATH"
    fi

    if command -v uv >/dev/null 2>&1; then
        info "uv installed: $(uv --version)"
    else
        warn "uv was installed but is not on PATH. Add ~/.local/bin to your PATH and restart your shell."
    fi
}

install_go() {
    if command -v go >/dev/null 2>&1; then
        info "Go already installed: $(go version)"
        return 0
    fi

    local os arch tarball goos
    os="$(detect_os)"
    arch="$(detect_arch)"
    goos="linux"
    [ "$os" = "macos" ] && goos="darwin"

    tarball="go${GO_VERSION}.${goos}-${arch}.tar.gz"
    url="https://go.dev/dl/${tarball}"

    info "Downloading Go ${GO_VERSION} for ${goos}/${arch}..."
    tmpdir="$(mktemp -d)"
    trap "rm -rf '$tmpdir'" RETURN

    curl -fsSL "$url" -o "$tmpdir/$tarball"

    info "Extracting Go to /usr/local/go ..."
    require_sudo
    sudo rm -rf /usr/local/go
    sudo tar -C /usr/local -xzf "$tmpdir/$tarball"

    # Add to PATH if not already present
    local shell_rc
    case "$SHELL" in
        */zsh)
            shell_rc="$HOME/.zshrc"
            ;;
        */bash)
            shell_rc="$HOME/.bashrc"
            ;;
        *)
            shell_rc="$HOME/.profile"
            ;;
    esac

    if ! grep -q "/usr/local/go/bin" "$shell_rc" 2>/dev/null; then
        info "Adding /usr/local/go/bin to PATH in ${shell_rc}"
        echo 'export PATH="/usr/local/go/bin:$PATH"' >> "$shell_rc"
    fi

    export PATH="/usr/local/go/bin:$PATH"
    info "Go installed: $(go version)"
}

install_k3s_linux() {
    if command -v k3s >/dev/null 2>&1; then
        info "k3s already installed: $(k3s --version | head -n1)"
        return 0
    fi

    info "Installing k3s..."
    # The installer requires root.
    curl -sfL https://get.k3s.io | sh -

    # Fix kubeconfig permissions so kubectl can read it without sudo
    info "Configuring kubectl kubeconfig..."
    mkdir -p ~/.kube
    sudo cp /etc/rancher/k3s/k3s.yaml ~/.kube/config
    sudo chown "$(id -u):$(id -g)" ~/.kube/config
    chmod 600 ~/.kube/config

    # Ensure KUBECONFIG is set in the user's shell rc
    local shell_rc
    case "$SHELL" in
        */zsh)
            shell_rc="$HOME/.zshrc"
            ;;
        */bash)
            shell_rc="$HOME/.bashrc"
            ;;
        *)
            shell_rc="$HOME/.profile"
            ;;
    esac

    if ! grep -q 'KUBECONFIG=~/.kube/config' "$shell_rc" 2>/dev/null; then
        info "Adding KUBECONFIG to ${shell_rc}"
        echo 'export KUBECONFIG=~/.kube/config' >> "$shell_rc"
    fi

    export KUBECONFIG=~/.kube/config

    info "k3s installed."
}

install_k3d_macos() {
    if command -v k3d >/dev/null 2>&1; then
        info "k3d already installed: $(k3d version | head -n1)"
        return 0
    fi

    info "Installing k3d (k3s in Docker) for macOS..."
    curl -s https://raw.githubusercontent.com/k3d-io/k3d/main/install.sh | bash

    if command -v k3d >/dev/null 2>&1; then
        info "k3d installed: $(k3d version | head -n1)"
    else
        warn "k3d was installed but is not on PATH. You may need to add it manually."
    fi
}

main() {
    local os
    os="$(detect_os)"
    info "Detected OS: $os"

    install_uv
    install_go

    case "$os" in
        macos)
            install_k3d_macos
            info "Note: k3s requires Linux. Installed k3d instead, which runs k3s inside containers."
            info "Create a cluster with: k3d cluster create"
            ;;
        ubuntu|fedora)
            install_k3s_linux
            ;;
    esac

    info "All dependencies installed."
    info "Restart your shell or source your rc file to ensure PATH updates take effect."
}

main "$@"
