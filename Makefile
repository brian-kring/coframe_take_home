.PHONY: deps cluster up down status logs clean

deps:
	@./scripts/install-deps.sh

cluster:
	@./scripts/start-cluster.sh

up: cluster
	@$(MAKE) -s -C services/postgres up
	@$(MAKE) -s -C services/redpanda_broker up
	@$(MAKE) -s -C services/api up
	@$(MAKE) -s -C services/go_worker up
	@$(MAKE) -s -C services/caddy up

down:
	@$(MAKE) -s -C services/caddy down
	@$(MAKE) -s -C services/go_worker down
	@$(MAKE) -s -C services/api down
	@$(MAKE) -s -C services/redpanda_broker down
	@$(MAKE) -s -C services/postgres down

status:
	@echo "=== PostgreSQL ==="
	@$(MAKE) -s -C services/postgres status
	@echo ""
	@echo "=== Redpanda ==="
	@$(MAKE) -s -C services/redpanda_broker status
	@echo ""
	@echo "=== API ==="
	@$(MAKE) -s -C services/api status
	@echo ""
	@echo "=== Go Worker ==="
	@$(MAKE) -s -C services/go_worker status
	@echo ""
	@echo "=== Caddy ==="
	@$(MAKE) -s -C services/caddy status

logs:
	@echo "=== API logs ==="
	@$(MAKE) -s -C services/api logs

clean: down
	@$(MAKE) -s -C services/api clean
	@$(MAKE) -s -C services/go_worker clean
	@$(MAKE) -s -C services/caddy clean
