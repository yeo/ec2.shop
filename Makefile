rev ?= $(shell git rev-parse HEAD)

# DEPLOY_HOST and DEPLOY_PATH, see local.mk.example
-include local.mk

remote_compose = ssh $(DEPLOY_HOST) 'cd "$(DEPLOY_PATH)" && docker compose -f compose.prod.yaml $(1)'

.PHONY: up build deploy deploy-check deploy-sync deploy-build deploy-up deploy-k8s index docker run

up:
	docker-compose up --build

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
		go build -o output/ec2shop .

# Sync the working tree to the server, build the image there and (re)start it. Each
# step only runs if the one before succeeded.
deploy: deploy-check
	$(MAKE) deploy-sync
	$(MAKE) deploy-build
	$(MAKE) deploy-up

deploy-check:
	@test -n "$(strip $(DEPLOY_HOST))" && test -n "$(strip $(DEPLOY_PATH))" || \
		{ echo "Set DEPLOY_HOST and DEPLOY_PATH in local.mk, see local.mk.example"; exit 1; }

# --delete doesn't touch excluded files, so an .env on the server is kept
deploy-sync: deploy-check
	ssh $(DEPLOY_HOST) 'mkdir -p "$(DEPLOY_PATH)"'
	rsync -az --delete \
		--exclude=/.git --exclude=/dump --exclude=/output \
		--exclude=/local.mk --exclude=.env --exclude=.DS_Store \
		./ $(DEPLOY_HOST):$(DEPLOY_PATH)/

deploy-build: deploy-check
	$(call remote_compose,build)

deploy-up: deploy-check
	$(call remote_compose,up -d --wait)

deploy-k8s:
	export rev=$(rev); envsubst < k8s/deployment.yaml | kubectl apply -f -

# Refresh ./data/ec2 with the latest regions, instance types and prices
index:
	go run . index

docker:
	docker build --platform=linux/amd64 -t yeospace/ec2shop:$(rev) .
	docker tag yeospace/ec2shop:$(rev) ghcr.io/yeo/ec2shop:$(rev)
	docker push yeospace/ec2shop:$(rev)
	docker push ghcr.io/yeo/ec2shop:$(rev)

run:
	DEBUG=1 go run .
