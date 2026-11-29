.PHONY: test test-process coverage-html

test:
	go test -timeout 10m -count=1 -coverprofile=coverage.out -coverpkg=./internal/... ./...

test-process:
	SERPENTARIUS_PROCESS_E2E=1 go test -timeout 10m -count=1 -run TestServerDrainsInflightRequestOnSIGTERM ./tests/e2e/

coverage-html:
	go tool cover -html=coverage.out
