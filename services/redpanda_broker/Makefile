# Redpanda broker service — deploy via HelmChart CRD
# Usage: make deploy | make up | make down

SERVICE     := redpanda
NAMESPACE   := default
K8S_DIR     := ./k8s
HELM_CHART  := $(K8S_DIR)/redpanda-helm.yaml

.PHONY: all deploy up down status logs clean

## Deploy the Helm chart
all: deploy

deploy:
	@echo "==> Deploying $(SERVICE) via HelmChart CRD ..."
	kubectl apply -f $(HELM_CHART)
	@echo "==> Waiting for StatefulSet to appear ..."
	@for i in $$(seq 1 20); do \
		kubectl get statefulset -n $(NAMESPACE) $(SERVICE) >/dev/null 2>&1 && break; \
		echo "  ... polling ($$i/20)"; \
		sleep 5; \
	done
	@echo "==> Waiting for StatefulSet rollout ..."
	kubectl rollout status -n $(NAMESPACE) statefulset/$(SERVICE) --timeout=180s

## Full flow: deploy
up: deploy

## Remove Helm release and namespace
down:
	@echo "==> Removing $(SERVICE) HelmChart ..."
	kubectl delete -f $(HELM_CHART) --ignore-not-found=true
	@echo "==> Removing namespace '$(NAMESPACE)' ..."
	@echo "==> Skipping namespace deletion (default namespace) ..."

## Show pod status
status:
	kubectl get pods -n $(NAMESPACE)

## Tail logs
logs:
	kubectl logs -n $(NAMESPACE) -l app.kubernetes.io/name=$(SERVICE) --tail=100 -f

## Clean everything
clean: down
