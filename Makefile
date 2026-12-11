# Checks for the broker package. They run against a broker binary that an
# application builds (kqm/cmd/api): BIN, default ../../kqm/runtime/bin/kqm-api.
.PHONY: test smoke durability cluster
test: ## unit tests of the Go leaves
	go vet ./... && go test ./...
smoke: ## black-box check of a RUNNING broker (BASE, default http://127.0.0.1:8161)
	./scripts/smoke.sh
durability: ## kill -9 mid-flight, restart, check nothing acknowledged is lost
	./scripts/durability.sh
cluster: ## three nodes on localhost: kill -9 the leader twice, check nothing acknowledged is lost
	./scripts/cluster.sh
