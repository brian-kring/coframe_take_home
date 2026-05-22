SERVICE     := victoriametrics
NAMESPACE   := default
K8S_DIR     := ./k8s

.PHONY: all deploy up down status logs clean

all: deploy

deploy:
	@echo "==> Deploying $(SERVICE) ..."
	kubectl apply -n $(NAMESPACE) -f $(K8S_DIR)/
	@echo "==> Waiting for rollout ..."
	kubectl rollout status -n $(NAMESPACE) deployment/$(SERVICE) --timeout=120s

up: deploy

down:
	@echo "==> Removing $(SERVICE) ..."
	kubectl delete -n $(NAMESPACE) -f $(K8S_DIR)/ --ignore-not-found=true

status:
	kubectl get pods -n $(NAMESPACE) -l app=$(SERVICE)

logs:
	kubectl logs -n $(NAMESPACE) -l app=$(SERVICE) --tail=100 -f

clean: down
