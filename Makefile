include help.mk

# get root dir
ROOT_DIR := $(dir $(realpath $(lastword $(MAKEFILE_LIST))))

.DEFAULT_GOAL := start-docker

.PHONY: build
build: ## build both binaries (api + ui)
	go build -o ${ROOT_DIR}bin/server ${ROOT_DIR}cmd/server
	CGO_ENABLED=0 go build -o ${ROOT_DIR}bin/ui ${ROOT_DIR}cmd/ui

.PHONY: update
update: ## pulls git repo
	@git -C ${ROOT_DIR} pull
	go mod tidy

.PHONY: test
test: ## run golang test (including integration tests)
	go test -timeout 0  ./... -covermode=count

.PHONY: lint
lint: ## run golangci-lint
	golangci-lint run ${ROOT_DIR}...

.PHONY: install-hooks
install-hooks: ## install git hooks
	@echo Installing git hooks...
	@go run -C .githooks install.go

# K3d cluster management
IMAGE_NAME := video-to-podcast-service
IMAGE_VERSION := 1.0.0
# Push to the registry via a host-resolvable name; the cluster nodes pull the
# same registry via its k3d name (REGISTRY_CLUSTER), which they resolve internally.
REGISTRY_PUSH := localhost:5000
REGISTRY_CLUSTER := registry.localhost:5000

.PHONY: create-cluster
create-cluster:
	@k3d cluster create --config ${ROOT_DIR}k3d/podcastcluster.yaml

.PHONY: build-and-push
build-and-push: ## build and push both docker images (api + ui) to local registry
	@docker build -f ${ROOT_DIR}Dockerfile . -t ${IMAGE_NAME}
	@docker tag ${IMAGE_NAME} ${REGISTRY_PUSH}/${IMAGE_NAME}:${IMAGE_VERSION}
	@docker push ${REGISTRY_PUSH}/${IMAGE_NAME}:${IMAGE_VERSION}
	@docker build -f ${ROOT_DIR}Dockerfile.ui . -t ${IMAGE_NAME}-ui
	@docker tag ${IMAGE_NAME}-ui ${REGISTRY_PUSH}/${IMAGE_NAME}-ui:${IMAGE_VERSION}
	@docker push ${REGISTRY_PUSH}/${IMAGE_NAME}-ui:${IMAGE_VERSION}

.PHONY: deploy-helm
deploy-helm:
	@helm install videopodcast \
	    --set api.image.repository=${REGISTRY_CLUSTER}/${IMAGE_NAME} \
	    --set api.image.tag=${IMAGE_VERSION} \
	    --set api.image.pullPolicy=Always \
	    --set ui.image.repository=${REGISTRY_CLUSTER}/${IMAGE_NAME}-ui \
	    --set ui.image.tag=${IMAGE_VERSION} \
	    --set ui.image.pullPolicy=Always \
	    --set ingress.enabled=true \
	    ${ROOT_DIR}charts/video-to-podcast-service

.PHONY: start-k3d
start-k3d: create-cluster build-and-push deploy-helm ## starts k3d and deploys local image with loadbalancer

.PHONY: stop-k3d
stop-k3d: ## stop K3d cluster
	@k3d cluster delete --config ${ROOT_DIR}k3d/podcastcluster.yaml

.PHONY: restart-k3d
restart-k3d: stop-k3d ## restart the k3d cluster
	-@k3d registry delete registry.localhost
	@$(MAKE) start-k3d

.PHONY: start-docker
start-docker: ## start service
	docker-compose up video-to-podcast-service --build

.PHONY: generate-helm-docs
generate-helm-docs: ## generates helm docu in /helm folder
	@docker run --rm --volume "$(ROOT_DIR)charts/video-to-podcast-service:/helm-docs" jnorwood/helm-docs:latest
