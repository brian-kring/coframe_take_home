# Go worker service — build & deploy
# Usage: make build | make deploy | make up

SERVICE     := go-worker
IMAGE       := go-worker
TAG         := latest
CLUSTER     := platform
NAMESPACE   := default
K8S_DIR     := ./k8s
CONTAINERFILE := Containerfile

.PHONY: all build import deploy up down status logs clean test integration-test

## Build → import → deploy in one shot
all: build import deploy

## Build the container image locally
build:
	@echo "==> Building $(IMAGE):$(TAG) ..."
	docker build -f $(CONTAINERFILE) -t $(IMAGE):$(TAG) .

## Import local image into the k3d cluster
import:
	@echo "==> Importing $(IMAGE):$(TAG) into k3d cluster '$(CLUSTER)' ..."
	k3d image import $(IMAGE):$(TAG) -c $(CLUSTER)

## Apply Kubernetes manifests
deploy:
	@echo "==> Deploying $(SERVICE) to namespace '$(NAMESPACE)' ..."
	kubectl apply -n $(NAMESPACE) -f $(K8S_DIR)/
	@echo "==> Waiting for rollout ..."
	kubectl rollout status -n $(NAMESPACE) deployment/$(SERVICE) --timeout=60s

## Full flow: build, import, deploy
up: all

## Remove Kubernetes resources
down:
	@echo "==> Removing $(SERVICE) from namespace '$(NAMESPACE)' ..."
	kubectl delete -n $(NAMESPACE) -f $(K8S_DIR)/ --ignore-not-found=true

## Show pod status
status:
	kubectl get pods -n $(NAMESPACE) -l app=$(SERVICE)

## Tail logs
logs:
	kubectl logs -n $(NAMESPACE) -l app=$(SERVICE) --tail=100 -f

## Remove local image and cluster resources
clean: down
	@echo "==> Removing local image $(IMAGE):$(TAG) ..."
	docker rmi $(IMAGE):$(TAG) 2>/dev/null || true

## Run unit tests (no cluster required)
test:
	CGO_ENABLED=1 go test -v -run 'TestPercentile|TestProcessRecord' -count=1 ./...

## Run integration tests (requires cluster + Redpanda)
integration-test:
	docker build -f Dockerfile.test -t $(IMAGE)-test .
	k3d image import $(IMAGE)-test:latest -c $(CLUSTER)
	kubectl run worker-integration-test --rm -i --restart=Never \
		--image=$(IMAGE)-test:latest \
		--image-pull-policy=Never \
		--command -- /usr/local/bin/worker-test -test.run TestIntegration_Pipeline -test.v
	docker rmi $(IMAGE)-test:latest 2>/dev/null || true
