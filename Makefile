.PHONY: build clean test test-race test-cover test-verbose test-one bench run version docker-up docker-down fmt vet cyclo lint security help

BINARY_NAME=btk-sorgu
BUILD_DIR=bin
GOOS=$(shell go env GOOS)
GOARCH=$(shell go env GOARCH)
VERSION=$(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT=$(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
BUILD_DATE=$(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS=-s -w -X 'main.version=$(VERSION)' -X 'main.commit=$(COMMIT)' -X 'main.buildDate=$(BUILD_DATE)'

build:
	@mkdir -p $(BUILD_DIR)
	go build -ldflags "$(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY_NAME)_$(GOOS)_$(GOARCH) .

clean:
	rm -rf $(BUILD_DIR)
	go clean

test:
	go test ./...

test-race:
	go test -race ./...

test-cover:
	go test -cover ./...

test-verbose:
	go test -v ./...

# Runs one test: make test-one NAME=TestCleanDomain
test-one:
	@test -n "$(NAME)" || { echo "Kullanım: make test-one NAME=TestAdi"; exit 1; }
	go test -count=1 -v -run '^$(NAME)$$' .

bench:
	go test -bench=. -benchmem ./...

run: build
	./$(BUILD_DIR)/$(BINARY_NAME)_$(GOOS)_$(GOARCH)

version: build
	./$(BUILD_DIR)/$(BINARY_NAME)_$(GOOS)_$(GOARCH) --version

# --wait fails unless the container becomes healthy
docker-up:
	docker compose up -d --build --wait --wait-timeout 60

docker-down:
	docker compose down

fmt:
	go fmt ./...

vet:
	go vet ./...

# Fails when any function has a cyclomatic complexity above 10
cyclo:
	go run github.com/fzipp/gocyclo/cmd/gocyclo@v0.6.0 -over 10 .

lint: fmt vet cyclo

# govulncheck runs on the go.mod version, because CI and the releases are built with it
security:
	go run github.com/securego/gosec/v2/cmd/gosec@v2.31.0 -quiet ./...
	GOTOOLCHAIN=go$(shell go list -m -f '{{.GoVersion}}') go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

help:
	@echo "Kullanılabilir hedefler:"
	@echo "  build        - Binary'yi bin/ dizinine derler"
	@echo "  clean        - Build çıktısını kaldırır"
	@echo "  test         - Tüm testleri çalıştırır"
	@echo "  test-race    - Testleri race detector ile çalıştırır"
	@echo "  test-cover   - Testleri coverage ile çalıştırır"
	@echo "  test-verbose - Testleri ayrıntılı çıktıyla çalıştırır"
	@echo "  test-one     - Tek bir testi çalıştırır (NAME=TestAdi)"
	@echo "  bench        - Benchmark'ları çalıştırır"
	@echo "  run          - Derler ve sunucuyu başlatır"
	@echo "  version      - Derler ve sürüm bilgisini yazdırır"
	@echo "  docker-up    - İmajı kaynak koddan derler ve container'ı başlatır"
	@echo "  docker-down  - Container'ı durdurur ve kaldırır"
	@echo "  fmt          - Kodu formatlar"
	@echo "  vet          - go vet çalıştırır"
	@echo "  cyclo        - Cyclomatic complexity değeri 10'u aşan fonksiyonları raporlar"
	@echo "  lint         - fmt, vet ve cyclo çalıştırır"
	@echo "  security     - gosec ve govulncheck ile güvenlik taraması yapar"
