.PHONY: test test-process test-bench test-load test-soak coverage-html

test:
	go test -timeout 10m -count=1 -coverprofile=coverage.out -coverpkg=./internal/... ./...

test-process:
	SERPENTARIUS_PROCESS_E2E=1 go test -timeout 10m -count=1 -run TestServerDrainsInflightRequestOnSIGTERM ./tests/e2e/

test-bench:
	go test -timeout 30m -count=1 -run '^$$' -bench 'BenchmarkPDF' -benchtime=20x -count=3 ./tests/e2e/

test-load:
	SERPENTARIUS_LOAD_E2E=1 go test -timeout 20m -count=1 -run 'TestLoad' -v ./tests/e2e/

test-soak:
	SERPENTARIUS_SOAK=1 go test -timeout 90m -count=1 -run 'TestSoak' -v ./tests/e2e/

coverage-html:
	go tool cover -html=coverage.out
