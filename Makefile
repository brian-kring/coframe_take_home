.PHONY: deps cluster storage up down status logs clean

STORAGE_DIR := $(HOME)/.local/share/k3d-storage/platform

deps:
	@./scripts/install-deps.sh

cluster:
	@./scripts/start-cluster.sh

storage:
	@mkdir -p $(STORAGE_DIR)/{postgres,worker,redpanda,victoriametrics}
	@chmod -R 777 $(STORAGE_DIR)/redpanda
	kubectl apply -f k8s/persistent-storage/

up: cluster storage
	@$(MAKE) -s -C services/postgres up
	@$(MAKE) -s -C services/redpanda_broker up
	@$(MAKE) -s -C services/api up
	@$(MAKE) -s -C services/go_worker up
	@$(MAKE) -s -C services/victoriametrics up
	@$(MAKE) -s -C services/caddy up

down:
	@$(MAKE) -s -C services/caddy down
	@$(MAKE) -s -C services/victoriametrics down
	@$(MAKE) -s -C services/go_worker down
	@$(MAKE) -s -C services/api down
	@$(MAKE) -s -C services/redpanda_broker down
	@$(MAKE) -s -C services/postgres down
	kubectl delete -f k8s/persistent-storage/ --ignore-not-found=true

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
	@echo "=== VictoriaMetrics ==="
	@$(MAKE) -s -C services/victoriametrics status
	@echo ""
	@echo "=== Caddy ==="
	@$(MAKE) -s -C services/caddy status

logs:
	@echo "=== API logs ==="
	@$(MAKE) -s -C services/api logs

clean: down
	@docker run --rm --privileged -v $(STORAGE_DIR):/data alpine sh -c 'rm -rf /data/*'
	@$(MAKE) -s -C services/api clean
	@$(MAKE) -s -C services/go_worker clean
	@$(MAKE) -s -C services/caddy clean
