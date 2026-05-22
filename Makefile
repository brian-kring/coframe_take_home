.PHONY: deps k3s

deps:
	@./scripts/install-deps.sh

k3s:
	@./scripts/start-k3s.sh
