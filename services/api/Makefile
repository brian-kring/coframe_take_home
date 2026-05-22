SERVICE     := api
IMAGE       := coframe-api
TAG         := latest
CLUSTER     := platform
NAMESPACE   := default
K8S_DIR     := ./k8s
CONTAINERFILE := Containerfile
REQUIREMENTS  := requirements.txt
SOURCES     := config.py models.py database.py kafka_producer.py main.py

.PHONY: all build import deploy up down status logs clean test

all: build import deploy

build:
	@echo "==> Building $(IMAGE):$(TAG) ..."
	docker build -f $(CONTAINERFILE) -t $(IMAGE):$(TAG) .

import:
	@echo "==> Importing $(IMAGE):$(TAG) into k3d cluster '$(CLUSTER)' ..."
	k3d image import $(IMAGE):$(TAG) -c $(CLUSTER)

deploy:
	@echo "==> Deploying $(SERVICE) ..."
	kubectl apply -n $(NAMESPACE) -f $(K8S_DIR)/
	@echo "==> Waiting for rollout ..."
	kubectl rollout status -n $(NAMESPACE) deployment/$(SERVICE) --timeout=60s

up: all

down:
	@echo "==> Removing $(SERVICE) ..."
	kubectl delete -n $(NAMESPACE) -f $(K8S_DIR)/ --ignore-not-found=true

status:
	kubectl get pods -n $(NAMESPACE) -l app=$(SERVICE)

logs:
	kubectl logs -n $(NAMESPACE) -l app=$(SERVICE) --tail=100 -f

test:
	@echo "==> Installing test dependencies ..."
	@if [ ! -d .venv ]; then python3 -m venv .venv; fi
	.venv/bin/pip install -q -r requirements-dev.txt
	@echo "==> Running integration tests ..."
	.venv/bin/python -m pytest tests/ -v

clean: down
	@echo "==> Removing local image $(IMAGE):$(TAG) ..."
	docker rmi $(IMAGE):$(TAG) 2>/dev/null || true
