.PHONY: deps cluster

deps:
	@./scripts/install-deps.sh

cluster:
	@./scripts/start-cluster.sh
